package workbench

import (
	"net/http/httptest"
	"testing"
	"time"
)

// Run alone with -count=1 in a fresh test process to include any lazy
// Windows MIME initialization in the first document response.
func TestStartupResources(t *testing.T) {
	host := "127.0.0.1:8777"
	h := newApp().Handler(host)
	for _, tc := range []struct{ path, contentType string }{
		{"/", "text/html; charset=utf-8"},
		{"/app.css", "text/css; charset=utf-8"},
		{"/app.js", "text/javascript; charset=utf-8"},
		{"/i18n.js", "text/javascript; charset=utf-8"},
		{"/locales/en.js", "text/javascript; charset=utf-8"},
		{"/locales/zh-CN.js", "text/javascript; charset=utf-8"},
		{"/view.js", "text/javascript; charset=utf-8"},
		{"/tree.js", "text/javascript; charset=utf-8"},
		{"/folders.js", "text/javascript; charset=utf-8"},
		{"/timing.js", "text/javascript; charset=utf-8"},
		{"/review.js", "text/javascript; charset=utf-8"},
		{"/trash.js", "text/javascript; charset=utf-8"},
		{"/mark.svg", "image/svg+xml"},
		{"/notices.txt", "text/plain; charset=utf-8"},
	} {
		req := httptest.NewRequest("GET", "http://"+host+tc.path, nil)
		res := httptest.NewRecorder()
		start := time.Now()
		h.ServeHTTP(res, req)
		if tc.path == "/" {
			t.Logf("first document handler: %v", time.Since(start))
		}
		if got := res.Header().Get("Content-Type"); res.Code != 200 || got != tc.contentType {
			t.Errorf("%s: HTTP %d, type %q, want %q", tc.path, res.Code, got, tc.contentType)
		}
	}
}
