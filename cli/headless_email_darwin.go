package main

import (
	"context"
	"os/exec"
)

func desktopReader(ctx context.Context, home string) cacheReader {
	if !localAgentHost(ctx, home) {
		return nil
	}
	return readMacCache
}

func macCommand(ctx context.Context, exe string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=/var/empty"}
	cmd.Dir = "/"
	return cmd.Output()
}

func readMacCache(ctx context.Context, path string) ([]byte, error) {
	return macCommand(ctx, "/usr/bin/sqlite3", "-batch", "-init", "/dev/null", "-safe", "-readonly", "-nofollow", "-noheader", path,
		"PRAGMA trusted_schema=OFF; PRAGMA query_only=ON; "+emailQuery)
}
