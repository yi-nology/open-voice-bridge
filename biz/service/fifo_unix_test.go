//go:build !windows

package service

import (
	"errors"
	"syscall"
	"testing"
)

func makeTestFIFO(t *testing.T, path string) {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
}

func isPipeSyncErr(err error) bool {
	return errors.Is(err, syscall.EINVAL)
}
