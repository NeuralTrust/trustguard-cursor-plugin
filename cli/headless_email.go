//go:build darwin || linux || windows

package main

import (
	"context"
	"encoding/hex"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxAgentParentDepth = 5
	maxEmailLookupTime  = 350 * time.Millisecond
)

const emailQuery = `SELECT hex(value) AS email FROM ItemTable WHERE key='cursorAuth/cachedEmail'
AND length(CAST(value AS BLOB)) BETWEEN 1 AND 320 LIMIT 1`

type cacheReader func(context.Context, string) ([]byte, error)

func remoteHookEnvironment() bool {
	remote := strings.ToLower(strings.TrimSpace(os.Getenv("CURSOR_CODE_REMOTE")))
	return (remote != "" && remote != "false" && remote != "0") ||
		os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" ||
		os.Getenv("SSH_CLIENT") != "" || os.Getenv("WSL_DISTRO_NAME") != "" ||
		os.Getenv("WSL_INTEROP") != ""
}

// localHeadlessEmail reads the desktop account only for a verified local agent.
func localHeadlessEmail(ctx context.Context) string {
	if remoteHookEnvironment() {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return ""
	}
	dir, err := os.UserConfigDir()
	if err != nil || !filepath.IsAbs(dir) || !localProfile(home, dir) {
		return ""
	}
	budget := maxEmailLookupTime
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, time.Until(deadline)/4)
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	if ctx.Err() != nil {
		return ""
	}
	read := desktopReader(ctx, home)
	if read == nil || ctx.Err() != nil {
		return ""
	}
	return cachedDesktopEmail(ctx, filepath.Join(dir, "Cursor", "User", "globalStorage", "state.vscdb"), read)
}

func cachedDesktopEmail(ctx context.Context, path string, read cacheReader) string {
	sidecars := 0
	for _, suffix := range []string{"", "-wal", "-shm"} {
		fi, err := os.Lstat(path + suffix)
		if suffix != "" && os.IsNotExist(err) {
			continue
		}
		if err != nil || !fi.Mode().IsRegular() || !ownedFile(path+suffix, fi) {
			return ""
		}
		if suffix != "" {
			sidecars++
		}
	}
	if sidecars == 1 || ctx.Err() != nil {
		return ""
	}
	raw, err := read(ctx, path)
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
