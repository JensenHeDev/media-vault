package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

type windowClass struct {
	size, style                        uint32
	proc                               uintptr
	classExtra, windowExtra            int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
	smallIcon                          uintptr
}

type windowRect struct{ Left, Top, Right, Bottom int32 }

type windowState struct {
	Bounds    windowRect
	Maximized bool
}

type vaultWindow struct {
	hwnd          uintptr
	session       *desktopSession
	controller    *webObject
	state         windowState
	ready, closed bool
	err           error
}

var (
	windowProc = syscall.NewCallback(dispatchWindow)
	windowMap  sync.Map // HWND -> *vaultWindow, only accessed by its own STA
	showWindow = user32.NewProc("ShowWindow")
	isIconic   = user32.NewProc("IsIconic")
	isZoomed   = user32.NewProc("IsZoomed")
)

func fitBounds(r, area windowRect) windowRect {
	width, height := area.Right-area.Left, area.Bottom-area.Top
	x, y := r.Left, r.Top
	dx, dy := r.Right-x, r.Bottom-y
	if dx < 380 || dy < 320 || dx > 65535 || dy > 65535 {
		dx, dy = min(1420, width*9/10), min(920, height*9/10)
		x, y = area.Left+(width-dx)/2, area.Top+(height-dy)/2
	}
	dx, dy = min(width, dx), min(height, dy)
	x = max(area.Left, min(x, area.Right-dx))
	y = max(area.Top, min(y, area.Bottom-dy))
	return windowRect{Left: x, Top: y, Right: x + dx, Bottom: y + dy}
}

func onScreen(bounds windowRect) windowRect {
	monitor, _, _ := user32.NewProc("MonitorFromRect").Call(uintptr(unsafe.Pointer(&bounds)), 2)
	var info struct {
		size         uint32
		screen, work windowRect
		flags        uint32
	}
	info.size = uint32(unsafe.Sizeof(info))
	ok, _, _ := user32.NewProc("GetMonitorInfoW").Call(monitor, uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		info.work = windowRect{Right: 1024, Bottom: 768}
	}
	return fitBounds(bounds, info.work)
}

func (w *vaultWindow) remember() {
	if !w.ready {
		return
	}
	if minimized, _, _ := isIconic.Call(w.hwnd); minimized != 0 {
		return
	}
	maximized, _, _ := isZoomed.Call(w.hwnd)
	w.state.Maximized = maximized != 0
	if !w.state.Maximized {
		user32.NewProc("GetWindowRect").Call(w.hwnd, uintptr(unsafe.Pointer(&w.state.Bounds)))
	}
}

func (w *vaultWindow) reposition() {
	r := onScreen(w.state.Bounds)
	if r != w.state.Bounds && !w.state.Maximized {
		user32.NewProc("SetWindowPos").Call(w.hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), 0x14)
	}
}

func (w *vaultWindow) show() {
	if minimized, _, _ := isIconic.Call(w.hwnd); minimized != 0 {
		showWindow.Call(w.hwnd, 9) // SW_RESTORE also restores a maximized window
	}
	w.reposition()
	mode := uintptr(5)
	if w.state.Maximized {
		mode = 3
	}
	showWindow.Call(w.hwnd, mode)
	// STARTUPINFO may have forced SW_HIDE on the first ShowWindow.
	if shown, _, _ := user32.NewProc("IsWindowVisible").Call(w.hwnd); shown == 0 {
		showWindow.Call(w.hwnd, mode)
	}
	w.visible(true)
	user32.NewProc("SetForegroundWindow").Call(w.hwnd)
}

func dispatchWindow(hwnd, msg, wp, lp uintptr) uintptr {
	if value, ok := windowMap.Load(hwnd); ok {
		w := value.(*vaultWindow)
		switch msg {
		case 0x10: // WM_CLOSE: unwind outside COM and window callbacks
			w.closed = true
			return 0
		case 0x05: // WM_SIZE
			if w.controller != nil {
				w.visible(wp != 1)
				if wp != 1 {
					w.resize()
				}
			}
			w.remember()
		case 0x03: // WM_MOVE
			w.remember()
			if w.controller != nil {
				w.controller.call(parentMoved)
			}
		case 0x07: // WM_SETFOCUS
			if w.controller != nil {
				w.controller.call(moveFocus, 0)
			}
		case 0x7e: // WM_DISPLAYCHANGE
			w.reposition()
		}
	}
	result, _, _ := user32.NewProc("DefWindowProcW").Call(hwnd, msg, wp, lp)
	return result
}

func runWindow(ctx context.Context, home string, session *desktopSession) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2)
	if err := hresult(hr); err != nil {
		return err
	}
	defer ole.NewProc("CoUninitialize").Call()

	class, _ := syscall.UTF16PtrFromString("MediaVault.Workbench")
	title, _ := syscall.UTF16PtrFromString("Media Vault")
	instance, _, _ := kernel32.NewProc("GetModuleHandleW").Call(0)
	icon, _, _ := user32.NewProc("LoadIconW").Call(instance, 1)
	cursor, _, _ := user32.NewProc("LoadCursorW").Call(0, 32512)
	wc := windowClass{proc: windowProc, instance: instance, icon: icon, cursor: cursor, name: class}
	wc.size = uint32(unsafe.Sizeof(wc))
	atom, _, err := user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		return err
	}
	defer user32.NewProc("UnregisterClassW").Call(atom, instance)

	w := &vaultWindow{session: session}
	file := filepath.Join(home, "window.json")
	if raw, err := os.ReadFile(file); err == nil {
		json.Unmarshal(raw, &w.state)
	}
	r := onScreen(w.state.Bounds)
	w.state.Bounds = r
	hwnd, _, err := user32.NewProc("CreateWindowExW").Call(0, atom, uintptr(unsafe.Pointer(title)),
		0x00cf0000|0x02000000, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), 0, 0, instance, 0)
	if hwnd == 0 {
		return err
	}
	w.hwnd = hwnd
	windowMap.Store(hwnd, w)
	defer func() {
		w.closed = true
		windowMap.Delete(hwnd)
		if w.ready {
			data, _ := json.Marshal(w.state)
			os.WriteFile(file, data, 0600)
		}
		if c := w.controller; c != nil {
			c.call(closeController)
			c.call(releaseCOM)
		}
		user32.NewProc("DestroyWindow").Call(hwnd)
	}()

	// Keep the host hidden until NavigationCompleted, including on failures.
	profile := filepath.Join(home, "WebView2")
	if err := os.MkdirAll(profile, 0700); err != nil {
		return err
	}
	session.startup.requested = time.Now()
	if err := webviewloader.CreateCoreWebView2EnvironmentWithOptions(w, webviewloader.WithUserDataFolder(profile)); err != nil {
		return err
	}
	timer, _, err := user32.NewProc("SetTimer").Call(hwnd, 1, 150, 0)
	if timer == 0 {
		return err
	}
	defer user32.NewProc("KillTimer").Call(hwnd, timer)
	deadline := time.Now().Add(15 * time.Second)
	var msg struct {
		hwnd    uintptr
		message uint32
		wp, lp  uintptr
		time    uint32
		x, y    int32
		private uint32
	}
	get := user32.NewProc("GetMessageW")
	translate := user32.NewProc("TranslateMessage")
	dispatch := user32.NewProc("DispatchMessageW")
	for !w.closed && w.err == nil && ctx.Err() == nil {
		ok, _, err := get.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ok) == -1 {
			return err
		}
		if ok == 0 {
			break
		}
		translate.Call(uintptr(unsafe.Pointer(&msg)))
		dispatch.Call(uintptr(unsafe.Pointer(&msg)))
		if !w.ready {
			if time.Now().After(deadline) {
				return errors.New("WebView2 startup timed out")
			}
			continue
		}
		select {
		case <-session.background:
			w.remember()
			w.visible(false)
			showWindow.Call(hwnd, 0)
		default:
		}
		if msg.message == 0x113 { // WM_TIMER keeps running while hidden.
			if result, err := windows.WaitForSingleObject(session.wake, 0); err != nil {
				return err
			} else if result == windows.WAIT_OBJECT_0 {
				w.show()
			}
		}
	}
	return w.err
}
