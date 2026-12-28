package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// cursorEvent reads an event captured from Cursor CLI 2026.12.15, with its ids,
// paths and texts replaced.
func cursorEvent(t *testing.T, name string) json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "cursor", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestToolFailureAttributesLeaveTheContentOut(t *testing.T) {
	attrs := hookAttributes(cursorEvent(t, "shell_failed"))
	for _, field := range []string{"error_message", "tool_input"} {
		if _, ok := attrs[field]; ok {
			t.Errorf("attributes.cursor must not carry %s", field)
		}
	}
	if attrs["failure_type"] != "error" || attrs["is_interrupt"] != false || attrs["tool_name"] != "Shell" ||
		attrs["tool_use_id"] != "00000000-0000-4000-8000-000000000002" {
		t.Fatalf("attributes.cursor must keep the failure's metadata, got %v", attrs)
	}
}

// Cursor reads only additional_context from this event.
func TestToolFailureOutputOnlyAnnotates(t *testing.T) {
	in := hookInput{HookEventName: "postToolUseFailure"}
	if out := allowOutput(in); !reflect.DeepEqual(out, hookOutput{}) {
		t.Fatalf("allow = %+v, want an empty answer", out)
	}
	out := toHookOutput(in, verdict{permission: permissionDeny, userMessage: "why", agentMessage: "why"})
	if out.AdditionalContext == "" || !reflect.DeepEqual(out, hookOutput{AdditionalContext: out.AdditionalContext}) {
		t.Fatalf("deny = %+v, want only additional_context", out)
	}
}

func TestToolFailureFollowsPostToolUse(t *testing.T) {
	cases := []struct {
		name   string
		events map[string]bool
		want   bool
	}{
		{"default", nil, true},
		{"results off", map[string]bool{"postToolUse": false}, false},
		{"results off, failures on", map[string]bool{"postToolUse": false, "postToolUseFailure": true}, true},
		{"failures off", map[string]bool{"postToolUseFailure": false}, false},
		{"another event off", map[string]bool{"preToolUse": false}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{Events: tc.events}
			if got := cfg.eventEnabled("postToolUseFailure"); got != tc.want {
				t.Fatalf("enabled = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestToolFailureIsRegisteredLikeToolResults(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "trustguard", "hooks", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Hooks map[string][]struct {
			Command string `json:"command"`
			Timeout int    `json:"timeout"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	failure, result := manifest.Hooks["postToolUseFailure"], manifest.Hooks["postToolUse"]
	if len(failure) != 1 || len(result) != 1 || failure[0] != result[0] {
		t.Fatalf("postToolUseFailure = %+v, want the same hook as postToolUse %+v", failure, result)
	}
}

func evaluatedResult(t *testing.T, cfg Config, captured *map[string]any, event json.RawMessage) map[string]any {
	t.Helper()
	if err := runHook(bytes.NewReader(event), io.Discard, cfg); err != nil {
		t.Fatalf("runHook: %v", err)
	}
	payload, _ := (*captured)["payload"].(map[string]any)
	result, _ := payload["result"].(map[string]any)
	return result
}

func errorResult(text string) map[string]any {
	return map[string]any{
		"content": []any{map[string]any{"type": "text", "text": text}},
		"isError": true,
	}
}

func TestToolFailureIsEvaluatedAsAnErrorResult(t *testing.T) {
	srv, captured := stubGuard(t, EvaluateResponse{Status: "allow"})
	got := evaluatedResult(t, testConfig(srv.URL), captured, cursorEvent(t, "shell_failed"))
	if want := errorResult("Command failed with exit code 1"); !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %v, want %v", got, want)
	}
	req := *captured
	if req["direction"] != "output" || req["protocol"] != "mcp" || req["session_id"] != "00000000-0000-4000-8000-000000000001" {
		t.Fatalf("request = %v, want an mcp output of the call's session", req)
	}
	if tool := hookAttr(t, captured, "tool"); tool["name"] != "Shell" {
		t.Fatalf("attributes.tool = %v, want Shell", tool)
	}
	cursor := hookAttr(t, captured, "cursor")
	if cursor["hook_event_name"] != "postToolUseFailure" || cursor["tool_use_id"] != "00000000-0000-4000-8000-000000000002" {
		t.Fatalf("attributes.cursor = %v, want the native event and the call's id", cursor)
	}
}

func TestToolFailureSendsOnlyToolResults(t *testing.T) {
	failure := func(fields map[string]any) json.RawMessage {
		in := map[string]any{"hook_event_name": "postToolUseFailure", "tool_name": "Shell", "failure_type": "error", "error_message": "boom", "is_interrupt": false}
		for k, v := range fields {
			in[k] = v
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	cases := []struct {
		name  string
		event json.RawMessage
		want  map[string]any
	}{
		{"error", failure(nil), errorResult("boom")},
		{"timeout", failure(map[string]any{"failure_type": "timeout"}), errorResult("boom")},
		{"error without text", failure(map[string]any{"error_message": ""}), errorResult("")},
		{"text cut at a rune", failure(map[string]any{"error_message": "123456789ñ"}), errorResult("123456789")},
		{"text that looks like a result", failure(map[string]any{"tool_name": "MCP:e", "error_message": `{"a":1}`}), errorResult(`{"a":1}`)},
		{"denied by a hook", cursorEvent(t, "shell_denied"), nil},
		{"rejection with a line break", failure(map[string]any{"error_message": "Read rejected\n"}), nil},
		{"error that quotes a rejection", failure(map[string]any{"error_message": "Command rejected: x"}), errorResult("Command re")},
		{"error that says permission denied", failure(map[string]any{"error_message": "permission_denied: /etc"}), errorResult("permission")},
		{"rejected Write", failure(map[string]any{"tool_name": "Write", "error_message": "Unknown error"}), nil},
		{"unknown error of another tool", failure(map[string]any{"error_message": "Unknown error"}), errorResult("Unknown er")},
		{"other error of Write", failure(map[string]any{"tool_name": "Write"}), errorResult("boom")},
		{"stopped by the person", failure(map[string]any{"is_interrupt": true}), nil},
	}
	for _, text := range []string{
		"Command rejected", "BackgroundShell rejected", "Delete rejected", "Diagnostics rejected",
		"Ls rejected", "Read rejected", "ListMcpResources rejected", "ReadMcpResource rejected",
		"User rejected", "User Rejected", "Cancelled", "cleared", "Unknown response", "Command is not allowed",
		"User rejected MCP resource fetch", "User rejected MCP resource fetch - User rejected",
		"User rejected MCP resource fetch - Cancelled", "User rejected MCP resource fetch - cleared",
		"User rejected MCP resource fetch - Unknown response",
	} {
		cases = append(cases, struct {
			name  string
			event json.RawMessage
			want  map[string]any
		}{"not run: " + text, failure(map[string]any{"error_message": text}), nil})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, captured := stubGuard(t, EvaluateResponse{Status: "allow"})
			cfg := testConfig(srv.URL)
			cfg.MaxContentBytes = 10
			got := evaluatedResult(t, cfg, captured, tc.event)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("result = %v, want %v", got, tc.want)
			}
		})
	}
}

// Only the raw text or an isError beside it may carry the failure: TrustGuard
// unwraps an MCP:<tool> result only when nothing is next to its text block.
func TestFailedMCPResultKeepsIsError(t *testing.T) {
	const plain = `{"content":[{"type":"text","text":"no"}],"isError":true}`
	const image = `{"content":[{"type":"image","data":"AA==","mimeType":"image/png"}],"isError":true}`
	cases := []struct {
		name, tool, output string
		maxBytes           int
		wantBeside         bool
	}{
		{"TrustGuard unwraps it", "MCP:echo", plain, 1000, false},
		{"only structured content", "MCP:echo", `{"structuredContent":{"a":1},"isError":true}`, 1000, false},
		{"cut by size", "MCP:echo", plain, 20, true},
		{"image block", "MCP:echo", image, 1000, true},
		{"field TrustGuard does not know", "MCP:echo", `{"content":[],"isError":true,"_meta":{}}`, 1000, true},
		{"content that is not a list", "MCP:echo", `{"content":null,"isError":true}`, 1000, true},
		{"mcp__ name sent as one block", "mcp__s__echo", image, 1000, true},
		{"mcp__ name TrustGuard does not unwrap", "mcp__s__echo", `{"content":[],"isError":true}`, 1000, true},
		{"text that grows when escaped", "MCP:echo", `{"content":[{"type":"text","text":"` + strings.Repeat("<", 100) + `"}],"isError":true}`, 200, false},
		{"error Cursor wrote", "MCP:echo", `{"error":"connection closed"}`, 1000, true},
		{"error Cursor wrote, cut by size", "MCP:echo", `{"error":"connection closed"}`, 12, true},
		{"rejected by the person", "MCP:echo", `{"error":"User rejected MCP: echo - no"}`, 1000, true},
		{"error that quotes a rejection", "MCP:echo", `{"error":"got: User rejected MCP: echo"}`, 1000, true},
		{"blank error", "MCP:echo", `{"error":" "}`, 1000, false},
		{"error that is not text", "MCP:echo", `{"error":{"a":1}}`, 1000, false},
		{"error beside another field", "MCP:echo", `{"error":"x","data":1}`, 1000, false},
		{"mcp__ name with only an error", "mcp__s__echo", `{"error":"x"}`, 1000, false},
		{"built-in tool with only an error", "Shell", `{"error":"x"}`, 1000, false},
		{"success", "MCP:echo", `{"content":[],"isError":false,"_meta":{}}`, 1000, false},
		{"not a boolean", "MCP:echo", `{"content":[],"isError":"true","_meta":{}}`, 1000, false},
		{"built-in tool", "Read", image, 1000, false},
		{"not JSON", "MCP:echo", `isError true`, 1000, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, sent := sendToolResult(t, tc.maxBytes, tc.tool, tc.output)
			if !sent {
				t.Fatal("expected an evaluated result")
			}
			want := map[string]any{"content": []any{map[string]any{"type": "text", "text": clip(tc.output, tc.maxBytes)}}}
			if tc.wantBeside {
				want["isError"] = true
			}
			if result := got["payload"].(map[string]any)["result"]; !reflect.DeepEqual(result, want) {
				t.Fatalf("result = %v, want %v", result, want)
			}
		})
	}
}

func TestMCPCallThatDidNotRunIsNotSent(t *testing.T) {
	cases := []struct {
		name, tool, output string
		want               bool
	}{
		{"rejected by the person", "MCP:echo", `{"rejected":true,"reason":"User rejected MCP: echo"}`, false},
		{"permission denied", "MCP:echo", `{"permissionDenied":true,"error":"no"}`, false},
		{"server text inside content", "MCP:echo", `{"content":[{"type":"text","text":"{\"rejected\":true}"}]}`, true},
		{"more than a rejection", "MCP:echo", `{"rejected":true,"reason":"no","output":"x"}`, true},
		{"not rejected", "MCP:echo", `{"rejected":false,"reason":"no"}`, true},
		{"not denied", "MCP:echo", `{"permissionDenied":false,"error":"no"}`, true},
		{"rejected without its reason", "MCP:echo", `{"rejected":true,"output":"x"}`, true},
		{"denied without its error", "MCP:echo", `{"permissionDenied":true,"output":"x"}`, true},
		{"built-in tool", "Shell", `{"rejected":true,"reason":"no"}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, sent := sendToolResult(t, 0, tc.tool, tc.output); sent != tc.want {
				t.Fatalf("sent = %v, want %v", sent, tc.want)
			}
		})
	}
}

func TestToolResultNamesTheMCPTool(t *testing.T) {
	for event, in := range map[string]map[string]any{
		"postToolUse":        {"tool_output": "ok"},
		"postToolUseFailure": {"error_message": "boom", "failure_type": "error"},
	} {
		t.Run(event, func(t *testing.T) {
			srv, captured := stubGuard(t, EvaluateResponse{Status: "allow"})
			in["hook_event_name"], in["tool_name"] = event, "mcp__s__echo"
			_ = invokeHook(t, testConfig(srv.URL), in)
			if got := hookAttr(t, captured, "tool")["name"]; got != "echo" {
				t.Fatalf("tool name = %v, want echo", got)
			}
		})
	}
}
