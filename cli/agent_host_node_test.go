//go:build linux || windows

package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestNodeReader(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("Node 24 is required for the desktop cache tests")
	}
	db := filepath.Join(t.TempDir(), "test user's state.vscdb")
	read := nodeReader(node)
	if _, err := read(t.Context(), db); err == nil {
		t.Fatal("opened a missing database")
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Fatal("lookup created a database")
	}
	const setup = `const db = new (require("node:sqlite").DatabaseSync)(process.argv[1]);
db.exec("CREATE TABLE ItemTable (key TEXT PRIMARY KEY, value BLOB)");
const insert = db.prepare("INSERT INTO ItemTable VALUES (?, ?)");
insert.run("other", "other@example.invalid");
insert.run("cursorAuth/cachedEmail", "person@example.invalid");
db.close();`
	cmd := exec.CommandContext(t.Context(), node, "-e", setup, "--", db)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture %v %s", err, out)
	}
	before, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("NODE_OPTIONS", "--invalid-test-option")
	t.Setenv("CURSOR_USER_EMAIL", "")
	raw, err := read(t.Context(), db)
	if err != nil || !strings.EqualFold(string(raw), hex.EncodeToString([]byte("person@example.invalid"))) {
		t.Fatalf("unexpected result from bundled SQLite, error %v", err)
	}
	after, err := os.ReadFile(db)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("changed the database")
	}
	if runtime.GOOS == "windows" && !localProfile(os.Getenv("USERPROFILE"), os.Getenv("APPDATA")) {
		t.Log("verified SQLite directly on a runner outside the supported user profile")
		return
	}
	if cachedDesktopEmail(t.Context(), db, read) != "person@example.invalid" {
		t.Fatal("missing user from local cache")
	}
	t.Setenv("CURSOR_USER_EMAIL", "conflict@example.invalid")
	if cachedDesktopEmail(t.Context(), db, read) != "" {
		t.Fatal("ignored conflicting Cursor email")
	}
}

func TestAgentParent(t *testing.T) {
	if home := os.Getenv("TEST_CURSOR_HOME"); home != "" {
		data, err := os.ReadFile(filepath.Join(home, ".grok", "agent-host-daemon", "daemon.json"))
		var record daemonRecord
		if err != nil || json.Unmarshal(data, &record) != nil || record.PID != os.Getppid() {
			t.Fatal("missing test parent")
		}
		node := agentRuntime(t.Context(), record, time.Now())
		if !strings.EqualFold(filepath.Base(node), filepath.Base(os.Getenv("TEST_CURSOR_NODE"))) {
			t.Fatal("did not identify the same-user Node process")
		}
		if desktopReader(t.Context(), home) != nil {
			t.Fatal("accepted a non-bundled runtime")
		}
		record.StartTime = "stale"
		if agentRuntime(t.Context(), record, time.Unix(1, 0)) != "" {
			t.Fatal("accepted a stale PID record")
		}
		return
	}
	home := t.TempDir()
	record := filepath.Join(home, ".grok", "agent-host-daemon", "daemon.json")
	if err := os.MkdirAll(filepath.Dir(record), 0700); err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const parent = `const fs = require("node:fs");
const record = {built:true, pid:process.pid};
if (process.platform === "linux") {
  const stat = fs.readFileSync("/proc/self/stat", "utf8");
  const boot = fs.readFileSync("/proc/sys/kernel/random/boot_id", "utf8").trim();
  record.startTime = boot + "/" + stat.slice(stat.lastIndexOf(")") + 2).split(" ")[19];
}
fs.writeFileSync(process.env.TEST_CURSOR_DAEMON_RECORD, JSON.stringify(record), {mode:0o600});
const result = require("node:child_process").spawnSync(process.argv[1], ["-test.run=^TestAgentParent$"], {stdio:"inherit"});
process.exit(result.status ?? 1);`
	cmd := exec.CommandContext(t.Context(), node, "-e", parent, "--", exe)
	cmd.Env = append(os.Environ(), "TEST_CURSOR_HOME="+home, "TEST_CURSOR_DAEMON_RECORD="+record, "TEST_CURSOR_NODE="+node)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("parent check %v %s", err, out)
	}
}

func TestBundledAgentRuntime(t *testing.T) {
	home := t.TempDir()
	path := "/usr/share/cursor/resources/app/resources/helpers/node"
	if runtime.GOOS == "windows" {
		path = filepath.Join(home, "AppData", "Local", "Programs", "cursor", "resources", "app", "resources", "helpers", "node.exe")
	}
	if !bundledAgentRuntime(path, home) || bundledAgentRuntime(path+".copy", home) ||
		bundledAgentRuntime(filepath.Join(home, "downloads", filepath.Base(path)), home) {
		t.Fatal("unexpected bundled runtime check")
	}
}
