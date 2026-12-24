package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
	if len(cursor) != 7 || cursor["tool_name"] != params["name"] || cursor["tool_use_id"] != "id-1" ||
		cursor["hook_event_name"] != "beforeMCPExecution" || cursor["generation_id"] != "generation" ||
		cursor["conversation_id"] != "conversation" || cursor["mcp_server_name"] != "demo" ||
		cursor["plugin_version"] != integrationVersion {
		t.Fatal("expected only the native identity and correlation fields and the plugin version")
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
		in    hookInput
		url   string
		stdio bool
	}{
		"plain URL":                {in: hookInput{URL: "https://example.invalid/mcp;param/echo?x=marker#section"}, url: "https://example.invalid/mcp/echo"},
		"unusable URL and command": {in: hookInput{URL: "https://example.invalid/mcp/opaque-marker", Command: "node app.js"}},
		"disagreeing URLs":         {in: hookInput{MCPServerURL: "https://a.invalid/mcp", URL: "https://b.invalid/mcp"}},
		"bare name":                {in: hookInput{Command: "demo"}},
		"bare executable":          {in: hookInput{Command: "node"}},
		"stdio":                    {in: hookInput{Command: "node app.js"}, stdio: true},
		"remote stdio wrapper":     {in: hookInput{Command: "npx -y mcp-remote https://example.invalid"}, stdio: true},
		"Windows executable":       {in: hookInput{Command: `C:\Tools\runner.exe`}, stdio: true},
		"Unix executable":          {in: hookInput{Command: "/opt/tools/runner"}, stdio: true},
		"URL in command":           {in: hookInput{Command: "https://example.invalid/mcp"}},
	} {
		t.Run(label, func(t *testing.T) {
			tc.in.MCPServerName = "demo"
			attrs := map[string]any{}
			stampMCPServer(attrs, tc.in, "echo")
			tool := attrs["tool"].(map[string]any)
			gotURL, _ := tool["server_url"].(string)
			transport, _ := tool["server_transport"].(string)
			if tool["server"] != "demo" || gotURL != tc.url || (transport == "stdio") != tc.stdio {
				t.Fatal("unexpected connection projection")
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

// cursorDelivery is a way Cursor hands a hook its event: the script it runs is
// the command from hooks.json between before and after.
type cursorDelivery struct {
	name, before, after string
	stdin               bool
}

// cursorDeliveries returns the ways Cursor CLI 2026.12.23 and Grok Build 3.36.4
// have on this OS.
func cursorDeliveries(event, eventFile string) []cursorDelivery {
	if runtime.GOOS != "windows" {
		return []cursorDelivery{
			{name: "heredoc", after: " <<'CURSOR_HOOK_EOF'\n" + event + "\nCURSOR_HOOK_EOF"},
			{name: "stdin", stdin: true},
		}
	}
	status := "; exit $LASTEXITCODE"
	return []cursorDelivery{
		// With this encoding Windows PowerShell also puts a byte order mark before
		// the event it pipes, which the launcher has to drop.
		{name: "here-string", before: "$OutputEncoding = [System.Text.Encoding]::UTF8; @'\n" + event + "\n'@ | & ", after: status},
		{name: "file", before: "$OutputEncoding = [System.Text.UTF8Encoding]::new($false); Get-Content -LiteralPath '" +
			strings.ReplaceAll(eventFile, "'", "''") + "' -Raw -Encoding UTF8 | & { $input | ", after: " }" + status},
	}
}

func TestPackagedHookCommands(t *testing.T) {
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
	// If the launchers missed the fixture, they must not fetch a release either.
	t.Setenv("TRUSTGUARD_CURSOR_DOWNLOAD_BASE", "http://127.0.0.1:9")

	// Cursor runs the command from the plugin's folder, which can have a space in
	// its path. The plugin ships with LF, which a Windows checkout can turn into CRLF.
	pluginDir := filepath.Join(dir, "plugin folder")
	if err := os.CopyFS(pluginDir, os.DirFS(filepath.Join("..", "trustguard"))); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"trustguard-hook.cmd", "trustguard-hook.ps1", "trustguard-hook.sh"} {
		path := filepath.Join(pluginDir, "hooks", name)
		raw, err := os.ReadFile(path)
		if err == nil {
			err = os.WriteFile(path, bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n")), 0o755)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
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

	// Cursor runs hook commands in the person's bash or zsh on macOS and Linux. On
	// Windows it runs them in pwsh when it is installed, Windows PowerShell otherwise.
	shells, flags := []string{"sh", "bash", "zsh"}, []string{"-c"}
	if runtime.GOOS == "windows" {
		shells, flags = []string{"powershell", "pwsh"}, []string{"-NoProfile", "-NonInteractive", "-Command"}
	}
	shells = slices.DeleteFunc(shells, func(shell string) bool {
		_, err := exec.LookPath(shell)
		return err != nil
	})
	if len(shells) == 0 {
		t.Fatal("expected a shell to run the hooks in")
	}

	// runAll runs the hook's command with the event in every shell and delivery, and
	// checks that each run starts the binary exactly once.
	runAll := func(t *testing.T, hook, event string, check func(t *testing.T, stdout string, status int)) {
		if len(manifest.Hooks[hook]) != 1 {
			t.Fatalf("expected one packaged %s hook", hook)
		}
		command := manifest.Hooks[hook][0].Command
		eventFile := filepath.Join(t.TempDir(), "payload.json")
		if err := os.WriteFile(eventFile, []byte(event), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, shell := range shells {
			for _, delivery := range cursorDeliveries(event, eventFile) {
				t.Run(shell+"/"+delivery.name, func(t *testing.T) {
					cmd := exec.Command(shell, append(slices.Clone(flags), delivery.before+command+delivery.after)...)
					if delivery.stdin {
						cmd.Stdin = strings.NewReader(event)
					}
					cmd.Dir = pluginDir
					trace := filepath.Join(t.TempDir(), "trace")
					cmd.Env = append(os.Environ(), "TRUSTGUARD_TEST_LAUNCHER_TRACE="+trace)
					var stdout, stderr strings.Builder
					cmd.Stdout, cmd.Stderr = &stdout, &stderr
					err := cmd.Run()
					calls, _ := os.ReadFile(trace)
					t.Logf("%v\nstdout: %q\nstderr: %s\nlauncher: %q", err, stdout.String(), stderr.String(), calls)
					if n := bytes.Count(calls, []byte("\n")); n != 1 {
						t.Fatalf("the hook started the binary %d times, want once", n)
					}
					check(t, stdout.String(), cmd.ProcessState.ExitCode())
				})
			}
		}
	}

	want := map[string][]string{
		"beforeSubmitPrompt": {"hook"},
		"preToolUse":         {"hook", "--paired-mcp"},
		"beforeMCPExecution": {"hook"},
		"postToolUse":        {"hook"},
		"postToolUseFailure": {"hook"},
	}
	if len(manifest.Hooks) != len(want) {
		t.Fatalf("expected %d packaged hooks, got %d", len(want), len(manifest.Hooks))
	}
	for hook, args := range want {
		t.Run(hook, func(t *testing.T) {
			event := `{"hook_event_name":"` + hook + `","tool_name":"réunion東京"}`
			runAll(t, hook, event, func(t *testing.T, stdout string, status int) {
				var got struct {
					Permission string
					Args       []string
					Event      json.RawMessage
				}
				if err := json.Unmarshal([]byte(stdout), &got); err != nil || got.Permission != permissionDeny || status != 0 {
					t.Fatalf("status %d, want the binary's block to arrive", status)
				}
				if string(got.Event) != event {
					t.Fatalf("the binary read %s, want the UTF-8 event unchanged", got.Event)
				}
				if !slices.Equal(got.Args, args) {
					t.Fatalf("the binary got arguments %q, want %q", got.Args, args)
				}
			})
		})
	}

	// When the binary exits non-zero without an answer, the POSIX half allows
	// explicitly and the Windows half passes the status on to Cursor.
	t.Run("unreadable event", func(t *testing.T) {
		wantStdout, wantStatus := `{"continue":true,"permission":"allow"}`, 0
		if runtime.GOOS == "windows" {
			wantStdout, wantStatus = "", 1
		}
		runAll(t, "preToolUse", "{", func(t *testing.T, stdout string, status int) {
			if strings.TrimSpace(stdout) != wantStdout || status != wantStatus {
				t.Fatalf("status %d, want %d and %q", status, wantStatus, wantStdout)
			}
		})
	})
}

// TestWindowsInstaller runs the launcher's own installer through the hook entry
// from each PowerShell Cursor uses, with a local server in place of the release.
func TestWindowsInstaller(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("covers the Windows launcher")
	}
	release := []byte("release binary")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(release)
	}))
	defer srv.Close()

	hooks := t.TempDir()
	pinned := regexp.MustCompile("[0-9a-f]{64}")
	for _, name := range []string{"trustguard-hook.cmd", "trustguard-hook.ps1"} {
		raw, err := os.ReadFile(filepath.Join("..", "trustguard", "hooks", name))
		if err != nil {
			t.Fatal(err)
		}
		raw = pinned.ReplaceAll(raw, fmt.Appendf(nil, "%x", sha256.Sum256(release)))
		if err := os.WriteFile(filepath.Join(hooks, name), raw, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, shell := range []string{"powershell", "pwsh"} {
		if _, err := exec.LookPath(shell); err != nil {
			continue
		}
		t.Run(shell, func(t *testing.T) {
			binDir := t.TempDir()
			cmd := exec.Command(shell, "-NoProfile", "-NonInteractive", "-Command", "./trustguard-hook.cmd -InstallOnly")
			cmd.Dir = hooks
			cmd.Env = append(os.Environ(), "TRUSTGUARD_CURSOR_BIN_DIR="+binDir, "TRUSTGUARD_CURSOR_DOWNLOAD_BASE="+srv.URL)
			out, err := cmd.CombinedOutput()
			installed, _ := filepath.Glob(filepath.Join(binDir, "trustguard-cursor-*.exe"))
			if err != nil || len(installed) != 1 {
				t.Fatalf("%v: installed %q, want the release\n%s", err, installed, out)
			}
			if got, err := os.ReadFile(installed[0]); err != nil || !bytes.Equal(got, release) {
				t.Fatalf("installed %q, %v", got, err)
			}
		})
	}
}
