package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

func localAgentHost(ctx context.Context, home string) bool {
	for pid, depth := os.Getppid(), 0; pid > 1 && depth < maxAgentParentDepth; depth++ {
		out, err := macCommand(ctx, "/bin/ps", "-ww", "-p", strconv.Itoa(pid), "-o", "uid=,ppid=,comm=")
		fields := strings.Fields(string(out))
		if err != nil || len(fields) != 3 || fields[0] != strconv.Itoa(os.Getuid()) {
			return false
		}
		switch fields[2] {
		case "sh":
			// zsh can report the packaged launcher's interpreter as just "sh".
			// Check the executable before walking past a bare process name.
			if path := processPath(pid); path != "/bin/sh" && path != "/bin/bash" {
				return false
			}
			fallthrough
		case "/bin/sh", "/bin/zsh", "/bin/bash", "/usr/bin/env":
			pid, err = strconv.Atoi(fields[1])
			if err != nil {
				return false
			}
		case "grok-agents":
			return bundledAgentRuntime(processPath(pid)) &&
				hasAgentListener(ctx, pid, filepath.Join(home, ".grok/agent-host-daemon/daemon.sock"))
		default:
			return false
		}
	}
	return false
}

var macAgentRuntimes = []string{
	"/Applications/Grok Build.app/Contents/Resources/app/resources/helpers/node",
	"/Applications/Cursor.app/Contents/Resources/app/resources/helpers/node",
}

func bundledAgentRuntime(path string) bool {
	return slices.Contains(macAgentRuntimes, path)
}

const (
	procInfoCallPIDInfo   = 2
	procInfoCallPIDFDInfo = 3
	procPIDPathInfo       = 11
	procPIDListFDs        = 1
	procPIDFDSocketInfo   = 3
	procFDTypeSocket      = 2
	procFDInfoSize        = 8
	socketFDInfoSize      = 792
	soiFamilyOffset       = 184
	soiOptionsOffset      = 188
	unixBoundPathOffset   = 282
	unixPathSize          = len(syscall.RawSockaddrUnix{}.Path)
)

func procInfo(call, pid, flavor, arg int, buf []byte) (int, bool) {
	n, _, err := syscall.Syscall6(syscall.SYS_PROC_INFO, uintptr(call), uintptr(pid), uintptr(flavor),
		uintptr(arg), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return int(n), err == 0 && n <= uintptr(len(buf))
}

func processPath(pid int) string {
	var buf [4096]byte
	if _, ok := procInfo(procInfoCallPIDInfo, pid, procPIDPathInfo, 0, buf[:]); !ok {
		return ""
	}
	path, _, _ := bytes.Cut(buf[:], []byte{0})
	return string(path)
}

func hasAgentListener(ctx context.Context, pid int, path string) bool {
	var descriptors [1024 * procFDInfoSize]byte
	n, ok := procInfo(procInfoCallPIDInfo, pid, procPIDListFDs, 0, descriptors[:])
	if !ok || n%procFDInfoSize != 0 {
		return false
	}
	for i := 0; i < n && ctx.Err() == nil; i += procFDInfoSize {
		if binary.NativeEndian.Uint32(descriptors[i+4:]) != procFDTypeSocket {
			continue
		}
		fd := int(binary.NativeEndian.Uint32(descriptors[i:]))
		var info [socketFDInfoSize]byte
		got, ok := procInfo(procInfoCallPIDFDInfo, pid, procPIDFDSocketInfo, fd, info[:])
		if !ok || got != len(info) || binary.NativeEndian.Uint32(info[soiFamilyOffset:]) != syscall.AF_UNIX ||
			binary.NativeEndian.Uint16(info[soiOptionsOffset:])&syscall.SO_ACCEPTCONN == 0 {
			continue
		}
		address, _, terminated := bytes.Cut(info[unixBoundPathOffset:unixBoundPathOffset+unixPathSize], []byte{0})
		if terminated && string(address) == path {
			return true
		}
	}
	return false
}
