package main

import (
	"context"
	"encoding/hex"
	"net/mail"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func localHeadlessEmail(ctx context.Context) string {
	remote := strings.ToLower(strings.TrimSpace(os.Getenv("CURSOR_CODE_REMOTE")))
	if (remote != "" && remote != "false" && remote != "0") ||
		os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" ||
		os.Getenv("SSH_CLIENT") != "" || os.Geteuid() == 0 || os.Geteuid() != os.Getuid() {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return ""
	}
	budget := 350 * time.Millisecond
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, time.Until(deadline)/4)
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	if !localAgentHost(ctx, home) {
		return ""
	}
	return cachedDesktopEmail(ctx, filepath.Join(home, "Library/Application Support/Cursor/User/globalStorage/state.vscdb"))
}

func macCommand(ctx context.Context, exe string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=/var/empty"}
	cmd.Dir = "/"
	return cmd.Output()
}

func cachedDesktopEmail(ctx context.Context, path string) string {
	sidecars := 0
	for _, suffix := range []string{"", "-wal", "-shm"} {
		fi, err := os.Lstat(path + suffix)
		if suffix != "" && os.IsNotExist(err) {
			continue
		}
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o022 != 0 ||
			fi.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
			return ""
		}
		if suffix != "" {
			sidecars++
		}
	}
	if sidecars == 1 {
		return ""
	}
	const query = `PRAGMA trusted_schema=OFF; PRAGMA query_only=ON;
SELECT hex(value) FROM ItemTable WHERE key='cursorAuth/cachedEmail'
AND length(CAST(value AS BLOB)) BETWEEN 1 AND 320 LIMIT 1;`
	raw, err := macCommand(ctx, "/usr/bin/sqlite3", "-batch", "-init", "/dev/null", "-safe", "-readonly", "-nofollow", "-noheader", path, query)
	if err != nil || ctx.Err() != nil {
		return ""
	}
	value, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return ""
	}
	email := looksLikeEmail(string(value))
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return ""
	}
	if hint := strings.TrimSpace(os.Getenv("CURSOR_USER_EMAIL")); hint != "" && !strings.EqualFold(hint, email) {
		return ""
	}
	return email
}
