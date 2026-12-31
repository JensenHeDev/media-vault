//go:build windows && (amd64 || arm64)

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestLaunchLanguage(t *testing.T) {
	home := t.TempDir()
	for _, lang := range []string{"", "zh-CN", "en"} {
		if err := os.WriteFile(filepath.Join(home, "folders.json"), []byte(`{"language":"`+lang+`"}`), 0600); err != nil {
			t.Fatal(err)
		}
		got := launchLanguage(home)
		failure := &launchFailure{errDesktopWindow, got}
		if !errors.Is(failure, errDesktopWindow) || strings.Contains(failure.Error(), "修复") != (lang != "en") {
			t.Fatal("incorrect localized launch error")
		}
	}
}

func TestFitBounds(t *testing.T) {
	area := windowRect{-1200, 30, 0, 930}
	for _, tc := range []struct{ saved, want windowRect }{
		{windowRect{}, windowRect{-1140, 75, -60, 885}},
		{windowRect{-1130, 50, -100, 900}, windowRect{-1130, 50, -100, 900}},
		{windowRect{2300, -600, 3200, 100}, windowRect{-900, 30, 0, 730}},
		{windowRect{-2400, -600, 900, 800}, area},
		{windowRect{-900, 700, -200, 1200}, windowRect{-900, 430, -200, 930}},
	} {
		if got := fitBounds(tc.saved, area); got != tc.want {
			t.Errorf("fitBounds(%v) = %v, want %v", tc.saved, got, tc.want)
		}
	}
}

func TestWindowStartupFailure(t *testing.T) {
	home := t.TempDir()
	// Fail before the system runtime is even loaded. No interactive UI is needed.
	if err := os.WriteFile(filepath.Join(home, "WebView2"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		err := runWindow(t.Context(), home, &desktopSession{})
		var pathErr *os.PathError
		if !errors.As(err, &pathErr) || filepath.Base(pathErr.Path) != "WebView2" {
			t.Fatalf("expected a profile error, got %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "window.json")); !os.IsNotExist(err) {
		t.Fatal("failed startup saved invalid geometry")
	}
}

// Simulate even a same-origin client that knows the address, metadata and
// a valid file path. No route, including a range or a write, is public.
func checkPrivate(t *testing.T, ctx context.Context, base, path string) {
	t.Helper()
	client := &http.Client{Transport: &http.Transport{}, Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	for _, route := range []string{"", "?desktop=1", "app.js", "app.css", "api/folders", "api/assets", "api/tree", "api/library",
		"api/duplicates", "api/preview", "api/media", "api/asset", "api/workflow", "POST", "PATCH"} {
		method, target := "GET", route
		if route == "POST" {
			method, target = route, "api/folders"
		} else if route == "PATCH" {
			method, target = route, "api/asset"
		} else if strings.HasPrefix(route, "api/") {
			target += "?path=" + url.QueryEscape(path)
		}
		req, err := http.NewRequestWithContext(ctx, method, base+target, strings.NewReader(`{"action":"quit"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", strings.TrimSuffix(base, "/"))
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Content-Type", "application/json")
		if route == "api/media" {
			req.Header.Set("Range", "bytes=1-11")
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != http.StatusForbidden || string(body) != "Forbidden\n" || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("unexpected public response", route, res.Status)
		}
	}
}

func TestDesktopLaunch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	home := t.TempDir()
	args := []string{"-data", home}
	ready := make(chan *desktopSession, 1)
	done := make(chan error, 1)
	go func() {
		done <- launch(ctx, args, io.Discard, func(ctx context.Context, _ string, session *desktopSession) error {
			ready <- session
			<-ctx.Done()
			return nil
		})
	}()
	var session *desktopSession
	select {
	case session = <-ready:
	case err := <-done:
		t.Fatal("no window", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkPrivate(t, ctx, session.page, "empty.png")
	if session.opened.Load() {
		t.Fatal("external client identified as the window")
	}
	client := &http.Client{Transport: &http.Transport{}, Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	post := func(action string, code int, auth ...string) {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, "POST", session.page+"api/folders", strings.NewReader(`{"action":"`+action+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Origin", strings.TrimSuffix(session.page, "/"))
		r.Header.Set("Content-Type", "application/json")
		for _, value := range auth {
			r.Header.Add("Authorization", value)
		}
		res, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != code || bytes.Contains(data, []byte(session.authorization)) {
			t.Fatal("unexpected action response", action, res.Status)
		}
	}
	post("quit", 403, "invalid")
	post("quit", 403, session.authorization, session.authorization)
	post("browser", 400, session.authorization)
	post("background", 200, session.authorization)
	select {
	case <-session.background:
	case <-ctx.Done():
		t.Fatal("missing background action")
	}
	if err := desktop(ctx, args, io.Discard); err != nil {
		t.Fatal(err)
	}
	if rc, err := windows.WaitForSingleObject(session.wake, 1000); err != nil || rc != windows.WAIT_OBJECT_0 {
		t.Fatal("second launch did not signal original window")
	}
	post("quit", 200, session.authorization)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("quit did not stop listener")
	}
	if _, err := os.Stat(filepath.Join(home, "desktop.port")); !os.IsNotExist(err) {
		t.Fatal("published port")
	}
}

func TestLaunchFailureReleasesProfile(t *testing.T) {
	home := t.TempDir()
	var previous string
	for _, old := range []bool{true, false} {
		writeFixture(t, filepath.Join(home, "folders.json"), fmt.Appendf(nil, `{"browser":%t,"folders":[]}`, old))
		var addr string
		err := launch(t.Context(), []string{"-data", home}, io.Discard,
			func(_ context.Context, _ string, session *desktopSession) error {
				if session.authorization == "" || previous == session.authorization {
					t.Fatal("session reused")
				}
				previous, addr = session.authorization, session.page
				return errors.New("no runtime")
			})
		if !errors.Is(err, errDesktopWindow) || !strings.Contains(err.Error(), "修复") || strings.Contains(err.Error(), "http://") {
			t.Fatal("missing actionable window error")
		}
		if res, err := http.Get(addr); err == nil {
			res.Body.Close()
			t.Fatal("listener survived failed window")
		}
	}
}

func TestStartupTimingOptIn(t *testing.T) {
	home := t.TempDir()
	for _, enabled := range []bool{false, true} {
		value := ""
		if enabled {
			value = "1"
		}
		t.Setenv("MEDIA_VAULT_STARTUP_TIMING", value)
		var output bytes.Buffer
		err := launch(t.Context(), []string{"-data", home}, &output,
			func(_ context.Context, _ string, session *desktopSession) error {
				now := time.Now()
				session.startup = startupTimes{now, now, now, now, now}
				return nil
			})
		if err != nil {
			t.Fatal(err)
		}
		if !enabled && output.Len() != 0 {
			t.Fatal("startup diagnostics enabled by default")
		}
		if enabled && !webviewTimingLine.MatchString(strings.TrimSpace(output.String())) {
			t.Fatal("expected only numeric startup milestones")
		}
	}
}

func TestFailedIndexStartupCancelsWindow(t *testing.T) {
	home := t.TempDir()
	writeFixture(t, filepath.Join(home, "folders.json"), []byte("{"))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := launch(ctx, []string{"-data", home}, io.Discard, func(windowCtx context.Context, _ string, _ *desktopSession) error {
		<-windowCtx.Done()
		return errors.New("window stopped")
	})
	if err == nil || !strings.Contains(err.Error(), "目录配置损坏") || ctx.Err() != nil {
		t.Fatal("lost startup error or window not canceled", err)
	}
	lock, err := lockProfile(home)
	if err != nil {
		t.Fatal("profile still in use")
	}
	lock.Close()
}

func TestIncompatibleInstance(t *testing.T) {
	home := t.TempDir()
	var requests atomic.Int32
	legacy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		io.WriteString(w, `{"desktop":true}`)
	}))
	defer legacy.Close()
	lock, err := lockProfile(home)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	_, port, _ := strings.Cut(legacy.Listener.Addr().String(), ":")
	file := filepath.Join(home, "desktop.port")
	writeFixture(t, file, []byte(port))
	err = desktop(t.Context(), []string{"-data", home}, io.Discard)
	if !errors.Is(err, errProfileBusy) || (!strings.Contains(err.Error(), "旧版") && !strings.Contains(err.Error(), "older Media Vault")) || requests.Load() != 0 {
		t.Fatal("expected conflict without contacting the legacy service")
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != port {
		t.Fatal("modified legacy profile")
	}
}
