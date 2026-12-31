package workbench

import (
	"syscall"
	"unsafe"
)

var (
	kernel      = syscall.NewLazyDLL("kernel32.dll")
	firstChange = kernel.NewProc("FindFirstChangeNotificationW")
	nextChange  = kernel.NewProc("FindNextChangeNotification")
	closeChange = kernel.NewProc("FindCloseChangeNotification")
)

type subscription struct{ handle syscall.Handle }

func subscribe(dir string) *subscription {
	if checkDirectory(dir) != nil {
		return nil
	}
	path, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return nil
	}
	// File and directory names, size and last write, recursively.
	h, _, _ := firstChange.Call(uintptr(unsafe.Pointer(path)), 1, 1|2|8|16)
	if syscall.Handle(h) == syscall.InvalidHandle {
		return nil
	}
	return &subscription{syscall.Handle(h)}
}

func (w *subscription) close() { closeChange.Call(uintptr(w.handle)) }

func (w *subscription) poll() (changed, lost bool) {
	status, err := syscall.WaitForSingleObject(w.handle, 0)
	if err != nil {
		return false, true
	}
	if status == syscall.WAIT_TIMEOUT {
		return false, false
	}
	ok, _, _ := nextChange.Call(uintptr(w.handle))
	return true, ok == 0
}
