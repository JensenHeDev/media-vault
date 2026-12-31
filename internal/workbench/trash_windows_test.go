//go:build windows && (amd64 || arm64)

package workbench

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"media-vault/catalog"
)

func moveJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func (f fixture) trashItems(t *testing.T) []trashItem {
	t.Helper()
	return decode[[]trashItem](t, f.call(t, 200, "GET", "/api/trash", ""))
}

func (f fixture) galleryItems(t *testing.T, q string) []item {
	t.Helper()
	return decode[galleryPage](t, f.call(t, 200, "GET", "/api/assets?"+q, "")).Items
}

func trashSetup(t *testing.T) (fixture, string, string, deleteRequest, func()) {
	t.Helper()
	home, root := t.TempDir(), t.TempDir()
	mediaFolder(t, root)
	f, closeApp := desktopFixture(t, home, nil)
	f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{}}`)
	f.manage(t, 200, "add", root)
	state := f.waitFolders(t, "ready")
	v := f.galleryItems(t, "")[0]
	return f, home, state.Folders[0].Path, deleteRequest{v.Path, v.Digest, &v.Size, v.MTimeNS}, closeApp
}

func TestTrashRoundTrip(t *testing.T) {
	f, home, root, del, closeApp := trashSetup(t)
	source := filepath.FromSlash(del.Path)
	original, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	f.call(t, 200, "PATCH", "/api/asset", moveJSON(map[string]any{"path": del.Path, "sha256": del.Digest, "tags": []string{"保留"}, "rating": 4}))
	if len(f.trashItems(t)) != 0 {
		t.Fatal("nonempty trash")
	}
	q := "?path=" + url.QueryEscape(del.Path)
	f.call(t, 200, "GET", "/api/preview"+q, "")
	f.call(t, 200, "GET", "/api/tree", "")
	before := f.waitFolders(t, "ready")
	row := decode[trashItem](t, f.call(t, 200, "POST", "/api/trash", moveJSON(del)))
	if row.Folder != root || row.Path != del.Path || !validTrashID(row.ID) || row.Size != *del.Size {
		t.Fatal("wrong trash result")
	}
	if _, err := os.Stat(source); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("source still present")
	}
	stored := filepath.Join(root, trashDir, row.ID+".mvtrash")
	if data, err := os.ReadFile(stored); err != nil || !bytes.Equal(data, original) {
		t.Fatal("lost original")
	}
	f.call(t, 404, "POST", "/api/trash", moveJSON(del))
	for _, route := range []string{"asset", "preview", "media", "workflow"} {
		f.call(t, 404, "GET", "/api/"+route+q, "")
	}
	if len(f.galleryItems(t, "")) != 0 || len(f.galleryItems(t, "q="+url.QueryEscape("保留"))) != 0 {
		t.Fatal("search retained deleted row")
	}
	state := f.waitFolders(t, "ready")
	if *state.Folders[0].Timing != *before.Folders[0].Timing {
		t.Fatal("move rewrote completed scan metrics")
	}
	if state.Version != before.Version+1 || state.TreeVersion != before.TreeVersion+1 || state.Folders[0].Count != 0 {
		t.Fatal("stale version/count")
	}
	tree := decode[[]treeRoot](t, f.call(t, 200, "GET", "/api/tree", ""))
	facets := decode[catalog.Facets](t, f.call(t, 200, "GET", "/api/library", ""))
	if len(tree[0].Counts) != 1 || tree[0].Counts[""].Total != 0 || facets.Images != 0 || len(facets.Tags) != 0 {
		t.Fatal("stale tree/facets")
	}
	f.manage(t, 200, "scan", root)
	if f.waitFolders(t, "ready").Folders[0].Count != 0 {
		t.Fatal("trash leaked into scan")
	}
	closeApp()
	f, _ = desktopFixture(t, home, nil)
	if list := f.trashItems(t); len(list) != 1 || list[0] != row {
		t.Fatal("missing trash after restart")
	}
	restore := moveJSON(restoreRequest{root, row.ID})
	if err := os.WriteFile(source, []byte("conflict"), 0600); err != nil {
		t.Fatal(err)
	}
	f.call(t, 409, "POST", "/api/restore", restore)
	if data, _ := os.ReadFile(source); string(data) != "conflict" || len(f.trashItems(t)) != 1 {
		t.Fatal("overwrote conflict")
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	f.call(t, 200, "POST", "/api/restore", restore)
	f.call(t, 404, "POST", "/api/restore", restore)
	if len(f.trashItems(t)) != 0 || f.waitFolders(t, "ready").Folders[0].Count != 1 {
		t.Fatal("stale restore")
	}
	if data := f.call(t, 200, "GET", "/api/media"+q, "").Body.Bytes(); !bytes.Equal(data, original) {
		t.Fatal("wrong bytes")
	}
	if len(f.galleryItems(t, "q="+url.QueryEscape("保留")+"&rating=4")) != 1 {
		t.Fatal("missing tags/rating/FTS")
	}
}

func TestTrashRequestBoundaries(t *testing.T) {
	f, _, _, del, _ := trashSetup(t)
	for _, originHeader := range []string{"", "http://foreign.invalid"} {
		req := httptest.NewRequest("POST", origin+"/api/trash", strings.NewReader(moveJSON(del)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", originHeader)
		w := httptest.NewRecorder()
		f.ServeHTTP(w, req)
		if w.Code != 403 {
			t.Fatal("accepted foreign write")
		}
	}
	for _, bad := range []string{"{}", moveJSON(del) + "{}", strings.Replace(moveJSON(del), "{", `{"force":true,`, 1)} {
		f.call(t, 400, "POST", "/api/trash", bad)
	}
	for _, format := range []string{"camera.CR3", "capture.tiff", "movies/show.mts", "movie.mxf"} {
		if !validTrashPath(format) {
			t.Fatalf("indexed format rejected: %s", format)
		}
	}
	for _, bad := range []string{"../other.png", "/abs.jpg", "a\\..\\file.jpg", "file.jpg:stream.png", "CON.png", "a./b.png", ".MEDIA-VAULT-TRASH/test.png", "plain.exe"} {
		if validTrashPath(bad) {
			t.Fatalf("unsafe path %q", bad)
		}
	}
	stale := del
	stale.Digest = strings.Repeat("0", 64)
	f.call(t, 409, "POST", "/api/trash", moveJSON(stale))
	source := filepath.FromSlash(del.Path)
	info, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, bytes.Repeat([]byte("x"), int(info.Size())), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(source, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	f.call(t, 409, "POST", "/api/trash", moveJSON(del))
	if _, err := os.Stat(source); err != nil || len(f.trashItems(t)) != 0 {
		t.Fatal("moved stale file")
	}
	legacy := setup(t)
	legacy.call(t, 404, "POST", "/api/trash", moveJSON(del))
}
