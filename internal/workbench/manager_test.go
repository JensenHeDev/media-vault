//go:build windows && (amd64 || arm64)

package workbench

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func desktopFixture(t *testing.T, home string, pick func() ([]string, error)) (fixture, func()) {
	t.Helper()
	app, err := OpenDesktop(home, pick, func() {})
	if err != nil {
		t.Fatal(err)
	}
	var closed bool
	closeApp := func() {
		if !closed {
			closed = true
			if err := app.Close(); err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(closeApp)
	return fixture{Handler: app.Handler(host)}, closeApp
}

func (f fixture) manage(t *testing.T, status int, action string, path string) {
	t.Helper()
	body, _ := json.Marshal(folderAction{Action: action, Path: path})
	f.call(t, status, "POST", "/api/folders", string(body))
}

func (f fixture) waitFolders(t *testing.T, states ...string) folderList {
	t.Helper()
	var last folderList
	end := time.Now().Add(12 * time.Second)
	for time.Now().Before(end) {
		last = decode[folderList](t, f.call(t, 200, "GET", "/api/folders", ""))
		ok := len(last.Folders) == len(states)
		for i, folder := range last.Folders {
			ok = ok && folder.State == states[i]
		}
		if ok {
			return last
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("unexpected folder state: %+v", last)
	return last
}

func mediaFolder(t *testing.T, root string) []byte {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewRGBA(image.Rect(0, 0, 64, 48))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "nested", name), out.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestLegacyProfileDropsBrowserPreferenceOnSave(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	mediaFolder(t, root)
	file := filepath.Join(home, "folders.json")
	data, _ := json.Marshal(map[string]any{
		"browser": true, "startup": false, "watch": false, "folders": []string{root},
	})
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	f, _ := desktopFixture(t, home, nil)
	state := f.waitFolders(t, "ready")
	if state.Preferences.Language != "zh-CN" || state.Preferences.Startup || state.Preferences.Watch || !slices.Equal(state.Preferences.Ignore, defaultIgnore()) || state.Folders[0].Count != 1 {
		t.Fatal("legacy settings or media lost")
	}
	if got, err := os.ReadFile(file); err != nil || !bytes.Equal(data, got) {
		t.Fatal("startup rewrote legacy profile")
	}
	body := f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{"startup":true,"watch":false}}`).Body
	saved, err := os.ReadFile(file)
	if err != nil || strings.Contains(body.String(), "browser") || bytes.Contains(saved, []byte(`"browser"`)) {
		t.Fatal("retired setting survived save")
	}
}

func TestLanguagePreference(t *testing.T) {
	home := t.TempDir()
	f, closeApp := desktopFixture(t, home, nil)
	first := f.waitFolders(t)
	if first.Preferences.Language != "system" {
		t.Fatal("new profile should follow system")
	}
	for _, lang := range []string{"zh-CN", "system", "en"} {
		pref := decode[folderList](t, f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{"language":"`+lang+`","watch":true,"startup":true}}`))
		if pref.Preferences.Language != lang || pref.Version != first.Version || !slices.Equal(pref.Preferences.Ignore, first.Preferences.Ignore) {
			t.Fatal("language changed library or rules")
		}
	}
	f.call(t, 400, "POST", "/api/folders", `{"action":"preferences","preferences":{"language":"fr"}}`)
	f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{"watch":true}}`)
	closeApp()
	reopened, _ := desktopFixture(t, home, nil)
	if p := reopened.waitFolders(t).Preferences; p.Language != "en" || !p.Watch || p.Startup {
		t.Fatal("language lost after update or restart")
	}
}

func TestFirstPageOnlyOnInitialDesktopRequest(t *testing.T) {
	f, _ := desktopFixture(t, t.TempDir(), nil)
	get := func(suffix string) folderList {
		return decode[folderList](t, f.call(t, 200, "GET", "/api/folders"+suffix, ""))
	}
	if get("?initial=1").FirstPage != nil {
		t.Fatal("empty welcome has a gallery")
	}
	f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{}}`)
	root := t.TempDir()
	raw := mediaFolder(t, root)
	for i := range galleryPageSize {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("item-%02d.png", i)), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	f.manage(t, 200, "add", root)
	f.waitFolders(t, "ready")
	got := get("?initial=1")
	want := decode[galleryPage](t, f.call(t, 200, "GET", "/api/assets", ""))
	if !want.More || len(want.Items) != galleryPageSize || !reflect.DeepEqual(got.FirstPage, &want) {
		t.Fatal("startup must match the standard first gallery page")
	}
	for _, suffix := range []string{"", "?since=0", "?since=0&initial=1", "?initial=0"} {
		if get(suffix).FirstPage != nil {
			t.Fatal("repeated gallery payload", suffix)
		}
	}
}

func TestDesktopLibrary(t *testing.T) {
	home, rootA, rootB := t.TempDir(), t.TempDir(), t.TempDir()
	raw := mediaFolder(t, rootA)
	mediaFolder(t, rootB)
	f, closeApp := desktopFixture(t, home, func() ([]string, error) { return []string{rootA, rootB}, nil })
	if d := f.waitFolders(t); !d.Preferences.Startup || !d.Preferences.Watch {
		t.Fatal("wrong defaults")
	}
	picked := decode[struct{ Paths []string }](t, f.call(t, 200, "POST", "/api/folders", `{"action":"pick"}`))
	if len(picked.Paths) != 2 {
		t.Fatal("multi-picker")
	}
	for _, dir := range picked.Paths {
		f.manage(t, 200, "add", dir)
	}
	state := f.waitFolders(t, "ready", "ready")
	for _, dir := range []string{rootA, strings.ToUpper(rootB), filepath.Join(rootA, "nested"), filepath.Dir(rootB), home, "relative", filepath.Join(rootB, "missing")} {
		f.manage(t, 400, "add", dir)
	}
	if state.Folders[0].Count != 1 || state.Folders[1].Count != 1 {
		t.Fatal(state)
	}
	pathA := prefix(state.Folders[0].Path) + "nested/" + name
	pathB := prefix(state.Folders[1].Path) + "nested/" + name
	type page struct {
		Items []item
		More  bool
	}
	get := func(query string) page {
		return decode[page](t, f.call(t, 200, "GET", "/api/assets?"+query, ""))
	}
	initial := decode[folderList](t, f.call(t, 200, "GET", "/api/folders?initial=1", "")).FirstPage
	if initial == nil || initial.More || len(initial.Items) != 2 || initial.Items[0].Path != pathA || initial.Items[1].Path != pathB {
		t.Fatal("startup lost multi-root order or path qualification")
	}
	first, second := get("limit=1"), get("limit=1&offset=1")
	if !first.More || len(first.Items) != 1 || first.Items[0].Path != pathA || second.More || len(second.Items) != 1 || second.Items[0].Path != pathB {
		t.Fatal("bad pagination", first, second)
	}
	if p := get("q=nested&limit=1&offset=1"); len(p.Items) != 1 || p.Items[0].Path != pathB {
		t.Fatal("search across boundary", p)
	}
	if p := get("folder=" + url.QueryEscape(state.Folders[1].Path)); len(p.Items) != 1 || p.Items[0].Path != pathB {
		t.Fatal("folder filter", p)
	}
	if p := get("offset=999&kind=image"); len(p.Items) != 0 {
		t.Fatal("end of library")
	}
	for _, path := range []string{pathA, pathB} {
		q := "?path=" + url.QueryEscape(path)
		if got := f.call(t, 200, "GET", "/api/media"+q, "").Body.Bytes(); !bytes.Equal(got, raw) {
			t.Fatal("wrong original")
		}
		f.call(t, 200, "GET", "/api/preview"+q, "")
		v := decode[detail](t, f.call(t, 200, "GET", "/api/asset"+q, ""))
		if v.Path != path || filepath.ToSlash(v.FullPath) != path {
			t.Fatal("wrong path", v.Path)
		}
	}
	f.call(t, 404, "GET", "/api/media?path="+url.QueryEscape(prefix(rootB)+"../nested/"+name), "")
	f.call(t, 404, "GET", "/api/media?path="+url.QueryEscape("nested/"+name), "")
	update, _ := json.Marshal(map[string]any{"path": pathB, "sha256": first.Items[0].Digest, "tags": []string{"跨目录"}, "rating": 4})
	f.call(t, 200, "PATCH", "/api/asset", string(update))
	if p := get("q=" + url.QueryEscape("跨目录") + "&rating=4"); len(p.Items) != 1 || p.Items[0].Path != pathB {
		t.Fatal("annotation scoped to wrong folder", p)
	}
	type report struct{ Exact []struct{ Paths []string } }
	duplicates := func() report {
		return decode[report](t, f.call(t, 200, "GET", "/api/duplicates", ""))
	}
	if result := duplicates(); len(result.Exact) != 1 || len(result.Exact[0].Paths) != 2 {
		t.Fatal(result)
	}
	f.manage(t, 200, "remove", state.Folders[1].Path)
	f.waitFolders(t, "ready")
	if len(duplicates().Exact) != 0 {
		t.Fatal("stale duplicate report")
	}
	f.call(t, 404, "GET", "/api/asset?path="+url.QueryEscape(pathB), "")
	if data, err := os.ReadFile(filepath.FromSlash(pathB)); err != nil || !bytes.Equal(data, raw) {
		t.Fatal("source changed")
	}
	f.manage(t, 200, "add", rootB)
	f.waitFolders(t, "ready", "ready")
	if p := get("rating=4"); len(p.Items) != 1 || p.Items[0].Path != pathB {
		t.Fatal("lost rating")
	}
	f.call(t, 400, "POST", "/api/folders", `{"action":"preferences","preferences":{"browser":true}}`)
	f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{"startup":false,"watch":false}}`)
	closeApp()
	if err := os.Rename(rootA, rootA+"-offline"); err != nil {
		t.Fatal(err)
	}
	defer os.Rename(rootA+"-offline", rootA)
	f, _ = desktopFixture(t, home, nil)
	reopened := f.waitFolders(t, "offline", "ready")
	if reopened.Preferences.Startup || reopened.Preferences.Watch || !slices.Equal(reopened.Preferences.Ignore, defaultIgnore()) || reopened.Folders[0].Count != 1 || len(get("").Items) != 2 {
		t.Fatal("lost settings or offline index", reopened)
	}
	f.call(t, 404, "GET", "/api/media?path="+url.QueryEscape(pathA), "")
	f.manage(t, 200, "scanAll", "")
	f.waitFolders(t, "offline", "ready")
	if len(get("rating=4").Items) != 1 {
		t.Fatal("reopen lost rating")
	}
}

func TestDesktopWatchAndReconnect(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "online")
	raw := mediaFolder(t, dir)
	f, _ := desktopFixture(t, t.TempDir(), nil)
	f.manage(t, 200, "add", dir)
	f.waitFolders(t, "ready")
	extra := filepath.Join(dir, "nested", "another.png")
	waitCount := func(n int) {
		t.Helper()
		until := time.Now().Add(14 * time.Second)
		for time.Now().Before(until) {
			state := decode[folderList](t, f.call(t, 200, "GET", "/api/folders", ""))
			if state.Folders[0].Count == n && state.Folders[0].State == "ready" {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("watcher missed change", n)
	}
	if err := os.WriteFile(extra, raw, 0600); err != nil {
		t.Fatal(err)
	}
	waitCount(2)
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	waitCount(1)
	if err := os.Rename(dir, dir+"-away"); err != nil {
		t.Fatal(err)
	}
	if state := f.waitFolders(t, "offline"); state.Folders[0].Count != 1 {
		t.Fatal("offline index discarded")
	}
	if err := os.Rename(dir+"-away", dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(extra, raw, 0600); err != nil {
		t.Fatal(err)
	}
	waitCount(2)
}

func TestFolderOriginAndInput(t *testing.T) {
	f, _ := desktopFixture(t, t.TempDir(), nil)
	for _, site := range []string{"", "http://example.org"} {
		r := httptest.NewRequest("POST", origin+"/api/folders", strings.NewReader(`{"action":"quit"}`))
		r.Header.Set("Origin", site)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		f.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatal("unsafe origin accepted")
		}
	}
	for _, body := range []string{`{"action":"delete"}`, `{"action":"remove"}`, `{"action":"scan","unknown":0}`, `{}{}`} {
		f.call(t, 400, "POST", "/api/folders", body)
	}
}
