package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEvaluateStampsPluginInfo(t *testing.T) {
	isolateConfig(t)
	cases := []struct {
		ci   string
		want any
	}{
		{"true", "true"},
		{"TRUE", "true"},
		{"1", "true"},
		{" true ", "true"},
		{"false", nil},
		{"0", nil},
		{"", nil},
		{"not-a-bool", nil},
	}
	events := map[string]map[string]any{
		"preToolUse":         shellPreToolUse(),
		"beforeSubmitPrompt": {"hook_event_name": "beforeSubmitPrompt", "prompt": "hello"},
		"beforeMCPExecution": {"hook_event_name": "beforeMCPExecution", "tool_name": "echo", "tool_input": `{"text":"a"}`},
		"postToolUse":        {"hook_event_name": "postToolUse", "tool_name": "Shell", "tool_output": "ok"},
	}
	for _, tc := range cases {
		for event, in := range events {
			t.Run("CI="+tc.ci+" "+event, func(t *testing.T) {
				srv, captured := stubGuard(t, EvaluateResponse{Status: "allow"})
				t.Setenv("CI", tc.ci)
				t.Setenv("TRUSTGUARD_DATA_URL", srv.URL)
				_ = invokeHook(t, loadConfig(), in)

				cursor := hookAttr(t, captured, "cursor")
				if cursor["plugin_version"] != integrationVersion {
					t.Errorf("plugin_version = %v, want %s", cursor["plugin_version"], integrationVersion)
				}
				if cursor["ci"] != tc.want {
					t.Errorf("ci = %v, want %v", cursor["ci"], tc.want)
				}
			})
		}
	}
}

func TestEvaluateTakesCIFromTheEnvironmentOnly(t *testing.T) {
	srv, captured := stubGuard(t, EvaluateResponse{Status: "allow"})
	in := shellPreToolUse()
	in["ci"] = "true"
	_ = invokeHook(t, testConfig(srv.URL), in)
	if got, ok := hookAttr(t, captured, "cursor")["ci"]; ok {
		t.Fatalf("ci = %v, want it omitted outside CI", got)
	}
}

func TestLoadConfigReadsCIWhenManaged(t *testing.T) {
	isolateConfig(t)
	if err := os.WriteFile(systemConfigPath(), []byte(`{"api_key":"tgk_org"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CI", "true")
	if cfg := loadConfig(); !cfg.managed || !cfg.ci {
		t.Fatalf("managed = %v, ci = %v, want both true", cfg.managed, cfg.ci)
	}
}

func TestToolUseIDIsOneLineOnEveryToolEvent(t *testing.T) {
	events := map[string]map[string]any{
		"preToolUse":         {"tool_name": "Read", "tool_input": map[string]any{"file_path": "a.txt"}},
		"beforeMCPExecution": {"tool_name": "echo", "tool_input": `{"text":"a"}`},
		"postToolUse":        {"tool_name": "Read", "tool_output": "hello"},
	}
	for event, in := range events {
		t.Run(event, func(t *testing.T) {
			srv, captured := stubGuard(t, EvaluateResponse{Status: "allow"})
			in["hook_event_name"] = event
			in["tool_use_id"] = "call-1\nfc_1"
			_ = invokeHook(t, testConfig(srv.URL), in)
			if got := hookAttr(t, captured, "cursor")["tool_use_id"]; got != "call-1" {
				t.Fatalf("tool_use_id = %q, want call-1", got)
			}
		})
	}
}

func TestEvaluateSendsOneLineToolUseID(t *testing.T) {
	cases := []struct {
		name string
		id   any
		want any
	}{
		{"uuid kept", "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000001"},
		{"call id of a joined id", "call-00000000-0000-4000-8000-000000000001-1\nfc_00000000-0000-4000-8000-000000000002_0", "call-00000000-0000-4000-8000-000000000001-1"},
		{"parallel call of the same response", "call-00000000-0000-4000-8000-000000000001-2\nfc_00000000-0000-4000-8000-000000000002_1", "call-00000000-0000-4000-8000-000000000001-2"},
		{"carriage return", "call-1\r\nfc_1", "call-1"},
		{"surrounding line breaks", "\ncall-1\n", "call-1"},
		{"empty", "", ""},
		{"not text", 7.0, 7.0},
		{"absent", nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, captured := stubGuard(t, EvaluateResponse{Status: "allow"})
			in := shellPreToolUse()
			if tc.id != nil {
				in["tool_use_id"] = tc.id
			}
			_ = invokeHook(t, testConfig(srv.URL), in)
			if got := hookAttr(t, captured, "cursor")["tool_use_id"]; got != tc.want {
				t.Fatalf("tool_use_id = %q, want %q", got, tc.want)
			}
		})
	}
}

// isolateConfig keeps this machine's own TrustGuard setup out of loadConfig.
func isolateConfig(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TRUSTGUARD_CURSOR_SYSTEM_CONFIG", filepath.Join(dir, "system.json"))
	t.Setenv("TRUSTGUARD_CURSOR_CONFIG", filepath.Join(dir, "user.json"))
	t.Setenv("TRUSTGUARD_API_KEY", "tgk_test")
	t.Setenv("TRUSTGUARD_BROKER", "off")
}
