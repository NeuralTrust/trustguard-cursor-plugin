package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var queryProcessImage = modKernel32.NewProc("QueryFullProcessImageNameW")

func localProfile(home, dir string) bool {
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer func() { _ = token.Close() }()
	var elevated, size uint32
	if syscall.GetTokenInformation(token, syscall.TokenElevation, (*byte)(unsafe.Pointer(&elevated)), 4, &size) != nil || elevated != 0 {
		return false
	}
	profile, err := token.GetUserProfileDirectory()
	return err == nil && len(filepath.VolumeName(home)) == 2 && strings.EqualFold(profile, home) &&
		strings.EqualFold(dir, filepath.Join(home, "AppData", "Roaming"))
}

func tokenSID(token syscall.Token) string {
	user, err := token.GetTokenUser()
	if err != nil {
		return ""
	}
	sid, err := user.User.Sid.String()
	if err != nil {
		return ""
	}
	return sid
}

func currentSID() string {
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return ""
	}
	defer func() { _ = token.Close() }()
	return tokenSID(token)
}

func ownedFile(path string, fi os.FileInfo) bool {
	const seFileObject = 1
	if fi.Sys().(*syscall.Win32FileAttributeData).FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	owner, err := objectOwnerSID(syscall.Handle(f.Fd()), seFileObject)
	return err == nil && owner != "" && owner == currentSID()
}

func agentRuntime(ctx context.Context, record daemonRecord, written time.Time) string {
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return ""
	}
	defer func() { _ = syscall.CloseHandle(snapshot) }()
	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	parents := make(map[int]int)
	for err = syscall.Process32First(snapshot, &entry); err == nil; err = syscall.Process32Next(snapshot, &entry) {
		parents[int(entry.ProcessID)] = int(entry.ParentProcessID)
	}
	sid := currentSID()
	for pid, depth := parents[os.Getpid()], 0; pid > 1 && depth < maxAgentParentDepth && ctx.Err() == nil; depth++ {
		exe, started := processImage(pid, sid)
		if pid == record.PID {
			if started.After(written) {
				return ""
			}
			return exe
		}
		switch strings.ToLower(filepath.Base(exe)) {
		case "cmd.exe", "powershell.exe", "pwsh.exe", "sh.exe", "bash.exe":
			pid = parents[pid]
		default:
			return ""
		}
	}
	return ""
}

func processImage(pid int, sid string) (string, time.Time) {
	const queryLimitedInformation = 0x1000
	handle, err := syscall.OpenProcess(queryLimitedInformation, false, uint32(pid))
	if err != nil {
		return "", time.Time{}
	}
	defer func() { _ = syscall.CloseHandle(handle) }()
	var token syscall.Token
	if syscall.OpenProcessToken(handle, syscall.TOKEN_QUERY, &token) != nil {
		return "", time.Time{}
	}
	defer func() { _ = token.Close() }()
	if sid == "" || tokenSID(token) != sid {
		return "", time.Time{}
	}
	var created, exited, kernel, user syscall.Filetime
	if syscall.GetProcessTimes(handle, &created, &exited, &kernel, &user) != nil || exited != (syscall.Filetime{}) {
		return "", time.Time{}
	}
	var buf [1024]uint16
	size := uint32(len(buf))
	ok, _, _ := queryProcessImage.Call(uintptr(handle), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return "", time.Time{}
	}
	return syscall.UTF16ToString(buf[:size]), time.Unix(0, created.Nanoseconds())
}

func bundledAgentRuntime(path, home string) bool {
	for _, root := range []string{filepath.Join(home, "AppData", "Local", "Programs"), os.Getenv("ProgramFiles")} {
		if !filepath.IsAbs(root) || len(filepath.VolumeName(root)) != 2 {
			continue
		}
		for _, app := range []string{"Cursor", "Grok Build"} {
			if strings.EqualFold(path, filepath.Join(root, app, "resources", "app", "resources", "helpers", "node.exe")) {
				return true
			}
		}
	}
	return false
}
