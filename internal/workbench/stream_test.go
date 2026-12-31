//go:build windows && (amd64 || arm64)

package workbench

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBrowseWithBlockedWorkers(t *testing.T) {
	app, err := OpenDesktop(t.TempDir(), nil, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	// Deliberately hold every heavy-work slot. Discovery and HTTP reads must
	// still complete independently, even for a second root.
	slots := app.manager.slots
	for range cap(slots) {
		slots <- struct{}{}
	}
	f := fixture{Handler: app.Handler(host)}
	f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{}}`)
	a, b := t.TempDir(), t.TempDir()
	raw := mediaFolder(t, a)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 18, 36))); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(b, "first.png")
	if err := os.WriteFile(file, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Date(2024, 3, 4, 14, 0, 0, 0, time.Local)
	if err := os.Chtimes(file, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	f.manage(t, 200, "add", a)
	f.waitFolders(t, "enriching")
	f.manage(t, 200, "add", b)
	state := f.waitFolders(t, "enriching", "enriching")
	for _, row := range state.Folders {
		if row.Discovered != 1 || row.Total != 1 || row.Count != 1 || row.Completed != 0 {
			t.Fatal("wrong progress")
		}
	}
	get := func(query string) []item {
		return decode[struct{ Items []item }](t, f.call(t, 200, "GET", "/api/assets?"+query, "")).Items
	}
	rows := get("sort=mtime")
	if len(rows) != 2 || rows[0].Digest != "" || rows[1].Digest != "" || rows[0].MTimeNS == "" || rows[0].Size == 0 || !strings.HasSuffix(rows[1].Path, "first.png") {
		t.Fatal("missing pending version or incorrect date order")
	}
	if hits := get("sort=name&limit=1"); len(hits) != 1 || hits[0].Path != rows[1].Path {
		t.Fatal("global basename order")
	}
	if hits := get("sort=size"); len(hits) != 2 || hits[0].Size < hits[1].Size {
		t.Fatal("global size order")
	}
	if hits := get("q=" + url.QueryEscape("first date:2024-03-04 size:>1B size:<=10KB")); len(hits) != 1 || hits[0].Path != rows[1].Path {
		t.Fatal("combined file search")
	}
	for _, q := range []string{"sort=invalid", "q=size:invalid", "q=date:2024-02-30"} {
		f.call(t, 400, "GET", "/api/assets?"+q, "")
	}
	tree := decode[[]treeRoot](t, f.call(t, 200, "GET", "/api/tree", ""))
	if len(tree) != 2 || tree[0].Counts["nested"].Total != 1 || tree[1].Counts[""].Images != 1 {
		t.Fatal("missing tree before hashes")
	}
	var previews [][]byte
	for i, row := range rows {
		path := "?path=" + url.QueryEscape(row.Path)
		q := path + "&mtime=" + row.MTimeNS + "&size=" + strconv.FormatInt(row.Size, 10)
		want := [][]byte{raw, buf.Bytes()}[i]
		if media := f.call(t, 200, "GET", "/api/media"+q, "").Body.Bytes(); !bytes.Equal(media, want) {
			t.Fatal("wrong original")
		}
		previews = append(previews, f.call(t, 200, "GET", "/api/preview"+q, "").Body.Bytes())
		f.call(t, 409, "GET", "/api/media"+path+"&mtime=0", "")
		d := decode[detail](t, f.call(t, 200, "GET", "/api/asset"+q, ""))
		if d.Digest != "" || d.Size != row.Size {
			t.Fatal("invalid pending detail")
		}
	}
	if bytes.Equal(previews[0], previews[1]) || len(app.previews.entries) > 0 {
		t.Fatal("pending thumbnails shared a cache key")
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 16 {
				if rows, err := app.facets(t.Context()); err != nil || rows.Images != 2 {
					t.Error("inconsistent concurrent read", err)
					return
				}
			}
		})
	}
	for range cap(slots) {
		<-slots
	}
	wg.Wait()
	f.waitFolders(t, "ready", "ready")
	next := decode[folderList](t, f.call(t, 200, "GET", fmt.Sprintf("/api/folders?since=%d", state.Version), ""))
	if next.TreeVersion != state.TreeVersion || len(next.Updates) != 2 || !slices.Contains(next.Updates, rows[1].Path) {
		t.Fatal("expected only enriched tile deltas")
	}
	for _, v := range get("") {
		if len(v.Digest) != 64 || v.Width == 0 {
			t.Fatal("asset was never enriched")
		}
	}
}

func TestDesktopIgnoreAndResume(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	mediaFolder(t, root)
	for _, dir := range []string{"Apps", ".git", "node_modules", "__pycache__", "Cache", "VoiceStudio"} {
		mediaFolder(t, filepath.Join(root, "test", dir))
	}
	f, closeApp := desktopFixture(t, home, nil)
	f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{}}`)
	f.manage(t, 200, "add", root)
	if state := f.waitFolders(t, "ready"); state.Folders[0].Count != 1 || !slices.Equal(state.Preferences.Ignore, defaultIgnore()) {
		t.Fatal("desktop defaults missing")
	}
	set := func(code int, rules []string) {
		body, _ := json.Marshal(folderAction{Action: "preferences", Preferences: &Preferences{Ignore: rules}})
		f.call(t, code, "POST", "/api/folders", string(body))
	}
	set(400, []string{"["})
	set(400, []string{"../bad"})
	set(200, []string{"**/Apps/", "**/Cache/"})
	if state := f.waitFolders(t, "ready"); state.Folders[0].Count != 5 {
		t.Fatal("rules not applied on save")
	}
	set(200, []string{})
	if state := f.waitFolders(t, "ready"); state.Folders[0].Count != 7 {
		t.Fatal("could not clear defaults")
	}
	closeApp()
	f, _ = desktopFixture(t, home, nil)
	if state := f.waitFolders(t, "ready"); len(state.Preferences.Ignore) != 0 || state.Folders[0].Count != 7 {
		t.Fatal("empty rules not persisted")
	}
	set(200, defaultIgnore())
	if state := f.waitFolders(t, "ready"); state.Folders[0].Count != 1 {
		t.Fatal("ignored rows survived rescan")
	}
}

func TestRuleChangeCancelsInFlightScan(t *testing.T) {
	app, err := OpenDesktop(t.TempDir(), nil, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	f := fixture{Handler: app.Handler(host)}
	for range cap(app.manager.slots) {
		app.manager.slots <- struct{}{}
	}
	root := t.TempDir()
	mediaFolder(t, root)
	f.manage(t, 200, "add", root)
	f.waitFolders(t, "enriching")
	f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{"ignore":["nested/"],"watch":false}}`)
	if state := f.waitFolders(t, "ready"); state.Folders[0].Count != 0 {
		t.Fatal("cancelled scan republished an ignored item")
	}
}

func TestDesktopCloseResumesUnfinishedIndex(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	mediaFolder(t, root)
	app, err := OpenDesktop(home, nil, func() {})
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{Handler: app.Handler(host)}
	for range cap(app.manager.slots) {
		app.manager.slots <- struct{}{}
	}
	f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{"startup":false,"watch":false}}`)
	f.manage(t, 200, "add", root)
	f.waitFolders(t, "enriching")
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	f, _ = desktopFixture(t, home, nil)
	state := f.waitFolders(t, "ready")
	if state.Folders[0].Completed != 1 || state.Preferences.Startup {
		t.Fatal("interrupted queue not resumed")
	}
}
