//go:build windows

package service

import "testing"

func makeTestFIFO(t *testing.T, path string) {
	t.Helper()
	t.Skip("mkfifo is Unix-only")
}

func isPipeSyncErr(err error) bool { return false }
