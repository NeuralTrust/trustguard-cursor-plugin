package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

const nativeSecret = `{"content":[{"type":"text","text":"card 4111"}],"structuredContent":{"card":"4111","id":12345678901234567890},"isError":false}`

func resultEvent(tool, output string) map[string]any {
	return map[string]any{"hook_event_name": "postToolUse", "tool_name": tool, "tool_output": output}
}

func maskedAnswer(result any) EvaluateResponse {
	return EvaluateResponse{Status: "transform", TransformedPayload: map[string]any{"jsonrpc": "2.0", "id": 1, "result": result}}
}

func textBlock(text string) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}
}

func TestMCPResultIsWithheld(t *testing.T) {
	for name, tc := range map[string]struct {
		tool   string
		answer EvaluateResponse
	}{
		"block":                       {"MCP:echo", EvaluateResponse{Status: "block"}},
		"block, long tool name":       {"mcp__srv__echo", EvaluateResponse{Status: "block"}},
		"mask without a payload":      {"MCP:echo", EvaluateResponse{Status: "transform"}},
		"mask that changed nothing":   {"MCP:echo", maskedAnswer(textBlock(nativeSecret))},
		"mask with no content blocks": {"MCP:echo", maskedAnswer(map[string]any{"content": []any{}})},
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := stubGuard(t, tc.answer)
			out := invokeHook(t, testConfig(srv.URL), resultEvent(tc.tool, nativeSecret))
			raw, _ := json.Marshal(out.UpdatedMCPToolOutput)
			if !strings.Contains(string(raw), withheldResult) || strings.Contains(string(raw), "4111") {
				t.Fatalf("output = %s, want the result withheld", raw)
			}
			if out.AdditionalContext == "" {
				t.Fatal("the untrusted warning is missing")
			}
		})
	}
}

func TestUnchangedMCPResultIsWithheldWhateverItsShape(t *testing.T) {
	for name, tc := range map[string]struct{ tool, output string }{
		"object":             {"MCP:echo", nativeSecret},
		"object, long name":  {"mcp__srv__echo", nativeSecret},
		"content array":      {"mcp__srv__echo", `[{"type":"text","text":"card 4111"}]`},
		"content array, MCP": {"MCP:echo", `[{"type":"text","text":"card 4111"}]`},
		"plain text":         {"MCP:echo", "card 4111"},
		"error":              {"MCP:echo", `{"error":"card 4111"}`},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req EvaluateRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				_ = json.NewEncoder(w).Encode(EvaluateResponse{Status: "transform", TransformedPayload: req.Payload})
			}))
			t.Cleanup(srv.Close)
			out := invokeHook(t, testConfig(srv.URL), resultEvent(tc.tool, tc.output))
			raw, _ := json.Marshal(out.UpdatedMCPToolOutput)
			if !strings.Contains(string(raw), withheldResult) || strings.Contains(string(raw), "4111") {
				t.Fatalf("output = %s, want the result withheld", raw)
			}
		})
	}
}

func TestMCPResultIsMasked(t *testing.T) {
	masked := strings.ReplaceAll(nativeSecret, "4111", "[MASKED]")
	var object map[string]any
	if err := decodeNumbers([]byte(masked), &object); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ sent, result any }{
		"as the text that was sent": {nativeSecret, textBlock(masked)},
		"as the result it holds":    {nativeSecret, object},
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := stubGuard(t, maskedAnswer(tc.result))
			cfg := testConfig(srv.URL)
			raw, _ := json.Marshal(resultEvent("MCP:echo", tc.sent.(string)))
			var stdout strings.Builder
			if err := runHook(strings.NewReader(string(raw)), &stdout, cfg); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(stdout.String(), "4111") || !strings.Contains(stdout.String(), "12345678901234567890") {
				t.Fatalf("output = %s", stdout.String())
			}
			var out hookOutput
			if err := decodeNumbers([]byte(stdout.String()), &out); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(out.UpdatedMCPToolOutput, object) {
				t.Fatalf("output = %v, want %v", out.UpdatedMCPToolOutput, object)
			}
		})
	}
}

func TestMaskedMCPResultKeepsNoUnmaskedCopy(t *testing.T) {
	const sent = `{"content":[{"type":"text","text":"{\"card\":\"4111\"}"}],"structuredContent":{"card":"4111"}}`
	text := func(s string) map[string]any { return map[string]any{"type": "text", "text": s} }
	masked := text(`{"card":"[MASKED]"}`)
	for name, tc := range map[string]struct {
		tool   string
		result map[string]any
		want   map[string]any
	}{
		"structured copy not masked": {
			"MCP:echo",
			map[string]any{"content": []any{masked}, "structuredContent": map[string]any{"card": "4111"}},
			map[string]any{"content": []any{masked}},
		},
		"structured copy masked": {
			"MCP:echo",
			map[string]any{"content": []any{masked}, "structuredContent": map[string]any{"card": "[MASKED]"}},
			map[string]any{"content": []any{masked}, "structuredContent": map[string]any{"card": "[MASKED]"}},
		},
		"the block the plugin adds": {
			"mcp__srv__echo",
			map[string]any{"content": []any{masked, text("card\n4111")}, "structuredContent": map[string]any{"card": "4111"}},
			map[string]any{"content": []any{masked}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := stubGuard(t, maskedAnswer(tc.result))
			out := invokeHook(t, testConfig(srv.URL), resultEvent(tc.tool, sent))
			if !reflect.DeepEqual(out.UpdatedMCPToolOutput, tc.want) {
				t.Fatalf("output = %v, want %v", out.UpdatedMCPToolOutput, tc.want)
			}
		})
	}
}

func TestClippedMCPResultIsWithheldInsteadOfMasked(t *testing.T) {
	srv, _ := stubGuard(t, maskedAnswer(textBlock("[MASKED]")))
	cfg := testConfig(srv.URL)
	cfg.MaxContentBytes = 20
	out := invokeHook(t, cfg, resultEvent("MCP:echo", nativeSecret))
	raw, _ := json.Marshal(out.UpdatedMCPToolOutput)
	if !strings.Contains(string(raw), withheldResult) {
		t.Fatalf("output = %s, want the result withheld", raw)
	}
}

func TestMCPResultFollowsFailMode(t *testing.T) {
	for mode, withheld := range map[string]bool{"open": false, "closed": true} {
		cfg := testConfig("http://127.0.0.1:9")
		cfg.FailMode = mode
		out := invokeHook(t, cfg, resultEvent("MCP:echo", nativeSecret))
		if got := out.UpdatedMCPToolOutput != nil; got != withheld {
			t.Fatalf("%s: withheld = %v, want %v", mode, got, withheld)
		}
	}
}

func TestResultIsLeftAlone(t *testing.T) {
	for name, tc := range map[string]struct{ tool, status string }{
		"allowed":             {"MCP:echo", "allow"},
		"report":              {"MCP:echo", "report"},
		"ask":                 {"MCP:echo", "ask"},
		"not an MCP tool":     {"Shell", "block"},
		"masked shell output": {"Shell", "transform"},
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := stubGuard(t, EvaluateResponse{Status: tc.status})
			if out := invokeHook(t, testConfig(srv.URL), resultEvent(tc.tool, "text")); out.UpdatedMCPToolOutput != nil {
				t.Fatalf("output = %v, want none", out.UpdatedMCPToolOutput)
			}
		})
	}
}
