package main

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Re-exec the test binary as the agent and the hook. Only the hook subprocess
// substitutes the test executable for the bundled runtime. The process walk,
// socket, packaged launcher, SQLite lookup and collector request are real.
func TestZshHeadlessPrompt(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("TEST_CURSOR_HOOK") == exe {
		agentExe, err := filepath.EvalSymlinks(exe)
		if err != nil {
			t.Fatal(err)
		}
		macAgentRuntimes = []string{agentExe}
		if err := runHook(os.Stdin, os.Stdout, loadConfig()); err != nil {
			t.Fatal(err)
		}
		os.Exit(0) // keep the test runner's PASS out of the hook response
	}
	if os.Args[0] != "grok-agents" {
		cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestZshHeadlessPrompt$")
		cmd.Args[0] = "grok-agents"
		cmd.Env = []string{"PATH=/usr/bin:/bin", "GORACE=atexit_sleep_ms=0", "GOCOVERDIR=" + os.Getenv("GOCOVERDIR")}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("test agent: %v\n%s", err, out)
		}
		return
	}

	home := setupTestAgent(t)
	const plugin = "../trustguard"
	const event = `{"hook_event_name":"beforeSubmitPrompt","cursor_version":"headless","user_email":null,"prompt":"hello"}`
	hooks := packagedHooks(t, plugin)["beforeSubmitPrompt"]
	if len(hooks) != 1 {
		t.Fatal("expected one packaged prompt hook")
	}
	command := hooks[0].Command
	heredoc := command + " <<'EOF'\n" + event + "\nEOF"
	for _, tc := range []struct {
		name, argv0, script, stdin string
		wantEmail                  bool
	}{
		{"stdin", "/bin/zsh", command, event, true},
		{"remote", "/bin/zsh", "CURSOR_CODE_REMOTE=1 " + command, event, false},
		{"heredoc", "/bin/zsh", heredoc, "", true},
		{"eval-heredoc", "/bin/zsh", `eval "$1"`, "", true},
		// Keep zsh in the process tree with argv[0] set to sh. Its executable
		// isn't a system sh, so the hook must skip the lookup and still block.
		{"different executable named sh", "sh", command + "\nexit $?", event, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, captured := stubGuard(t, EvaluateResponse{Status: "block"})
			cmd := exec.CommandContext(t.Context(), "/bin/zsh", "-f", "-c", tc.script, "hook", heredoc)
			cmd.Args[0] = tc.argv0
			cmd.Dir = plugin
			cmd.Stdin = strings.NewReader(tc.stdin)
			cmd.Env = []string{
				"HOME=" + home, "PATH=" + home + ":/usr/bin:/bin", "TEST_CURSOR_HOOK=" + exe,
				"GORACE=atexit_sleep_ms=0", "GOCOVERDIR=" + os.Getenv("GOCOVERDIR"),
				"TRUSTGUARD_CURSOR_SYSTEM_CONFIG=" + filepath.Join(home, "system.json"),
				"TRUSTGUARD_CURSOR_DOWNLOAD_BASE=http://127.0.0.1:9", "TRUSTGUARD_BROKER=off",
				"TRUSTGUARD_DATA_URL=" + srv.URL, "TRUSTGUARD_API_KEY=tgk_test",
			}
			var stderr strings.Builder
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			srv.Close()
			var reply hookOutput
			if err != nil || json.Unmarshal(out, &reply) != nil || reply.Continue == nil || *reply.Continue {
				t.Fatalf("expected blocked prompt: %v: %s (stderr: %s)", err, out, stderr.String())
			}
			email := userEmailAttr(t, captured)
			source := hookAttr(t, captured, "source")["email_source"]
			if tc.wantEmail {
				if email != "person@example.invalid" || source != "desktop_cache" {
					t.Fatal("missing desktop email or source")
				}
			} else if email != "" || source != nil {
				t.Fatal("unexpected email fallback")
			}
		})
	}
}

func setupTestAgent(t *testing.T) string {
	t.Helper()
	// Use a short home so the listener fits in a Darwin socket address.
	home, err := os.MkdirTemp("/private/tmp", "tg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	agent := filepath.Join(home, ".grok", "agent-host-daemon")
	db := filepath.Join(home, "Library/Application Support/Cursor/User/globalStorage/state.vscdb")
	for _, dir := range []string{agent, filepath.Dir(db)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("unix", filepath.Join(agent, "daemon.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	const seed = `CREATE TABLE ItemTable (key TEXT PRIMARY KEY, value BLOB);
INSERT INTO ItemTable VALUES ('cursorAuth/cachedEmail','person@example.invalid');`
	if out, err := exec.Command("/usr/bin/sqlite3", "-batch", "-init", "/dev/null", db, seed).CombinedOutput(); err != nil {
		t.Fatalf("seed desktop cache: %v: %s", err, out)
	}
	const hook = "#!/bin/sh\nexec \"$TEST_CURSOR_HOOK\" -test.run=^TestZshHeadlessPrompt$\n"
	if err := os.WriteFile(filepath.Join(home, "trustguard-cursor"), []byte(hook), 0o700); err != nil {
		t.Fatal(err)
	}
	return home
}
