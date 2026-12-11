//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
)

// dialBroker connects to the broker's socket at path, if root (or this user) owns it and its directory: no other user can
// stand in for the agent.
func dialBroker(ctx context.Context, path string) (io.ReadWriteCloser, error) {
	euid := os.Geteuid()
	trusted := func(fi os.FileInfo) bool {
		st, ok := fi.Sys().(*syscall.Stat_t)
		return ok && (st.Uid == 0 || int(st.Uid) == euid)
	}
	dir, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	if !dir.IsDir() || !trusted(dir) || dir.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("%s may be written by another user", filepath.Dir(path))
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return nil, errors.New(path + " is not a socket")
	}
	if !trusted(fi) {
		return nil, errors.New(path + " is not root's")
	}
	var d net.Dialer
	return d.DialContext(ctx, "unix", path)
}
