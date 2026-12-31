package main

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/combridge"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

// Slots from the original (unversioned) WebView2 Win32 interfaces.
// Only use the loader and COM bridge. The generated high-level package
// registers incompatible callbacks at init, even in a CLI-only process.
type webObject struct{ table *[61]uintptr }

//go:uintptrescapes
func (o *webObject) call(slot int, args ...uintptr) error {
	hr, _, _ := syscall.SyscallN(o.table[slot], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return hresult(hr)
}

const (
	addRef          = 1
	releaseCOM      = 2
	setVisible      = 4
	setBounds       = 6
	moveFocus       = 12
	parentMoved     = 23
	closeController = 24
	getCoreView     = 25
	getSettings     = 3
	navigate        = 5
	onStarting      = 7
	onCompleted     = 15
	onFailure       = 25
	onPopup         = 44
	onResource      = 55
	filterResource  = 57
)

// All objects and callbacks live on the window's STA. combridge supplies
// IUnknown and holds references until WebView2 releases each event handler.
type controllerReady interface {
	controllerCreated(uintptr, *webObject)
}
type navigationStarting interface {
	navigating(*webObject)
}
type navigationDone interface {
	loaded(*webObject)
}
type popup interface {
	denyPopup(*webObject)
}
type resourceRequested interface {
	requesting(*webObject)
}
type processFailure interface {
	failed(*webObject)
}

func init() {
	// Event interface IDs from the WebView2 Win32 SDK.
	combridge.RegisterVTable[combridge.IUnknown, controllerReady]("{6C4819F3-C9B7-4260-8127-C9F5BDE7F68C}",
		func(this, hr uintptr, c *webObject) uintptr {
			combridge.Resolve[controllerReady](this).controllerCreated(hr, c)
			return 0
		})
	combridge.RegisterVTable[combridge.IUnknown, navigationStarting]("{9ADBE429-F36D-432B-9DDC-F8881FBD76E3}",
		func(this, _ uintptr, args *webObject) uintptr {
			combridge.Resolve[navigationStarting](this).navigating(args)
			return 0
		})
	combridge.RegisterVTable[combridge.IUnknown, navigationDone]("{D33A35BF-1C49-4F98-93AB-006E0533FE1C}",
		func(this, _ uintptr, args *webObject) uintptr {
			combridge.Resolve[navigationDone](this).loaded(args)
			return 0
		})
	combridge.RegisterVTable[combridge.IUnknown, popup]("{D4C185FE-C81C-4989-97AF-2D3FA7AB5651}",
		func(this, _ uintptr, args *webObject) uintptr {
			combridge.Resolve[popup](this).denyPopup(args)
			return 0
		})
	combridge.RegisterVTable[combridge.IUnknown, resourceRequested]("{AB00B74C-15F1-4646-80E8-E76341D25D71}",
		func(this, _ uintptr, args *webObject) uintptr {
			combridge.Resolve[resourceRequested](this).requesting(args)
			return 0
		})
	combridge.RegisterVTable[combridge.IUnknown, processFailure]("{79E0AEA4-990B-42D9-AA1D-0FCC2E5BC7F1}",
		func(this, _ uintptr, args *webObject) uintptr {
			combridge.Resolve[processFailure](this).failed(args)
			return 0
		})
}

func (w *vaultWindow) EnvironmentCompleted(hr webviewloader.HRESULT, env *webviewloader.ICoreWebView2Environment) webviewloader.HRESULT {
	if w.closed {
		return 0
	}
	if hr < 0 || env == nil {
		w.err = fmt.Errorf("WebView2 environment: 0x%08x", uint32(hr))
		return 0
	}
	w.session.startup.environment = time.Now()
	cb := combridge.New[controllerReady](w)
	defer cb.Close()
	// ICoreWebView2Environment::CreateCoreWebView2Controller
	e := (*webObject)(unsafe.Pointer(env))
	w.err = e.call(3, w.hwnd, cb.Ref())
	return 0
}

func addEvent[T any](v *webObject, slot int, handler T) error {
	cb := combridge.New[T](handler)
	defer cb.Close()
	var token int64
	return v.call(slot, cb.Ref(), uintptr(unsafe.Pointer(&token)))
}

func (w *vaultWindow) controllerCreated(hr uintptr, c *webObject) {
	if w.closed {
		return
	}
	if int32(hr) < 0 || c == nil {
		w.err = fmt.Errorf("WebView2 controller: 0x%08x", uint32(hr))
		return
	}
	w.session.startup.controller = time.Now()
	c.call(addRef)
	w.controller = c
	w.err = w.configure()
}

func (w *vaultWindow) configure() error {
	var v, settings *webObject
	if err := w.controller.call(getCoreView, uintptr(unsafe.Pointer(&v))); err != nil {
		return err
	}
	defer v.call(releaseCOM)
	if err := v.call(getSettings, uintptr(unsafe.Pointer(&settings))); err != nil {
		return err
	}
	defer settings.call(releaseCOM)
	// Disable web messaging, status bar, dev tools, context menus and host objects.
	for _, slot := range []int{6, 10, 12, 14, 16} {
		if err := settings.call(slot, 0); err != nil {
			return err
		}
	}
	filter, err := windows.UTF16PtrFromString(w.session.page + "*")
	if err != nil {
		return err
	}
	if err := errors.Join(
		addEvent[resourceRequested](v, onResource, w),
		v.call(filterResource, uintptr(unsafe.Pointer(filter)), 0), // ALL contexts, including media
		addEvent[navigationStarting](v, onStarting, w),
		addEvent[navigationDone](v, onCompleted, w),
		addEvent[popup](v, onPopup, w),
		addEvent[processFailure](v, onFailure, w),
		w.resize(),
	); err != nil {
		return err
	}
	uri, err := windows.UTF16PtrFromString(w.session.page)
	if err != nil {
		return err
	}
	w.session.startup.navigating = time.Now()
	return v.call(navigate, uintptr(unsafe.Pointer(uri)))
}

func (w *vaultWindow) requesting(args *webObject) {
	if w.closed || w.err != nil {
		return
	}
	if err := w.authorizeResource(args); err != nil {
		w.err = err
	}
}

// WebView2 filters may match more than expected. Check the full numeric
// origin including the trailing slash before attaching the private header.
func (w *vaultWindow) authorizeResource(args *webObject) error {
	var request, headers *webObject
	if err := args.call(3, uintptr(unsafe.Pointer(&request))); err != nil {
		return err
	}
	defer request.call(releaseCOM)
	var uri *uint16
	if err := request.call(3, uintptr(unsafe.Pointer(&uri))); err != nil {
		return err
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(uri))
	if uri == nil || !strings.HasPrefix(windows.UTF16PtrToString(uri), w.session.page) {
		return nil
	}
	if err := request.call(9, uintptr(unsafe.Pointer(&headers))); err != nil {
		return err
	}
	defer headers.call(releaseCOM)
	key, _ := windows.UTF16PtrFromString("Authorization")
	value, err := windows.UTF16PtrFromString(w.session.authorization)
	if err != nil {
		return err
	}
	return headers.call(6, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(value)))
}

func (w *vaultWindow) navigating(args *webObject) {
	var uri *uint16
	err := args.call(3, uintptr(unsafe.Pointer(&uri))) // get_Uri
	if uri != nil {
		defer windows.CoTaskMemFree(unsafe.Pointer(uri))
	}
	if err != nil || uri == nil || windows.UTF16PtrToString(uri) != w.session.page {
		args.call(8, 1) // put_Cancel
	}
}

func (w *vaultWindow) denyPopup(args *webObject) {
	args.call(6, 1) // put_Handled
}

func (w *vaultWindow) loaded(args *webObject) {
	if w.closed || w.ready {
		return
	}
	var ok int32
	if err := args.call(3, uintptr(unsafe.Pointer(&ok))); err != nil || ok == 0 || !w.session.opened.Load() {
		w.err = errors.New("WebView2 could not load the local workbench")
		return
	}
	w.session.startup.loaded = time.Now()
	w.ready = true
	w.show()
}

func (w *vaultWindow) failed(args *webObject) {
	// A crashed browser or renderer can otherwise leave the user with a blank window.
	var kind int32
	if err := args.call(3, uintptr(unsafe.Pointer(&kind))); err != nil || kind <= 1 {
		w.err = errors.New("WebView2 process exited")
	}
}

func (w *vaultWindow) resize() error {
	var r windowRect
	user32.NewProc("GetClientRect").Call(w.hwnd, uintptr(unsafe.Pointer(&r)))
	return w.controller.call(setBounds, uintptr(unsafe.Pointer(&r)))
}

func (w *vaultWindow) visible(show bool) {
	if c := w.controller; c != nil {
		var flag uintptr
		if show {
			flag = 1
		}
		c.call(setVisible, flag)
	}
}
