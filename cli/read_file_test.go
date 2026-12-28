package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func readEvent(content string) map[string]any {
	return map[string]any{
		"hook_event_name": "beforeReadFile", "conversation_id": "c", "tool_use_id": "r1",
		"file_path": "/srv/app/notes.txt", "content": content, "attachments": []any{},
	}
}

func TestReadFileContentIsEvaluatedBeforeTheModelReadsIt(t *testing.T) {
	srv, captured := stubGuard(t, EvaluateResponse{Status: "allow"})
	out := invokeHook(t, testConfig(srv.URL), readEvent("card 4111"))
	if out.Permission != permissionAllow {
		t.Fatalf("permission = %q, want allow", out.Permission)
	}
	got := *captured
	if got["direction"] != "output" || got["protocol"] != "mcp" {
		t.Fatalf("unexpected envelope: %v", got)
	}
	if text := sentContent(t, got)[0].(map[string]any)["text"]; text != "card 4111" {
		t.Fatalf("content = %v", text)
	}
	attrs, _ := json.Marshal(got["attributes"])
	if strings.Contains(string(attrs), "4111") {
		t.Fatalf("the file's text is copied into attributes: %s", attrs)
	}
	if name := got["attributes"].(map[string]any)["tool"].(map[string]any)["name"]; name != "Read" {
		t.Fatalf("tool = %v, want Read", name)
	}
}

func TestReadFileVerdicts(t *testing.T) {
	for status, want := range map[string]string{
		"allow": permissionAllow, "report": permissionAllow, "ask": permissionAllow,
		"block": permissionDeny, "transform": permissionDeny,
	} {
		t.Run(status, func(t *testing.T) {
			srv, _ := stubGuard(t, EvaluateResponse{Status: status})
			out := invokeHook(t, testConfig(srv.URL), readEvent("text"))
			if out.Permission != want {
				t.Fatalf("permission = %q, want %q", out.Permission, want)
			}
			if want == permissionDeny && out.UserMessage == "" {
				t.Fatal("a refused read gives no reason")
			}
		})
	}
}

func TestReadFileContentIsClipped(t *testing.T) {
	srv, captured := stubGuard(t, EvaluateResponse{Status: "allow"})
	cfg := testConfig(srv.URL)
	cfg.MaxContentBytes = 4
	invokeHook(t, cfg, readEvent("abcdef"))
	if text := sentContent(t, *captured)[0].(map[string]any)["text"]; text != "abcd" {
		t.Fatalf("content = %v, want it clipped", text)
	}
}

func TestReadFileWithoutText(t *testing.T) {
	srv, captured := stubGuard(t, blockResponse("jailbreak", "d"))
	if out := invokeHook(t, testConfig(srv.URL), readEvent("")); out.Permission != permissionAllow || len(*captured) != 0 {
		t.Fatalf("got %+v and request %v, want the read allowed unevaluated", out, *captured)
	}
}

func TestReadFileFollowsFailMode(t *testing.T) {
	for mode, want := range map[string]string{"open": permissionAllow, "closed": permissionDeny} {
		cfg := testConfig("http://127.0.0.1:9")
		cfg.FailMode = mode
		if out := invokeHook(t, cfg, readEvent("text")); out.Permission != want {
			t.Fatalf("%s: permission = %q, want %q", mode, out.Permission, want)
		}
	}
}

func TestReadFileFollowsPostToolUsePreference(t *testing.T) {
	cfg := Config{Events: map[string]bool{"postToolUse": false}}
	if cfg.eventEnabled("beforeReadFile") {
		t.Fatal("beforeReadFile must follow postToolUse")
	}
	cfg.Events["beforeReadFile"] = true
	if !cfg.eventEnabled("beforeReadFile") {
		t.Fatal("beforeReadFile must take its own preference")
	}
}
