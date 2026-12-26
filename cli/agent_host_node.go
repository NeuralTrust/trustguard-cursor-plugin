//go:build linux || windows

package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const maxDaemonRecordBytes = 4096

type daemonRecord struct {
	PID       int    `json:"pid"`
	Built     bool   `json:"built"`
	StartTime string `json:"startTime"`
}

func desktopReader(ctx context.Context, home string) cacheReader {
	path := filepath.Join(home, ".grok", "agent-host-daemon", "daemon.json")
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxDaemonRecordBytes || !ownedFile(path, fi) {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxDaemonRecordBytes+1))
	var record daemonRecord
	if err != nil || len(data) > maxDaemonRecordBytes || json.Unmarshal(data, &record) != nil || !record.Built || record.PID <= 1 {
		return nil
	}
	node := agentRuntime(ctx, record, fi.ModTime())
	if !bundledAgentRuntime(node, home) {
		return nil
	}
	return nodeReader(node)
}

func nodeReader(node string) cacheReader {
	const script = `const {DatabaseSync} = require("node:sqlite");
const db = new DatabaseSync(process.argv[1], {readOnly: true, allowExtension: false});
db.exec("PRAGMA trusted_schema=OFF; PRAGMA query_only=ON");
const row = db.prepare(process.argv[2]).get();
db.close();
if (row) process.stdout.write(row.email);`
	return func(ctx context.Context, path string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, node, "--no-warnings", "--no-addons", "--input-type=commonjs", "-e", script, "--", path, emailQuery)
		cmd.Dir = filepath.Dir(node)
		cmd.Env = []string{}
		cmd.WaitDelay = 50 * time.Millisecond
		return cmd.Output()
	}
}
