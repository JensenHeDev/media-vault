package main

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

// Native IFileOpenDialog in folder mode. Use the shell's multi-selection
// support without requiring PowerShell, a WebView, or a browser upload.
var (
	ole               = syscall.NewLazyDLL("ole32.dll")
	fileOpenDialog    = syscall.GUID{Data1: 0xdc1c5a9c, Data2: 0xe88a, Data3: 0x4dde, Data4: [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	iidFileOpenDialog = syscall.GUID{Data1: 0xd57c7288, Data2: 0xd4ad, Data3: 0x4768, Data4: [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
)

type shellObject struct{ table *[29]uintptr }

func (obj *shellObject) release() {
	syscall.SyscallN(obj.table[2], uintptr(unsafe.Pointer(obj)))
}

func hresult(hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("Windows shell HRESULT 0x%08x", uint32(hr))
	}
	return nil
}

func folderDialog() (*shellObject, error) {
	var dlg *shellObject
	hr, _, _ := ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&fileOpenDialog)), 0, 1,
		uintptr(unsafe.Pointer(&iidFileOpenDialog)), uintptr(unsafe.Pointer(&dlg)))
	if err := hresult(hr); err != nil {
		return nil, err
	}
	// IFileDialog::GetOptions / SetOptions. Pick real directories, allow
	// multiselect and leave the shell's recent documents list untouched.
	var flags uint32
	hr, _, _ = syscall.SyscallN(dlg.table[10], uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(&flags)))
	if err := hresult(hr); err != nil {
		dlg.release()
		return nil, err
	}
	hr, _, _ = syscall.SyscallN(dlg.table[9], uintptr(unsafe.Pointer(dlg)), uintptr(flags)|0x20|0x40|0x200|0x2000000)
	if err := hresult(hr); err != nil {
		dlg.release()
		return nil, err
	}
	return dlg, nil
}

func pickFolders() ([]string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2) // apartment threaded
	if err := hresult(hr); err != nil {
		return nil, err
	}
	defer ole.NewProc("CoUninitialize").Call()
	dlg, err := folderDialog()
	if err != nil {
		return nil, err
	}
	defer dlg.release()
	hr, _, _ = syscall.SyscallN(dlg.table[3], uintptr(unsafe.Pointer(dlg)), 0) // Show
	if uint32(hr) == 0x800704c7 {
		return []string{}, nil
	} // user cancelled
	if err := hresult(hr); err != nil {
		return nil, err
	}
	var items *shellObject
	hr, _, _ = syscall.SyscallN(dlg.table[27], uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(&items))) // GetResults
	if err := hresult(hr); err != nil {
		return nil, err
	}
	defer items.release()
	var count uint32
	hr, _, _ = syscall.SyscallN(items.table[7], uintptr(unsafe.Pointer(items)), uintptr(unsafe.Pointer(&count))) // GetCount
	if err := hresult(hr); err != nil {
		return nil, err
	}
	paths := make([]string, 0, count)
	for i := range count {
		path, err := shellPath(items, i)
		if err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, nil
}

func shellPath(items *shellObject, i uint32) (string, error) {
	var item *shellObject
	hr, _, _ := syscall.SyscallN(items.table[8], uintptr(unsafe.Pointer(items)), uintptr(i), uintptr(unsafe.Pointer(&item))) // GetItemAt
	if err := hresult(hr); err != nil {
		return "", err
	}
	defer item.release()
	var name *uint16
	hr, _, _ = syscall.SyscallN(item.table[5], uintptr(unsafe.Pointer(item)), 0x80058000, uintptr(unsafe.Pointer(&name))) // SIGDN_FILESYSPATH
	if err := hresult(hr); err != nil {
		return "", err
	}
	defer ole.NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(name)))
	n, _, _ := kernel32.NewProc("lstrlenW").Call(uintptr(unsafe.Pointer(name)))
	return syscall.UTF16ToString(unsafe.Slice(name, n)), nil
}
