package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

const runawayReason = "Runaway execution: Shell was called 5 times in a row with the same arguments. Change approach."

func reasonFinding(action string, evidence map[string]any) Finding {
	return Finding{
		Source:   FindingSource{Kind: "control", Plugin: "runaway_execution"},
		Signal:   &FindingSignal{Type: "runaway_execution", Confidence: 1},
		Outcome:  &FindingOutcome{Action: action},
		Evidence: evidence,
	}
}

func shellPreToolUse() map[string]any {
	return map[string]any{
		"hook_event_name": "preToolUse",
		"tool_name":       "Shell",
		"tool_input":      map[string]any{"command": "false"},
		"conversation_id": "conv-1",
	}
}

// On an allow, Cursor CLI 2026.12.15 gives the model additional_context and not
// user_message. agent_message must stay empty too, for builds that forward it.
func TestMonitorTellsTheModelNothing(t *testing.T) {
	disabled := false
	events := map[string]map[string]any{
		"beforeSubmitPrompt": {"hook_event_name": "beforeSubmitPrompt", "prompt": "hello"},
		"preToolUse":         shellPreToolUse(),
		"beforeMCPExecution": {"hook_event_name": "beforeMCPExecution", "tool_name": "echo", "tool_input": `{"text":"a"}`},
		"postToolUse":        {"hook_event_name": "postToolUse", "tool_name": "Shell", "tool_output": "ok"},
	}
	const notice = "TrustGuard flagged (report-only): runaway execution (runaway_execution)"
	cases := []struct {
		name, event, status string
		reportNotice        *bool
		wantNotice          string
	}{
		{"report on a prompt", "beforeSubmitPrompt", "report", nil, notice},
		{"report on a tool call", "preToolUse", "report", nil, notice},
		{"report on an MCP call", "beforeMCPExecution", "report", nil, notice},
		{"report on a tool result", "postToolUse", "report", nil, ""},
		{"report with the notice off", "preToolUse", "report", &disabled, ""},
		{"allow on a prompt", "beforeSubmitPrompt", "allow", nil, ""},
		{"allow on a tool call", "preToolUse", "allow", nil, ""},
		{"allow on a tool result", "postToolUse", "allow", nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := stubGuard(t, EvaluateResponse{Status: tc.status, Findings: []Finding{
				reasonFinding("report", map[string]any{"reason": runawayReason}),
			}})
			cfg := testConfig(srv.URL)
			cfg.ReportNotice = tc.reportNotice
			out := invokeHook(t, cfg, events[tc.event])
			if out.AgentMessage != "" || out.AdditionalContext != "" {
				t.Fatalf("nothing may reach the model, got %+v", out)
			}
			if out.Permission == permissionDeny || out.Permission == permissionAsk || (out.Continue != nil && !*out.Continue) {
				t.Fatalf("Monitor must not stop anything, got %+v", out)
			}
			if out.UserMessage != tc.wantNotice {
				t.Fatalf("notice = %q, want %q", out.UserMessage, tc.wantNotice)
			}
		})
	}
}

// Only Claude Code stops the agent on stop_agent.
func TestStopAgentIsIgnored(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"status":"block","stop_agent":true,"findings":[]}`)
	}))
	t.Cleanup(srv.Close)
	out := invokeHook(t, testConfig(srv.URL), shellPreToolUse())
	want := hookOutput{Permission: permissionDeny, UserMessage: "TrustGuard blocked this action", AgentMessage: "TrustGuard blocked this action"}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("output = %+v, want %+v", out, want)
	}
}
