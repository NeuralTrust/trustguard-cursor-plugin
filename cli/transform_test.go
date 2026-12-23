package main

import "testing"

func maskedResponse() EvaluateResponse {
	return EvaluateResponse{Status: "transform", TransformedPayload: map[string]any{"input": "echo [MASKED]"}}
}

func TestMaskDeniesPromptAndToolCalls(t *testing.T) {
	events := map[string]map[string]any{
		"prompt":    {"hook_event_name": "beforeSubmitPrompt", "prompt": "mail john.doe@example.com"},
		"tool call": {"hook_event_name": "preToolUse", "tool_name": "Shell", "tool_input": map[string]any{"command": "echo john.doe@example.com"}},
		"mcp call":  {"hook_event_name": "preToolUse", "tool_name": "MCP:send", "arguments": map[string]any{"q": "john.doe@example.com"}},
	}
	for _, action := range []string{"", "ask", "allow", "deny"} {
		for _, payload := range []bool{true, false} {
			res := maskedResponse()
			if !payload {
				res.TransformedPayload = nil
			}
			srv, _ := stubGuard(t, res)
			cfg := testConfig(srv.URL)
			cfg.TransformAction = action
			for name, event := range events {
				out := invokeHook(t, cfg, event)
				denied := out.Permission == permissionDeny || (out.Continue != nil && !*out.Continue)
				if !denied {
					t.Errorf("transform_action=%q payload=%v %s: not denied: %+v", action, payload, name, out)
				}
			}
		}
	}
}

func TestMaskOnToolResultIsFlaggedUntrusted(t *testing.T) {
	for _, action := range []string{"", "ask", "allow", "deny"} {
		srv, _ := stubGuard(t, maskedResponse())
		cfg := testConfig(srv.URL)
		cfg.TransformAction = action
		out := invokeHook(t, cfg, map[string]any{"hook_event_name": "postToolUse", "tool_name": "Read", "tool_output": "secret=sk-test"})
		if out.AdditionalContext == "" {
			t.Errorf("transform_action=%q: result not flagged: %+v", action, out)
		}
	}
}
