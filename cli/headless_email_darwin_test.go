package main

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentRuntime(t *testing.T) {
	for _, app := range []string{"Cursor", "Grok Build"} {
		path := "/Applications/" + app + ".app/Contents/Resources/app/resources/helpers/node"
		if !bundledAgentRuntime(path) || bundledAgentRuntime("/tmp"+path) || bundledAgentRuntime(path+".copy") {
			t.Fatal("expected only the installed bundled runtime")
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil || processPath(os.Getpid()) != exe || bundledAgentRuntime(exe) {
		t.Fatal("unexpected process path")
	}
	if localAgentHost(t.Context(), t.TempDir()) {
		t.Fatal("test runner must not count as a local agent")
	}
}

func TestAgentListener(t *testing.T) {
	dir, err := os.MkdirTemp("/private/tmp", "tg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "daemon.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	if !hasAgentListener(t.Context(), os.Getpid(), path) || hasAgentListener(t.Context(), os.Getpid(), path+".other") {
		t.Fatal("expected only the exact listening socket")
	}
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if hasAgentListener(t.Context(), os.Getpid(), path) {
		t.Fatal("matched a closed socket")
	}
}

func TestCachedDesktopEmail(t *testing.T) {
	t.Setenv("CURSOR_USER_EMAIL", "")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "state.vscdb")
	run := func(query string) {
		t.Helper()
		cmd := exec.Command("/usr/bin/sqlite3", "-batch", "-init", "/dev/null", path, query)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fixture %v %s", err, out)
		}
	}
	check := func(expected string) {
		t.Helper()
		if got := cachedDesktopEmail(t.Context(), path, readMacCache); got != expected {
			t.Fatal("unexpected cached email")
		}
	}
	check("")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("missing database was created")
	}
	run(`CREATE TABLE ItemTable (key TEXT PRIMARY KEY, value BLOB);
 INSERT INTO ItemTable VALUES ('unrelated','wrong@example.invalid'),('cursorAuth/cachedEmail','alice@example.invalid');`)
	check("alice@example.invalid")
	t.Setenv("CURSOR_USER_EMAIL", "other@example.invalid")
	check("")
	t.Setenv("CURSOR_USER_EMAIL", "ALICE@example.invalid")
	check("alice@example.invalid")
	t.Setenv("CURSOR_USER_EMAIL", "")
	for _, tc := range []struct{ value, want string }{
		{"bob@example.invalid", "bob@example.invalid"},
		{"", ""}, {"not-an-email", ""}, {"Alice <alice@example.invalid>", ""},
		{"cursor:alice@example.invalid", ""}, {"alice@example.invalid\nbob@example.invalid", ""},
		{strings.Repeat("x", 321) + "@a.invalid", ""},
	} {
		run("UPDATE ItemTable SET value='" + tc.value + "' WHERE key='cursorAuth/cachedEmail'")
		check(tc.want)
	}
	run("DELETE FROM ItemTable WHERE key='cursorAuth/cachedEmail'")
	check("")
	run("INSERT INTO ItemTable VALUES ('cursorAuth/cachedEmail','alice@example.invalid')")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if cachedDesktopEmail(ctx, path, readMacCache) != "" {
		t.Fatal("canceled lookup returned an email")
	}
	if err := os.Symlink(path, path+".link"); err != nil {
		t.Fatal(err)
	}
	if cachedDesktopEmail(t.Context(), path+".link", readMacCache) != "" {
		t.Fatal("read symlinked database")
	}
	if err := os.Chmod(path, 0666); err != nil {
		t.Fatal(err)
	}
	check("")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+"-wal", nil, 0600); err != nil {
		t.Fatal(err)
	}
	check("")
}
