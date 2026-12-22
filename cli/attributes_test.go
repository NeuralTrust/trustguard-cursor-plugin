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

// isolateConfig keeps this machine's own TrustGuard setup out of loadConfig.
func isolateConfig(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TRUSTGUARD_CURSOR_SYSTEM_CONFIG", filepath.Join(dir, "system.json"))
	t.Setenv("TRUSTGUARD_CURSOR_CONFIG", filepath.Join(dir, "user.json"))
	t.Setenv("TRUSTGUARD_API_KEY", "tgk_test")
	t.Setenv("TRUSTGUARD_BROKER", "off")
}
