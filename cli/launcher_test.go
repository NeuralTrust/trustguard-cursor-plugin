package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type cursorDelivery struct {
	name, before, after string
	stdin               bool
}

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

func packagedHooks(t *testing.T, pluginDir string) map[string][]struct{ Command string } {
	t.Helper()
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
	return manifest.Hooks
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
	t.Setenv("TRUSTGUARD_CURSOR_SYSTEM_CONFIG", filepath.Join(dir, "system.json"))
	t.Setenv("TRUSTGUARD_CURSOR_CONFIG", filepath.Join(dir, "user.json"))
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
	hooks := packagedHooks(t, pluginDir)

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
		if len(hooks[hook]) != 1 {
			t.Fatalf("expected one packaged %s hook", hook)
		}
		command := hooks[hook][0].Command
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
					t.Logf("%v\nstdout: %q\nstderr: %s", err, stdout.String(), stderr.String())
					calls, err := os.ReadFile(trace)
					if err != nil {
						t.Fatalf("no launcher trace: %v", err)
					}
					t.Logf("launcher: %q", calls)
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
		"beforeReadFile":     {"hook"},
		"postToolUse":        {"hook"},
		"postToolUseFailure": {"hook"},
	}
	if len(hooks) != len(want) {
		t.Fatalf("expected %d packaged hooks, got %d", len(want), len(hooks))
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

	// When the binary exits non-zero without an answer, the event follows fail_mode.
	for mode, want := range map[string]string{"open": permissionAllow, "closed": permissionDeny} {
		t.Run("unreadable event, "+mode, func(t *testing.T) {
			t.Setenv("TRUSTGUARD_FAIL_MODE", mode)
			runAll(t, "preToolUse", "{", func(t *testing.T, stdout string, status int) {
				var got hookOutput
				if err := json.Unmarshal([]byte(stdout), &got); err != nil || got.Permission != want || status != 0 {
					t.Fatalf("status %d and %q, want permission %q", status, stdout, want)
				}
			})
		})
	}
}
