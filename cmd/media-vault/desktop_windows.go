package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"media-vault/internal/workbench"
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	user32   = syscall.NewLazyDLL("user32.dll")
)

// Only read preferences on the error path. A normal launch reads them once
// in OpenDesktop. Existing profiles without language use the original Chinese.
func launchLanguage(home string) string {
	var prefs struct {
		Language string `json:"language"`
	}
	if data, err := os.ReadFile(filepath.Join(home, "folders.json")); err == nil && json.Unmarshal(data, &prefs) == nil {
		switch prefs.Language {
		case "en":
			return "en"
		case "", "zh-CN":
			return "zh-CN"
		}
	}
	id, _, _ := kernel32.NewProc("GetUserDefaultUILanguage").Call()
	if id&0x3ff == 4 {
		return "zh-CN"
	}
	return "en"
}

type launchFailure struct {
	cause    error
	language string
}

func (e *launchFailure) Unwrap() error { return e.cause }
func (e *launchFailure) Error() string {
	if e.language == "zh-CN" {
		return "无法启动媒体库。\n" + e.cause.Error()
	}
	switch {
	case errors.Is(e.cause, errProfileBusy):
		return "This profile is in use. Quit the older Media Vault instance and try again."
	case errors.Is(e.cause, errDesktopWindow):
		return "Cannot open the desktop window. Install or repair Microsoft Edge WebView2 Evergreen Runtime and check that the profile folder is writable."
	default:
		return "Cannot open Media Vault. Check the local profile folder, folders.json and folder permissions."
	}
}

func launchError(err error) {
	msg, _ := syscall.UTF16PtrFromString(err.Error())
	title, _ := syscall.UTF16PtrFromString("Media Vault")
	user32.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(msg)), uintptr(unsafe.Pointer(title)), 0x10)
}

// The OS releases the exclusive handle on exit, including after a crash.
// Opening the lock never truncates or writes its contents.
func lockProfile(home string) (*os.File, error) {
	name := filepath.Join(home, "desktop.lock")
	ptr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	handle, err := syscall.CreateFile(ptr, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil,
		syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(handle), name), nil
}

// Name the auto-reset event by directory identity so case differences and
// junction aliases resolve to the same instance. It only means "show".
func wakeName(home string) (*uint16, error) {
	dir, err := os.Open(home)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(dir.Fd()), &info); err != nil {
		return nil, err
	}
	return windows.UTF16PtrFromString(fmt.Sprintf("Local\\MediaVault.Show.v1.%08x.%08x%08x",
		info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow))
}

func activate(ctx context.Context, name *uint16) error {
	// Another launch may have acquired the lock just before creating the event.
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	retry := time.NewTicker(50 * time.Millisecond)
	defer retry.Stop()
	for {
		event, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, name)
		if err == nil {
			defer windows.CloseHandle(event)
			if windows.SetEvent(event) == nil {
				return nil
			}
			break
		}
		if !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errProfileBusy
		case <-retry.C:
		}
	}
	return errProfileBusy
}

type desktopWindow func(context.Context, string, *desktopSession) error

func desktop(parent context.Context, args []string, stderr io.Writer) error {
	err := launch(parent, args, stderr, runWindow)
	if err == nil {
		return nil
	}
	// Do not interpret a malformed command line as a profile location.
	var home string
	if len(args) == 2 && (args[0] == "-data" || args[0] == "--data") {
		home = args[1]
	}
	if len(args) == 1 && (strings.HasPrefix(args[0], "-data=") || strings.HasPrefix(args[0], "--data=")) {
		_, home, _ = strings.Cut(args[0], "=")
	}
	if len(args) > 0 && home == "" {
		return err
	}
	if home == "" {
		if base, readErr := os.UserCacheDir(); readErr == nil {
			home = filepath.Join(base, "MediaVault")
		}
	}
	if home == "" || strings.HasPrefix(filepath.ToSlash(home), "//") {
		return err
	}
	return &launchFailure{cause: err, language: launchLanguage(home)}
}

func launch(parent context.Context, args []string, stderr io.Writer, window desktopWindow) error {
	started := time.Now()
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(windows.CurrentProcess(), &created, &exited, &kernel, &user) == nil {
		started = time.Unix(0, created.Nanoseconds())
	}
	flags := flag.NewFlagSet("desktop", flag.ContinueOnError)
	flags.SetOutput(stderr)
	dir := flags.String("data", "", "local desktop profile directory")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New(usage)
	}
	if *dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return err
		}
		*dir = filepath.Join(base, "MediaVault")
	}
	home, err := filepath.Abs(*dir)
	if err != nil || strings.HasPrefix(filepath.ToSlash(home), "//") {
		return errors.New("请选择本机数据目录")
	}
	if err := os.MkdirAll(home, 0700); err != nil {
		return err
	}
	name, err := wakeName(home)
	if err != nil {
		return err
	}
	lock, err := lockProfile(home)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return activate(parent, name)
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	wake, err := windows.CreateEvent(nil, 0, 0, name)
	if wake != 0 {
		defer windows.CloseHandle(wake)
	}
	if err != nil {
		return errProfileBusy
	}

	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	session := newDesktopSession(ln, wake)
	// The loopback listener can queue navigation while the indexes open.
	// Start WebView2 on the UI thread immediately. The worker owns the app
	// until the server has stopped, and must finish before unlocking home.
	stopped := make(chan error, 1)
	go func() {
		defer cancel()
		app, err := workbench.OpenDesktop(home, pickFolders, cancel)
		if err != nil {
			stopped <- err
			return
		}
		app.SetLaunchTime(started)
		app.SetBackground(func() error {
			select {
			case session.background <- struct{}{}:
				return nil
			default:
				return errors.New("窗口正在切换，请稍后重试。")
			}
		})
		if ctx.Err() == nil {
			err = session.serve(ctx, ln, app)
		}
		cancel()
		app.Close()
		stopped <- err
	}()
	windowErr := window(ctx, home, session)
	cancel()
	if t := session.startup; !t.loaded.IsZero() && os.Getenv("MEDIA_VAULT_STARTUP_TIMING") == "1" {
		fmt.Fprintf(stderr, "webview_ms request=%d environment=%d controller=%d navigate=%d loaded=%d\n",
			t.requested.Sub(started).Milliseconds(), t.environment.Sub(started).Milliseconds(),
			t.controller.Sub(started).Milliseconds(), t.navigating.Sub(started).Milliseconds(), t.loaded.Sub(started).Milliseconds())
	}
	// Release the listener, workers, event and profile lock before main
	// displays a modal error, even when initialization fails.
	if err := <-stopped; err != nil {
		return err
	}
	if windowErr != nil {
		return fmt.Errorf("%w\n%w", errDesktopWindow, windowErr)
	}
	return nil
}
