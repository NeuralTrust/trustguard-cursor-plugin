package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestWindowsInstaller(t *testing.T) {
	release := []byte("release binary")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := w.Write(release); err != nil {
			t.Errorf("serve fixture: %v", err)
		}
	}))
	defer srv.Close()

	hooks := filepath.Join(t.TempDir(), "plugin folder", "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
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
	system := filepath.Join(os.Getenv("SystemRoot"), "System32")
	path := strings.Join([]string{system, filepath.Join(system, "WindowsPowerShell", "v1.0")}, ";")
	for _, shell := range []string{"powershell", "pwsh"} {
		t.Run(shell, func(t *testing.T) {
			if _, err := exec.LookPath(shell); err != nil {
				t.Skipf("%s unavailable", shell)
			}
			binDir := t.TempDir()
			cmd := exec.Command(shell, "-NoProfile", "-NonInteractive", "-Command", "./trustguard-hook.cmd")
			cmd.Dir = hooks
			cmd.Env = append(os.Environ(),
				"PATH="+path,
				"TRUSTGUARD_CURSOR_BIN_DIR="+binDir,
				"TRUSTGUARD_CURSOR_DOWNLOAD_BASE="+srv.URL,
				"TRUSTGUARD_CURSOR_SYSTEM_CONFIG="+filepath.Join(binDir, "system.json"),
				"TRUSTGUARD_CURSOR_CONFIG="+filepath.Join(binDir, "user.json"),
				"TRUSTGUARD_FAIL_MODE=closed",
			)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			var answer hookOutput
			if err != nil || json.Unmarshal(out, &answer) != nil || answer.Permission != permissionDeny {
				t.Fatalf("first event: %v, stdout %q, stderr %q", err, out, stderr.String())
			}

			lock := filepath.Join(binDir, "install-"+integrationVersion+".lock")
			deadline := time.Now().Add(20 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(lock); os.IsNotExist(err) {
					break
				} else if err != nil {
					t.Fatal(err)
				}
				time.Sleep(100 * time.Millisecond)
			}
			bin := filepath.Join(binDir, "trustguard-cursor-"+integrationVersion+".exe")
			if got, err := os.ReadFile(bin); err != nil || !bytes.Equal(got, release) {
				t.Fatalf("installed %q, %v, stderr %q", got, err, stderr.String())
			}
		})
	}
}
