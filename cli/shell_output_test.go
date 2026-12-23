package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// A command's result is sent as the text it printed, not as JSON holding that text.
func TestShellOutputIsSentAsItWasPrinted(t *testing.T) {
	text := func(blocks ...string) []any {
		out := make([]any, 0, len(blocks))
		for _, b := range blocks {
			out = append(out, map[string]any{"type": "text", "text": b})
		}
		return out
	}
	hint := `{"exitCode":0,"stdout":"done","note":"re-read notes.txt"}`
	quiet := `{"exitCode":0,"stdout":""}`
	file := `{"filePath":"/srv/a.txt","content":"hi"}`
	for name, tc := range map[string]struct {
		output string
		budget int
		want   []any
	}{
		"what it printed":             {`{"exitCode":0,"stdout":"say \"hi\"\nbye"}`, 1000, text("say \"hi\"\nbye")},
		"both streams":                {`{"exitCode":1,"stdout":"out","stderr":"not found"}`, 1000, text("out", "not found")},
		"one output":                  {`{"output":"out","exitCode":0}`, 1000, text("out")},
		"within the budget":           {`{"stdout":"abcdef","stderr":"ghij"}`, 8, text("abcdef", "gh")},
		"another text is sent too":    {hint, 1000, text(hint)},
		"nothing printed stays JSON":  {quiet, 1000, text(quiet)},
		"another tool's object as is": {file, 1000, text(file)},
		"plain text":                  {"package main", 1000, text("package main")},
	} {
		t.Run(name, func(t *testing.T) {
			req, ok := buildEvaluateRequest(Config{MaxContentBytes: tc.budget}, hookInput{
				HookEventName: "postToolUse", ToolName: "Shell", ToolOutput: tc.output,
			}, map[string]any{})
			if !ok {
				t.Fatal("not evaluated")
			}
			if got := req.Payload["result"].(map[string]any)["content"]; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("content = %#v, want %#v", got, tc.want)
			}
		})
	}
}

// Paths of Cursor's own files name the person's home folder and nothing reads them.
func TestLocalPathsAreNotSent(t *testing.T) {
	attrs := hookAttributes(json.RawMessage(`{"hook_event_name":"postToolUse","tool_name":"Shell","workspace_roots":["/srv/app"],"duration":5432,
		"transcript_path":"/Users/maria/x.jsonl","agent_transcript_path":"/Users/maria/y.jsonl"}`))
	raw, _ := json.Marshal(attrs)
	if strings.Contains(string(raw), "maria") {
		t.Fatalf("a local path is sent: %s", raw)
	}
	for _, field := range []string{"workspace_roots", "tool_name", "duration"} {
		if attrs[field] == nil {
			t.Fatalf("%s is missing: %s", field, raw)
		}
	}
}
