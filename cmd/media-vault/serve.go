//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"

	"media-vault/internal/workbench"
)

// No discovery file, cookie, query string or JavaScript bootstrap. Only the
// native resource callback and the HTTP boundary share this per-launch value.
type desktopSession struct {
	background    chan struct{}
	page          string
	authorization string
	wake          windows.Handle
	opened        atomic.Bool
	startup       startupTimes // only accessed by the UI thread during runWindow
}

// Milestones are measured from process creation, independent of the
// renderer's two-frame first-paint estimate. Never log URLs or paths.
type startupTimes struct {
	requested, environment, controller, navigating, loaded time.Time
}

func newDesktopSession(ln net.Listener, wake windows.Handle) *desktopSession {
	return &desktopSession{
		background:    make(chan struct{}, 1),
		page:          "http://" + ln.Addr().String() + "/",
		authorization: "Bearer " + rand.Text(),
		wake:          wake,
	}
}

func (s *desktopSession) protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values := r.Header.Values("Authorization")
		if s.authorization == "" || len(values) != 1 ||
			subtle.ConstantTimeCompare([]byte(values[0]), []byte(s.authorization)) != 1 {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		r.Header.Del("Authorization")
		if r.Method == http.MethodGet && r.URL.Path == "/" {
			s.opened.Store(true)
		}
		next.ServeHTTP(w, r)
	})
}

func (s *desktopSession) serve(ctx context.Context, ln net.Listener, app *workbench.App) error {
	host := ln.Addr().String()
	srv := &http.Server{
		DisableGeneralOptionsHandler: true,
		Handler:                      s.protect(app.Handler(host)),
		ReadHeaderTimeout:            5 * time.Second,
		ReadTimeout:                  15 * time.Second,
		IdleTimeout:                  60 * time.Second,
		MaxHeaderBytes:               64 << 10,
		BaseContext:                  func(net.Listener) context.Context { return ctx },
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		timeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(timeout); err != nil {
			return srv.Close()
		}
		return nil
	}
}
