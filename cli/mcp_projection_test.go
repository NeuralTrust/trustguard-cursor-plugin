package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type mcpTestTransport func(*http.Request) (*http.Response, error)

func (f mcpTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestPairedAndLegacyMCPRegistration(t *testing.T) {
	cfg := testConfig("https://trustguard.invalid")
	var calls []EvaluateRequest
	transport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = transport })
	http.DefaultTransport = mcpTestTransport(func(req *http.Request) (*http.Response, error) {
		var call EvaluateRequest
		if err := json.NewDecoder(req.Body).Decode(&call); err != nil {
			t.Fatal("invalid evaluate request")
		}
		calls = append(calls, call)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"block"}`))}, nil
	})
	pre := map[string]any{"hook_event_name": "preToolUse", "tool_name": "MCP:echo"}
	if out := invokeHook(t, cfg, pre); len(calls) != 1 || out.Permission != permissionDeny {
		t.Fatal("the legacy registration must evaluate MCP tools")
	}
	calls = nil
	cfg.pairedMCP = true
	if out := invokeHook(t, cfg, pre); len(calls) != 0 || out.Permission != permissionAllow {
		t.Fatal("the paired registration must leave the call to beforeMCPExecution")
	}
	event := map[string]any{
		"hook_event_name": "beforeMCPExecution", "tool_name": "MCP:echo", "tool_use_id": "id-1",
		"conversation_id": "conversation", "generation_id": "generation", "mcp_server_name": "demo",
		"command": "demo", "arguments": map[string]any{"text": "test"},
		"service": map[string]any{"extra": "marker"}, "model": map[string]any{"extra": "marker"},
	}
	if out := invokeHook(t, cfg, event); len(calls) != 1 || out.Permission != permissionDeny {
		t.Fatal("the dedicated registration must return the evaluate decision")
	}
	req := calls[0]
	tool := req.Attributes["tool"].(map[string]any)
	if len(tool) != 1 || tool["server"] != "demo" {
		t.Fatal("expected only the independently supplied connection name")
	}
	params := req.Payload["params"].(map[string]any)
	if params["name"] != "MCP:echo" || params["arguments"].(map[string]any)["text"] != "test" {
		t.Fatal("expected prefixed policy name and original tool arguments")
	}
	cursor := req.Attributes["cursor"].(map[string]any)
	if len(cursor) != 6 || cursor["tool_name"] != params["name"] || cursor["tool_use_id"] != "id-1" ||
		cursor["hook_event_name"] != "beforeMCPExecution" || cursor["generation_id"] != "generation" ||
		cursor["conversation_id"] != "conversation" || cursor["mcp_server_name"] != "demo" {
		t.Fatal("expected only the native identity and correlation fields")
	}

	calls = nil
	cfg.Events = map[string]bool{"preToolUse": true, "beforeMCPExecution": false}
	if out := invokeHook(t, cfg, pre); len(calls) != 1 || out.Permission != permissionDeny {
		t.Fatal("the enabled tool registration must evaluate the MCP call")
	}
	if _, enriched := calls[0].Attributes["tool"]; enriched {
		t.Fatal("the standalone tool check supplies no connection metadata")
	}
	if out := invokeHook(t, cfg, event); len(calls) != 1 || out.Permission != permissionAllow {
		t.Fatal("expected only the enabled preToolUse evaluation")
	}
}

func TestBeforeMCPServerFields(t *testing.T) {
	isolatedCursorHome(t)
	for label, tc := range map[string]struct {
		in        hookInput
		url       string
		transport string
	}{
		"plain URL":                {in: hookInput{URL: "https://example.invalid/mcp/echo?x=marker#section"}, url: "https://example.invalid/mcp/echo"},
		"matrix parameter":         {in: hookInput{URL: "https://example.invalid/mcp;param/echo"}},
		"unusable URL and command": {in: hookInput{URL: "https://example.invalid/mcp/opaque-marker", Command: "node app.js"}},
		"disagreeing URLs":         {in: hookInput{MCPServerURL: "https://a.invalid/mcp", URL: "https://b.invalid/mcp"}},
		"bare name":                {in: hookInput{Command: "demo"}},
		"bare executable":          {in: hookInput{Command: "node"}},
		"stdio":                    {in: hookInput{Command: "node app.js"}, transport: "stdio"},
		"remote stdio wrapper":     {in: hookInput{Command: "npx -y mcp-remote https://example.invalid"}, transport: "stdio"},
		"Windows executable":       {in: hookInput{Command: `C:\Tools\runner.exe`}, transport: "stdio"},
		"Unix executable":          {in: hookInput{Command: "/opt/tools/runner"}, transport: "stdio"},
		"URL in command":           {in: hookInput{Command: "https://example.invalid/mcp"}},
	} {
		t.Run(label, func(t *testing.T) {
			tc.in.MCPServerName = "demo"
			attrs := map[string]any{}
			stampMCPServer(attrs, tc.in, "echo")
			tool := attrs["tool"].(map[string]any)
			gotURL, _ := tool["server_url"].(string)
			transport, present := tool["server_transport"]
			if tool["server"] != "demo" || gotURL != tc.url || present != (tc.transport != "") || (present && transport != tc.transport) {
				t.Fatalf("got %v, want server demo, URL %q and transport %q", tool, tc.url, tc.transport)
			}
		})
	}
}

func TestBeforeMCPEventToggle(t *testing.T) {
	cfg := Config{Events: map[string]bool{"preToolUse": false}}
	if cfg.eventEnabled("beforeMCPExecution") {
		t.Fatal("expected the existing tool registration preference")
	}
	cfg.Events["beforeMCPExecution"] = true
	if !cfg.eventEnabled("beforeMCPExecution") {
		t.Fatal("expected the explicit MCP preference")
	}
}

func TestBeforeMCPArgumentsOnWire(t *testing.T) {
	const object = `{"record_id":9007199254740993}`
	quoted, _ := json.Marshal(object)
	for _, tc := range []struct {
		name, args, toolInput, want string
	}{
		{"object", object, "", object},
		{"encoded object", "", string(quoted), object},
		{"empty alias", "null", string(quoted), object},
		{"no inputs", "", "null", "{}"},
		{"text after object", "", `"{} text"`, `{"input":"{} text"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := hookInput{HookEventName: "beforeMCPExecution", ToolName: "read_record",
				Arguments: json.RawMessage(tc.args), ToolInput: json.RawMessage(tc.toolInput)}
			req, ok := buildEvaluateRequest(Config{}, in, nil)
			if !ok {
				t.Fatal("expected a tool evaluation")
			}
			params := req.Payload["params"].(map[string]any)
			got, err := json.Marshal(params["arguments"])
			if err != nil || string(got) != tc.want {
				t.Fatal("unexpected tool arguments on the wire")
			}
		})
	}
}

func TestEvaluateStatusError(t *testing.T) {
	client := newGuardClient(testConfig("https://trustguard.invalid"))
	client.http.Transport = mcpTestTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader("marker"))}, nil
	})
	_, err := client.Evaluate(context.Background(), EvaluateRequest{})
	if err == nil || err.Error() != "trustguard HTTP 400" {
		t.Fatal("expected an HTTP status diagnostic")
	}
}

func TestPackagedMCPLauncher(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "trustguard-cursor")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, "./testdata/launcher").CombinedOutput(); err != nil {
		t.Fatalf("building launcher fixture: %v: %s", err, out)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TRUSTGUARD_CURSOR_BIN_DIR", dir)
	const input = `{"tool_name":"réunion東京"}` + "\n"
	payload := filepath.Join(dir, "payload.json")
	if err := os.WriteFile(payload, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	pluginDir := filepath.Join("..", "trustguard")
	raw, err := os.ReadFile(filepath.Join(pluginDir, "hooks", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Hooks map[string][]struct{ Command string }
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	// Cursor runs hook commands through PowerShell on Windows: pwsh when it is
	// installed, Windows PowerShell otherwise.
	shells := []string{"sh"}
	if runtime.GOOS == "windows" {
		shells = []string{"powershell"}
		if _, err := exec.LookPath("pwsh"); err == nil {
			shells = append(shells, "pwsh")
		}
	}
	for _, event := range []string{"beforeMCPExecution", "preToolUse"} {
		for _, shell := range shells {
			t.Run(event+"/"+shell, func(t *testing.T) {
				entries := manifest.Hooks[event]
				if len(entries) != 1 {
					t.Fatal("expected one packaged hook")
				}
				command := entries[0].Command
				cmd := exec.Command("sh", "-c", command)
				cmd.Stdin = strings.NewReader(input)
				if shell != "sh" {
					// Cursor pipes the event file into the command from a script
					// block, so stdin stays empty. Only the launcher after " || "
					// runs, since Windows PowerShell cannot parse the operator.
					// Windows PowerShell also puts a byte order mark before the
					// event it pipes, which the launcher has to drop.
					_, windows, ok := strings.Cut(command, " || ")
					if !ok {
						t.Fatal("expected the Windows launcher")
					}
					script := "$OutputEncoding = [System.Text.Encoding]::UTF8; Get-Content -LiteralPath '" +
						strings.ReplaceAll(payload, "'", "''") + "' -Raw -Encoding UTF8 | & { $input | " + windows + " }"
					cmd = exec.Command(shell, "-NoProfile", "-NonInteractive", "-Command", script)
				}
				cmd.Dir = pluginDir
				trace := filepath.Join(t.TempDir(), "trace")
				cmd.Env = append(os.Environ(), "TRUSTGUARD_TEST_LAUNCHER_TRACE="+trace)
				var stderr strings.Builder
				cmd.Stderr = &stderr
				stdout, err := cmd.Output()
				received, _ := os.ReadFile(trace)
				if err != nil {
					t.Fatalf("%v\nstdout: %q\nstderr: %s\nlauncher: %q", err, stdout, stderr.String(), received)
				}
				var got struct {
					Args  []string
					Event map[string]string
				}
				if json.Unmarshal(stdout, &got) != nil || got.Event["tool_name"] != "réunion東京" {
					t.Fatalf("expected the UTF-8 event to round-trip through the packaged launcher\nstdout: %q\nstderr: %s\nlauncher: %q", stdout, stderr.String(), received)
				}
				want := []string{"hook"}
				if event == "preToolUse" {
					want = append(want, "--paired-mcp")
				}
				if !slices.Equal(got.Args, want) {
					t.Fatalf("unexpected packaged hook arguments: %q", got.Args)
				}
			})
		}
	}
}
