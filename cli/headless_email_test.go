package main

import (
	"context"
	"errors"
	"os"
	"testing"
)

func TestHeadlessEmailConfig(t *testing.T) {
	for _, tc := range []struct {
		name, system, user string
		want               bool
	}{
		{"no flag", "{}", "{}", true},
		{"local enable", "{}", `{"headless_email_fallback":true}`, true},
		{"local disable", "{}", `{"headless_email_fallback":false}`, false},
		{"managed enable", `{"api_key":"test","headless_email_fallback":true}`, `{"headless_email_fallback":false}`, true},
		{"managed disable", `{"broker":"auto","headless_email_fallback":false}`, `{"headless_email_fallback":true}`, false},
		{"managed default", `{"api_key":"test"}`, "{}", true},
		{"managed default locked", `{"api_key":"test"}`, `{"headless_email_fallback":false}`, true},
		{"managed opt out", `{"api_key":"test","headless_email_fallback":false}`, "{}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateConfig(t)
			t.Setenv("CI", "")
			for path, body := range map[string]string{systemConfigPath(): tc.system, defaultConfigPath(): tc.user} {
				if err := os.WriteFile(path, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			in := hookInput{CursorVersion: "headless"}
			if got := in.needsHeadlessEmail(loadConfig()); got != tc.want {
				t.Fatalf("enabled=%t, want %t", got, tc.want)
			}
		})
	}
}

func TestHeadlessEmailEligibility(t *testing.T) {
	cfg := Config{}
	for _, in := range []hookInput{
		{}, {CursorVersion: "3.36.4"}, {CursorVersion: 17},
		{CursorVersion: "headless", UserEmail: "native@example.invalid"},
		{CursorVersion: "headless", UserEmail: "malformed"},
	} {
		if in.needsHeadlessEmail(cfg) {
			t.Fatal("unexpected fallback")
		}
	}
	cfg.ci = true
	if (hookInput{CursorVersion: "headless"}).needsHeadlessEmail(cfg) {
		t.Fatal("unexpected fallback in CI")
	}
}

func TestHeadlessEmailWire(t *testing.T) {
	for _, email := range []string{"", "person@example.invalid"} {
		srv, captured := stubGuard(t, EvaluateResponse{Status: "block"})
		cfg := testConfig(srv.URL)
		cfg.ConsumerID = "cursor:someone-else@example.invalid"
		native := map[string]any{"cursor_version": "headless", "user_email": nil}
		req, ok := buildEvaluateRequest(cfg, hookInput{HookEventName: "beforeSubmitPrompt", ConversationID: "abc", Prompt: "hello"}, native)
		if !ok {
			t.Fatal("missing request")
		}
		c := newGuardClient(cfg)
		c.fallbackEmail = func(context.Context) string { return email }
		res, err := c.Evaluate(t.Context(), req)
		if err != nil || res.Status != "block" {
			t.Fatalf("expected block, error %v", err)
		}
		if userEmailAttr(t, captured) != email || (*captured)["consumer_id"] != cfg.ConsumerID || (*captured)["session_id"] != "abc" ||
			hookAttr(t, captured, "cursor")["user_email"] != nil {
			t.Fatal("unexpected user or changed hook metadata")
		}
		source := hookAttr(t, captured, "source")["email_source"]
		if email == "" && source != nil || email != "" && source != "desktop_cache" {
			t.Fatalf("unexpected email source %v", source)
		}
	}
}

func TestHeadlessEmailSkippedWithoutKey(t *testing.T) {
	c := newGuardClient(Config{Broker: "off"})
	c.fallbackEmail = func(context.Context) string { t.Fatal("lookup without a collector"); return "" }
	req := EvaluateRequest{Attributes: map[string]any{"source": map[string]any{}}}
	if _, err := c.Evaluate(t.Context(), req); !errors.Is(err, errNoKey) {
		t.Fatalf("got %v", err)
	}
}

func TestHeadlessEmailSkippedWithInvalidSource(t *testing.T) {
	srv, captured := stubGuard(t, EvaluateResponse{Status: "block"})
	c := newGuardClient(testConfig(srv.URL))
	c.fallbackEmail = func(context.Context) string { t.Fatal("lookup with an invalid source"); return "" }
	req := EvaluateRequest{Attributes: map[string]any{"source": "unexpected"}}
	res, err := c.Evaluate(t.Context(), req)
	if err != nil || res.Status != "block" || userEmailAttr(t, captured) != "" {
		t.Fatalf("expected block without a fallback email, error %v", err)
	}
}
