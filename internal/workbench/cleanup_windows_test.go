//go:build windows && (amd64 || arm64)

package workbench

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func batchCall(t *testing.T, f fixture, q cleanupRequest) []cleanupResult {
	t.Helper()
	w := f.call(t, 200, "POST", "/api/cleanup", moveJSON(q))
	dec := json.NewDecoder(w.Body)
	results := make([]cleanupResult, len(q.Items))
	for i := range results {
		if err := dec.Decode(&results[i]); err != nil || results[i].Index != i {
			t.Fatalf("result %d: %v", i, err)
		}
	}
	return results
}

func TestCleanupCrossRootBatch(t *testing.T) {
	f, _, root, _, _ := trashSetup(t)
	other := t.TempDir()
	data := mediaFolder(t, other)
	for _, n := range []string{"other.png", "extra.png"} {
		if err := os.WriteFile(filepath.Join(root, n), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	f.manage(t, 200, "scan", root)
	f.waitFolders(t, "ready")
	f.manage(t, 200, "add", other)
	f.waitFolders(t, "ready", "ready")
	q := cleanupRequest{Action: "trash", Mode: "exact"}
	var keeper *deleteRequest
	for _, v := range f.galleryItems(t, "") {
		d := &deleteRequest{v.Path, v.Digest, &v.Size, v.MTimeNS}
		if strings.HasPrefix(v.Path, prefix(other)) {
			keeper = d
		} else {
			q.Items = append(q.Items, cleanupTarget{File: d})
		}
	}
	if keeper == nil || len(q.Items) != 3 {
		t.Fatal("missing fixture")
	}
	for i := range q.Items {
		q.Items[i].Keep = keeper
	}
	restore := cleanupRequest{Action: "restore"}
	for _, res := range batchCall(t, f, q) {
		if res.Row == nil {
			t.Fatal(res.Error)
		}
		restore.Items = append(restore.Items, cleanupTarget{Stored: &restoreRequest{res.Row.Folder, res.Row.ID}})
	}
	if len(f.galleryItems(t, "")) != 1 || len(f.trashItems(t)) != 3 {
		t.Fatal("wrong retained set")
	}
	for _, res := range batchCall(t, f, restore) {
		if res.Row == nil {
			t.Fatal(res.Error)
		}
	}
	if len(f.galleryItems(t, "")) != 4 || len(f.trashItems(t)) != 0 {
		t.Fatal("restore incomplete")
	}
	q.Action = "erase"
	for _, res := range batchCall(t, f, q) {
		if res.Row == nil {
			t.Fatal(res.Error)
		}
	}
	if got, err := os.ReadFile(filepath.FromSlash(keeper.Path)); err != nil || !bytes.Equal(got, data) || len(f.galleryItems(t, "")) != 1 {
		t.Fatal("keeper missing")
	}
}

func TestCleanupDirect(t *testing.T) {
	f, home, root, d, closeApp := trashSetup(t)
	q := cleanupRequest{Action: "erase", Items: []cleanupTarget{{File: &d}}}
	f.call(t, 200, "PATCH", "/api/asset", moveJSON(map[string]any{"path": d.Path, "sha256": d.Digest, "tags": []string{"清理标注"}, "rating": 5}))
	for _, invalid := range []string{`{}`, `{"action":"erase","items":[{}]}`, moveJSON(q) + "{}", strings.Replace(moveJSON(q), "erase", "purge", 1)} {
		f.call(t, 400, "POST", "/api/cleanup", invalid)
	}
	if res := batchCall(t, f, q)[0]; res.Row == nil {
		t.Fatal(res.Error)
	}
	if _, err := os.Stat(filepath.FromSlash(d.Path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("payload remains")
	}
	if _, err := os.Stat(filepath.Join(root, trashDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected trash folder")
	}
	if len(f.trashItems(t)) != 0 || len(f.galleryItems(t, "")) != 0 || len(f.galleryItems(t, "q="+url.QueryEscape("清理标注"))) != 0 {
		t.Fatal("stale inventory")
	}
	f.call(t, 404, "GET", "/api/media?path="+url.QueryEscape(d.Path), "")
	if batchCall(t, f, q)[0].Row != nil {
		t.Fatal("repeat accepted")
	}
	closeApp()
	f, _ = desktopFixture(t, home, nil)
	if len(f.galleryItems(t, "")) != 0 || len(f.trashItems(t)) != 0 {
		t.Fatal("reappeared")
	}
}

func TestCleanupLegacyTrash(t *testing.T) {
	f, home, root, d, closeApp := trashSetup(t)
	row := decode[trashItem](t, f.call(t, 200, "POST", "/api/trash", moveJSON(d)))
	closeApp()
	f, _ = desktopFixture(t, home, nil)
	rec := &restoreRequest{root, row.ID}
	q := cleanupRequest{Action: "purge", Items: []cleanupTarget{{Stored: rec}}}
	other := filepath.Join(root, trashDir, "unregistered.mvtrash")
	newFile := filepath.FromSlash(d.Path)
	for _, name := range []string{other, newFile} {
		if err := os.WriteFile(name, []byte("unrelated"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	payload := filepath.Join(root, trashDir, row.ID+".mvtrash")
	file, err := os.Open(payload)
	if err != nil {
		t.Fatal(err)
	}
	res := batchCall(t, f, q)[0]
	file.Close()
	if res.Row != nil || len(f.trashItems(t)) != 1 {
		t.Fatal("locked file lost")
	}
	if res := batchCall(t, f, q)[0]; res.Row == nil {
		t.Fatal(res.Error)
	}
	if _, err := os.Stat(payload); !errors.Is(err, os.ErrNotExist) || len(f.trashItems(t)) != 0 {
		t.Fatal("purge incomplete")
	}
	for _, name := range []string{other, newFile} {
		if b, err := os.ReadFile(name); err != nil || string(b) != "unrelated" {
			t.Fatal("other file changed")
		}
	}
	f.call(t, 404, "POST", "/api/restore", moveJSON(rec))
}

func TestCleanupCopies(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	for _, n := range []string{"a.mp4", "b.mp4", "c.mp4"} {
		if err := os.WriteFile(filepath.Join(root, n), []byte("synthetic video"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	f, _ := desktopFixture(t, t.TempDir(), nil)
	f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{}}`)
	f.manage(t, 200, "add", root)
	f.waitFolders(t, "ready")
	files := f.galleryItems(t, "")
	if len(files) != 3 {
		t.Fatal("missing fixtures")
	}
	q := cleanupRequest{Action: "erase"}
	for _, v := range files {
		q.Items = append(q.Items, cleanupTarget{File: &deleteRequest{v.Path, v.Digest, &v.Size, v.MTimeNS}})
	}
	for _, res := range batchCall(t, f, q) {
		if res.Row != nil || res.Error == "" {
			t.Fatal("lost exact set")
		}
	}
	q.Mode = "exact"
	for i := range q.Items {
		q.Items[i].Keep = q.Items[2].File
	}
	f.call(t, 400, "POST", "/api/cleanup", moveJSON(q))
	q.Items = q.Items[:2]
	q.Mode = "similar"
	if batchCall(t, f, q)[0].Row != nil {
		t.Fatal("unrelated component allowed")
	}
	q.Mode = "exact"
	keep := filepath.FromSlash(files[2].Path)
	if err := os.Rename(keep, keep+".offline"); err != nil {
		t.Fatal(err)
	}
	if batchCall(t, f, q)[0].Row != nil {
		t.Fatal("missing keeper")
	}
	if err := os.Rename(keep+".offline", keep); err != nil {
		t.Fatal(err)
	}
	q.Items[0].File.MTime = "0"
	r := batchCall(t, f, q)
	if r[0].Row != nil || r[1].Row == nil || len(f.galleryItems(t, "")) != 2 {
		t.Fatalf("partial batch %v", r)
	}
	q.Items = q.Items[:1]
	q.Items[0].File.MTime = files[0].MTimeNS
	if r := batchCall(t, f, q)[0]; r.Row == nil {
		t.Fatal(r.Error)
	}
	if got := f.galleryItems(t, ""); len(got) != 1 || got[0].Path != files[2].Path {
		t.Fatal("wrong survivor")
	}
	if !bytes.Contains(f.call(t, 200, "GET", "/api/duplicates", "").Body.Bytes(), []byte(`"exact":[]`)) {
		t.Fatal("stale report")
	}
}
