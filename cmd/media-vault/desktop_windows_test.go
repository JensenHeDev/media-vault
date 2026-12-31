//go:build windows && (amd64 || arm64)

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// Exercise the native COM object without putting a modal dialog in the
// user's way during go test.
func TestFolderDialogOptions(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2)
	if err := hresult(hr); err != nil {
		t.Fatal(err)
	}
	defer ole.NewProc("CoUninitialize").Call()
	dlg, err := folderDialog()
	if err != nil {
		t.Fatal(err)
	}
	defer dlg.release()
	var flags uint32
	hr, _, _ = syscall.SyscallN(dlg.table[10], uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(&flags)))
	const want = 0x20 | 0x40 | 0x200 | 0x2000000
	if hresult(hr) != nil || flags&want != want {
		t.Fatal("folder picker flags", flags)
	}
}

// Use a real scanned root and an existing index, so removing a command
// cannot be confused with a failure to open the database.
func testRetiredEntrypoints(t *testing.T, command func(...string) *exec.Cmd, root string) {
	t.Helper()
	for _, args := range [][]string{
		{"desktop", "-web"}, {"desktop", "-no-browser"}, {"serve", "-port", "0", "-db", "index.db", root},
	} {
		cmd := command(args...)
		out, err := cmd.CombinedOutput()
		if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 ||
			strings.Contains(string(out), "http://") {
			t.Fatal("retired mode did not fail cleanly", args[0])
		}
		if _, err := os.Stat(filepath.Join(cmd.Dir, "MediaVault")); !os.IsNotExist(err) {
			t.Fatal("retired mode opened a profile")
		}
	}
}
