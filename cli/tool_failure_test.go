package main

import (
	"encoding/json"
	"os"
	"path/filepath"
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
	if out := allowOutput(in); out != (hookOutput{}) {
		t.Fatalf("allow = %+v, want an empty answer", out)
	}
	out := toHookOutput(in, verdict{permission: permissionDeny, userMessage: "why", agentMessage: "why"})
	if out.AdditionalContext == "" || out != (hookOutput{AdditionalContext: out.AdditionalContext}) {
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
