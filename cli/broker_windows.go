//go:build windows

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"syscall"
	"unsafe"
)

var (
	modAdvapi32         = syscall.NewLazyDLL("advapi32.dll")
	modKernel32         = syscall.NewLazyDLL("kernel32.dll")
	procGetSecurityInfo = modAdvapi32.NewProc("GetSecurityInfo")
	procLocalFree       = modKernel32.NewProc("LocalFree")
)

const (
	seKernelObject           = 6
	ownerSecurityInformation = 0x1
)

// dialBroker opens the broker's pipe, if the system owns it: a user who created a pipe of that name while the agent was
// stopped owns it themselves, and is refused.
func dialBroker(_ context.Context, name string) (io.ReadWriteCloser, error) {
	f, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	if err := systemOwned(syscall.Handle(f.Fd())); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func objectOwnerSID(h syscall.Handle, kind uintptr) (string, error) {
	var owner *syscall.SID
	var sd uintptr
	r, _, _ := procGetSecurityInfo.Call(uintptr(h), kind, ownerSecurityInformation,
		uintptr(unsafe.Pointer(&owner)), 0, 0, 0, uintptr(unsafe.Pointer(&sd)))
	if r != 0 {
		return "", syscall.Errno(r)
	}
	defer procLocalFree.Call(sd)
	return owner.String()
}

func systemOwned(h syscall.Handle) error {
	sid, err := objectOwnerSID(h, seKernelObject)
	if err != nil {
		return fmt.Errorf("read the broker pipe's owner: %w", err)
	}
	switch sid {
	case "S-1-5-18", "S-1-5-32-544": // SYSTEM, Administrators
		return nil
	}
	return fmt.Errorf("the broker pipe is owned by %s, not the system", sid)
}
