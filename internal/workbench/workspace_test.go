//go:build windows && (amd64 || arm64)

package workbench

import (
	"encoding/json"
	"maps"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"media-vault/catalog"
)

func TestDirectoryTreeAndFilteredPages(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	raw := mediaFolder(t, a)
	const dir = "夜景%_"
	for _, name := range []string{
		"00/find.png", dir + "/find.png", dir + "/sub/find.png", dir + "/sub/find-2.png",
		dir + "2/find.png", "夜景AB/find.png", dir + "/other.png",
	} {
		p := filepath.Join(a, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	mediaFolder(t, filepath.Join(b, dir))
	f, _ := desktopFixture(t, t.TempDir(), nil)
	f.manage(t, 200, "add", a)
	f.manage(t, 200, "add", b)
	state := f.waitFolders(t, "ready", "ready")
	roots := decode[[]treeRoot](t, f.call(t, 200, "GET", "/api/tree", ""))
	counts := map[string]int{"": 8, "nested": 1, "00": 1, dir: 4, dir + "/sub": 2, dir + "2": 1, "夜景AB": 1}
	if len(roots) != 2 || roots[0].Folder != state.Folders[0].Path || !maps.EqualFunc(roots[0].Counts, counts, func(c catalog.DirectoryCount, n int) bool {
		return c.Total == n && c.Images == n && c.Videos == 0
	}) ||
		roots[1].Folder != state.Folders[1].Path || roots[1].Counts[dir].Total != 1 {
		t.Fatal("incorrect recursive counts", roots)
	}
	type page struct {
		Items []item
		More  bool
	}
	list := func(sub, query string) page {
		return decode[page](t, f.call(t, 200, "GET", "/api/assets?folder="+url.QueryEscape(roots[0].Folder)+"&dir="+url.QueryEscape(sub)+"&kind=image&"+query, ""))
	}
	first, second := list(dir, "limit=2"), list(dir, "limit=2&offset=2")
	if !first.More || second.More || len(first.Items) != 2 || len(second.Items) != 2 {
		t.Fatal("bad pages", first, second)
	}
	var names []string
	for _, v := range append(first.Items, second.Items...) {
		names = append(names, strings.TrimPrefix(v.Path, prefix(roots[0].Folder)+dir+"/"))
	}
	if !slices.Equal(names, []string{"find.png", "other.png", "sub/find-2.png", "sub/find.png"}) {
		t.Fatal(names)
	}
	if rows := list(dir+"/sub", "q=find&limit=1&offset=1"); len(rows.Items) != 1 || rows.More || !strings.HasPrefix(rows.Items[0].Path, prefix(roots[0].Folder)+dir+"/sub/") {
		t.Fatal("ranked page", rows)
	}
	if rows := list(dir, "q=find&limit=2&offset=2"); len(rows.Items) != 1 || rows.More {
		t.Fatal("boundary before FTS pagination", rows)
	}
	for _, bad := range []string{".", "..", "abc/../d", "a/./b", "/a", "a/", "a//b", "a\\b", "C:/media", "a\x00b"} {
		f.call(t, 400, "GET", "/api/assets?folder="+url.QueryEscape(a)+"&dir="+url.QueryEscape(bad), "")
	}
	f.call(t, 400, "GET", "/api/assets?dir=nested", "")
	patch := func(digest string, code int) {
		body, _ := json.Marshal(map[string]any{"path": first.Items[0].Path, "sha256": digest, "rating": 4, "tags": []string{"sunset"}})
		f.call(t, code, "PATCH", "/api/asset", string(body))
	}
	patch(strings.Repeat("0", 64), 409)
	if f.waitFolders(t, "ready", "ready").Annotations != state.Annotations {
		t.Fatal("failed edit published")
	}
	patch(first.Items[0].Digest, 200)
	// A stale draft still has the old empty annotation.
	stale, _ := json.Marshal(map[string]any{
		"path": first.Items[0].Path, "sha256": first.Items[0].Digest, "rating": 1,
		"base": map[string]any{"tags": []string{}, "rating": 0},
	})
	f.call(t, 412, "PATCH", "/api/asset", string(stale))
	after := f.waitFolders(t, "ready", "ready")
	if after.Annotations != state.Annotations+1 || after.Version != state.Version {
		t.Fatal("edits must not invalidate the directory or duplicate caches")
	}
	if rows := list(dir, "q=find&tag=sunset&rating=4"); len(rows.Items) != 1 || rows.Items[0].Path != first.Items[0].Path {
		t.Fatal("combined filters", rows)
	}
}

func TestWindowActionsAreLocalAndFixed(t *testing.T) {
	app, err := OpenDesktop(t.TempDir(), nil, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	calls := 0
	app.SetBackground(func() error { calls++; return nil })
	f := fixture{Handler: app.Handler(host)}
	for _, action := range []string{"background", "browser", "show"} {
		for _, site := range []string{"", "null", "https://example.org", origin} {
			req := httptest.NewRequest("POST", origin+"/api/folders", strings.NewReader(`{"action":"`+action+`"}`))
			req.Header.Set("Origin", site)
			req.Header.Set("Content-Type", "application/json")
			if site == origin {
				req.Header.Set("Sec-Fetch-Site", "cross-site")
			}
			res := httptest.NewRecorder()
			f.ServeHTTP(res, req)
			if res.Code != 403 {
				t.Fatal("foreign action accepted", action, site)
			}
		}
		f.manage(t, 400, action, "untrusted")
		if action == "background" {
			f.manage(t, 200, action, "")
		} else {
			f.manage(t, 400, action, "")
		}
	}
	f.call(t, 400, "POST", "/api/folders", `{"action":"browser","url":"https://example.org"}`)
	if calls != 1 {
		t.Fatal(calls)
	}
}
