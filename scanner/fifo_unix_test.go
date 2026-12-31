//go:build linux || darwin || freebsd

package scanner

import (
	"path/filepath"
	"syscall"
	"testing"
)

func TestNamedPipe(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe.jpg"), 0600); err != nil {
		t.Skip("named pipes unavailable")
	}
	got := scanOK(t, dir, nil, Options{})
	if len(got.Entries) != 0 {
		t.Fatal("included non-regular file")
	}
}
