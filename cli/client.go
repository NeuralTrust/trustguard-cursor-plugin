package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const maxResponseBytes = 1 << 20

// brokerHook is the hook type the TrustSensor broker evaluates for.
const brokerHook = "cursor"

// EvaluateRequest is the wire body for POST /v1/evaluate. A collector API key
// binds the collector server-side, so no gateway_id/collector_key is sent.
type EvaluateRequest struct {
	Payload    map[string]any `json:"payload"`
	Direction  string         `json:"direction"`
	Protocol   string         `json:"protocol"`
	SessionID  string         `json:"session_id,omitempty"`
	ConsumerID string         `json:"consumer_id,omitempty"`
	Attributes map[string]any `json:"attributes,omitempty"`
}

// EvaluateResponse mirrors TrustGuard's findings envelope (docs/api/findings.md).
type EvaluateResponse struct {
	Status             string         `json:"status"`
	Findings           []Finding      `json:"findings"`
	TraceID            string         `json:"trace_id"`
	RequestID          string         `json:"request_id"`
	TransformedPayload map[string]any `json:"transformed_payload"`
}

type Finding struct {
	Source   FindingSource   `json:"source"`
	Signal   *FindingSignal  `json:"signal,omitempty"`
	Outcome  *FindingOutcome `json:"outcome,omitempty"`
	Evidence map[string]any  `json:"evidence,omitempty"`
	// NotExecuted marks a control that did not run, so it found nothing.
	NotExecuted bool `json:"not_executed,omitempty"`
}

type FindingSource struct {
	Kind         string `json:"kind"`
	Plugin       string `json:"plugin,omitempty"`
	DetectorName string `json:"detector_name,omitempty"`
	GateName     string `json:"gate_name,omitempty"`
	PolicyID     string `json:"policy_id,omitempty"`
}

type FindingSignal struct {
	Type       string  `json:"type"`
	Confidence float64 `json:"confidence,omitempty"`
}

type FindingOutcome struct {
	Action string `json:"action"`
}

type guardClient struct {
	baseURL string
	apiKey  string
	// broker is the TrustSensor broker's endpoint; empty when the broker is off.
	broker string
	http   *http.Client
	// fallbackEmail looks up the local account only for eligible headless hooks.
	fallbackEmail func(context.Context) string
}

func newGuardClient(cfg Config) *guardClient {
	return &guardClient{
		baseURL: strings.TrimRight(cfg.DataURL, "/"),
		apiKey:  cfg.APIKey,
		broker:  cfg.brokerEndpoint(),
		http:    &http.Client{Timeout: cfg.timeout()},
	}
}

// Evaluate evaluates one payload: through the TrustSensor broker when it
// serves this hook on the device, else with the API key at /v1/evaluate
// (errNoKey without one). Detections come back as HTTP 200; any non-200
// (auth, validation, rate limit, outage) or broker failure is returned as an
// error so the caller applies the configured fail mode.
// Only direct collector calls use the email fallback.
func (c *guardClient) Evaluate(ctx context.Context, req EvaluateRequest) (*EvaluateResponse, error) {
	var raw []byte
	var err error
	if c.broker != "" {
		raw, err = encodeEvaluateRequest(req)
		if err != nil {
			return nil, err
		}
		res, err := viaBroker(ctx, c.broker, raw)
		if !errors.Is(err, errNoBroker) {
			return res, err
		}
	}
	if c.apiKey == "" {
		return nil, errNoKey
	}
	source, _ := req.Attributes["source"].(map[string]any)
	if c.fallbackEmail != nil && source != nil {
		if email := c.fallbackEmail(ctx); email != "" {
			stampUserEmail(req.Attributes, email)
			source["email_source"] = "desktop_cache"
			raw = nil // Re-encode with the email before sending to the collector.
		}
	}
	if raw == nil {
		raw, err = encodeEvaluateRequest(req)
		if err != nil {
			return nil, err
		}
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/evaluate", bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("build evaluate request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)

	res, err := c.http.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("call trustguard: %w", err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("trustguard HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("read evaluate response: %w", err)
	}
	var parsed EvaluateResponse
	if err := decodeNumbers(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode evaluate response: %w", err)
	}
	return &parsed, nil
}

func encodeEvaluateRequest(req EvaluateRequest) ([]byte, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("encode evaluate request: %w", err)
	}
	return raw, nil
}
