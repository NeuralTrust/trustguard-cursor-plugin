package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func agentRuntime(ctx context.Context, record daemonRecord, _ time.Time) string {
	for pid, depth := os.Getppid(), 0; pid > 1 && depth < maxAgentParentDepth && ctx.Err() == nil; depth++ {
		dir := filepath.Join("/proc", strconv.Itoa(pid))
		fi, err := os.Stat(dir)
		if err != nil || fi.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
			return ""
		}
		exe, err := os.Readlink(filepath.Join(dir, "exe"))
		if err != nil {
			return ""
		}
		stat, err := os.ReadFile(filepath.Join(dir, "stat"))
		if err != nil {
			return ""
		}
		end := strings.LastIndexByte(string(stat), ')')
		fields := strings.Fields(string(stat[end+1:]))
		if end < 0 || len(fields) < 20 {
			return ""
		}
		if pid == record.PID {
			boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
			if err != nil || record.StartTime != strings.TrimSpace(string(boot))+"/"+fields[19] {
				return ""
			}
			return exe
		}
		switch filepath.Base(exe) {
		case "sh", "bash", "zsh", "dash", "env", "fish":
			pid, err = strconv.Atoi(fields[1])
			if err != nil {
				return ""
			}
		default:
			return ""
		}
	}
	return ""
}

func bundledAgentRuntime(path, _ string) bool {
	const node = "/resources/app/resources/helpers/node"
	return path == "/usr/share/cursor"+node || path == "/opt/Cursor"+node ||
		path == "/opt/cursor"+node || path == "/usr/share/grok-build"+node
}
