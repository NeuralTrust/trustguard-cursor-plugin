//go:build darwin || linux || windows

package main

import "testing"

func TestRemoteHookEnvironment(t *testing.T) {
	keys := []string{"CURSOR_CODE_REMOTE", "SSH_CONNECTION", "SSH_TTY", "SSH_CLIENT", "WSL_DISTRO_NAME", "WSL_INTEROP"}
	for _, key := range keys {
		t.Setenv(key, "")
	}
	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "1")
			if !remoteHookEnvironment() {
				t.Fatalf("ignored %s", key)
			}
		})
	}
	for _, value := range []string{"", "0", " FaLsE "} {
		t.Setenv("CURSOR_CODE_REMOTE", value)
		if remoteHookEnvironment() {
			t.Fatalf("treated CURSOR_CODE_REMOTE=%q as remote", value)
		}
	}
}
