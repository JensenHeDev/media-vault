//go:build windows && (amd64 || arm64)

package workbench

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"media-vault/catalog"
	"media-vault/dedupe"
	"media-vault/scanner"
)

func TestPreviewCacheBound(t *testing.T) {
	c := previewCache{limit: 10}
	c.put("a", make([]byte, 2, 6))
	c.put("b", make([]byte, 4))
	if c.get("a") == nil {
		t.Fatal("missing a")
	}
	c.put("c", make([]byte, 4))
	c.put("huge", make([]byte, 11))
	if c.get("a") == nil || c.get("b") != nil || c.get("c") == nil || c.used != 10 || len(c.entries) != 2 {
		t.Fatal("cache eviction or capacity accounting failed")
	}
}

func TestCachedPreviewAndReport(t *testing.T) {
	f := setup(t)
	const path = "/api/preview?path=B.png"
	var wg sync.WaitGroup
	results := make([]*httptest.ResponseRecorder, 8)
	for i := range results {
		wg.Go(func() {
			results[i] = httptest.NewRecorder()
			f.ServeHTTP(results[i], httptest.NewRequest("GET", origin+path, nil))
		})
	}
	wg.Wait()
	for _, v := range results {
		if v.Code != 200 || !bytes.Equal(v.Body.Bytes(), results[0].Body.Bytes()) || v.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("inconsistent simultaneous preview")
		}
	}
	report := func(path string) dedupe.Report {
		return decode[dedupe.Report](t, f.call(t, 200, "GET", path, ""))
	}
	const dup = "/api/duplicates"
	if len(report(dup).Exact) != 1 || len(report(dup).Exact) != 1 || report(dup+"?threshold=0").Threshold != 0 {
		t.Fatal("report cache mixed thresholds")
	}
	f.call(t, 409, "GET", path+"&sha256=stale", "")
	if err := os.Remove(filepath.Join(f.root, "B.png")); err != nil {
		t.Fatal(err)
	}
	f.call(t, 404, "GET", path, "")
	if _, err := catalog.Scan(t.Context(), f.db, f.root, scanner.Options{Ignore: []string{"other.png"}}); err != nil {
		t.Fatal(err)
	}
	if len(report(dup+"?threshold=0").Exact) != 0 {
		t.Fatal("stale duplicates after rescan")
	}
	f.call(t, 404, "GET", path, "")
}
