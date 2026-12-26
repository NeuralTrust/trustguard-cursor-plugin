//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

func localProfile(home, dir string) bool {
	return os.Geteuid() != 0 && os.Geteuid() == os.Getuid() &&
		(runtime.GOOS == "darwin" || filepath.Clean(dir) == filepath.Join(home, ".config"))
}

func ownedFile(_ string, fi os.FileInfo) bool {
	return fi.Mode().Perm()&0o022 == 0 && fi.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid())
}
