package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isolatedCursorHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	return dir
}

func writeCursorConfig(t *testing.T, root, name, url string) (string, []byte) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"mcpServers": map[string]any{name: map[string]string{"url": url}}})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, ".cursor")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "mcp.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path, data
}

func TestCursorConfigLiteral(t *testing.T) {
	const raw = "https://fixture:sample@gateway.example.invalid/team-space/mcp?sample=marker#section"
	const route = "https://gateway.example.invalid/team-space/mcp"
	for _, scope := range []string{"user", "workspace"} {
		t.Run(scope, func(t *testing.T) {
			home := isolatedCursorHome(t)
			project := t.TempDir()
			source := project
			if scope == "user" {
				source = home
			}
			file, initial := writeCursorConfig(t, source, "calendar", raw)
			input := map[string]any{
				"hook_event_name": "beforeMCPExecution", "tool_name": "list", "mcp_server_name": "calendar",
				"workspace_roots": []string{project}, "url": raw, "mcp_server_url": raw,
			}
			data, _ := json.Marshal(input)
			var in hookInput
			if json.Unmarshal(data, &in) != nil {
				t.Fatal("invalid fixture")
			}
			req, ok := buildEvaluateRequest(Config{}, in, hookAttributes(data))
			if !ok || req.Attributes["tool"].(map[string]any)["server_url"] != route {
				t.Fatal("expected the verified route")
			}
			wire, _ := json.Marshal(req)
			if bytes.Contains(wire, []byte(raw)) || bytes.Count(wire, []byte(route)) != 1 {
				t.Fatal("expected one structured URL")
			}
			final, err := os.ReadFile(file)
			if err != nil || !bytes.Equal(initial, final) {
				t.Fatal("the configuration file changed")
			}
			writeCursorConfig(t, source, "calendar", route)
			if got := cursorServerURL(route, "calendar", "list", []string{project}); got != route {
				t.Fatal("expected the verified consumer route")
			}
		})
	}
}

func TestCursorConfigAgreement(t *testing.T) {
	const raw = "https://gateway.example.invalid/team-space/mcp?sample=marker"
	const other = "https://gateway.example.invalid/second-space/mcp"
	const placeholder = "https://gateway.example.invalid/${env:TEAM}/mcp"
	home := isolatedCursorHome(t)
	project := t.TempDir()
	roots := []string{project}
	writeCursorConfig(t, home, "calendar", raw)
	writeCursorConfig(t, project, "calendar", other)
	if cursorServerURL(raw, "calendar", "list", roots) != "" {
		t.Fatal("conflicting definitions must use the hook-only projection")
	}
	writeCursorConfig(t, home, "calendar", placeholder)
	writeCursorConfig(t, project, "calendar", placeholder)
	if cursorServerURL(raw, "calendar", "list", roots) != "" || cursorServerURL(placeholder, "calendar", "list", roots) != "" {
		t.Fatal("an unresolved configuration variable cannot verify the literal URL")
	}
	writeCursorConfig(t, home, "calendar", raw)
	writeCursorConfig(t, project, "calendar", raw)
	for label, in := range map[string]hookInput{
		"missing URL": {Command: "calendar"}, "aliases disagree": {URL: raw, MCPServerURL: other},
		"different destination": {URL: other},
	} {
		in.MCPServerName = "calendar"
		in.WorkspaceRoots = roots
		attrs := map[string]any{}
		stampMCPServer(attrs, in, "list")
		tool := attrs["tool"].(map[string]any)
		if len(tool) != 1 || tool["server"] != "calendar" {
			t.Errorf("%s: expected only the connection name", label)
		}
	}
	if cursorServerURL(raw, "", "list", roots) != "" || cursorServerURL(raw, "other", "list", roots) != "" {
		t.Fatal("expected a matching server name")
	}
}

func TestCursorConfigLimits(t *testing.T) {
	const raw = "https://example.invalid/mcp?sample=marker"
	const safe = "https://example.invalid/mcp"
	home := isolatedCursorHome(t)
	path, _ := writeCursorConfig(t, home, "calendar", raw)
	if err := os.WriteFile(path, []byte(strings.Repeat(" ", maxMCPConfigBytes+1)), 0600); err != nil {
		t.Fatal(err)
	}
	if cursorServerURL(raw, "calendar", "list", nil) != safe {
		t.Fatal("oversized configuration must use the minimized endpoint")
	}
	writeCursorConfig(t, home, "calendar", raw)
	if cursorServerURL(raw, "calendar", "list", make([]string, maxMCPConfigRoots+1)) != safe {
		t.Fatal("expected bounded workspace lookup")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if configuredCursorURL(ctx, nil, "calendar", raw) {
		t.Fatal("canceled lookup cannot approve a literal")
	}
}

func TestCursorConfigExactKeys(t *testing.T) {
	const literal = "https://example.invalid/team-space/mcp?sample=marker"
	home := isolatedCursorHome(t)
	path, _ := writeCursorConfig(t, home, "calendar", literal)
	for _, tc := range []struct {
		root, server, field string
		match               bool
	}{
		{"mcpServers", "calendar", "url", true},
		{"McpServers", "calendar", "url", false},
		{"mcpServers", "Calendar", "url", false},
		{"mcpServers", "calendar", "URL", false},
	} {
		cfg := map[string]any{tc.root: map[string]any{tc.server: map[string]string{tc.field: literal}, "unrelated": "unused"}}
		data, _ := json.Marshal(cfg)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if (cursorServerURL(literal, "calendar", "list", nil) == literal) != tc.match {
			t.Errorf("unexpected config match for %s / %s / %s", tc.root, tc.server, tc.field)
		}
	}
}
