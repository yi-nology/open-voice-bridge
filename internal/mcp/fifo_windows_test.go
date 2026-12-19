//go:build windows

package mcp

import "testing"

func makeTestFIFO(t *testing.T, path string) {
	t.Helper()
	t.Skip("mkfifo is Unix-only")
}
