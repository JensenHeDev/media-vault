//go:build windows && (amd64 || arm64)

package workbench

import (
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTrashVideoAndDuplicates(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	home, root := t.TempDir(), t.TempDir()
	for _, name := range []string{"clip.mp4", "copy.mp4"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("synthetic video"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	f, _ := desktopFixture(t, home, nil)
	f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{}}`)
	f.manage(t, 200, "add", root)
	f.waitFolders(t, "ready")
	videos := f.galleryItems(t, "kind=video")
	groups := func() int {
		return len(decode[struct{ Members map[string]member }](t, f.call(t, 200, "GET", "/api/duplicates", "")).Members)
	}
	if len(videos) != 2 || groups() != 2 {
		t.Fatal("initial duplicates")
	}
	v := videos[0]
	q := "/api/media?path=" + url.QueryEscape(v.Path)
	f.call(t, 200, "GET", q, "")
	row := decode[trashItem](t, f.call(t, 200, "POST", "/api/trash", moveJSON(deleteRequest{v.Path, v.Digest, &v.Size, v.MTimeNS})))
	f.call(t, 404, "GET", q, "")
	if groups() != 0 || len(f.galleryItems(t, "kind=video")) != 1 {
		t.Fatal("stale duplicate report")
	}
	f.call(t, 200, "GET", "/api/media?path="+url.QueryEscape(videos[1].Path), "")
	f.call(t, 200, "POST", "/api/restore", moveJSON(restoreRequest{row.Folder, row.ID}))
	if groups() != 2 || len(f.galleryItems(t, "kind=video")) != 2 {
		t.Fatal("video not restored")
	}
}

func TestTrashScanAndRepeatedRequests(t *testing.T) {
	f, home, root, del, closeApp := trashSetup(t)
	closeApp()
	app, err := OpenDesktop(home, nil, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	f = fixture{Handler: app.Handler(host)}
	m := app.manager
	m.discovery <- struct{}{}
	m.discovery <- struct{}{}
	f.manage(t, 200, "scan", root)
	f.call(t, 423, "POST", "/api/trash", moveJSON(del))
	<-m.discovery
	<-m.discovery
	f.waitFolders(t, "ready")
	m.mu.Lock()
	folder := m.entries[0]
	folder.moving = true
	m.queue(folder)
	m.mu.Unlock()
	f.manage(t, 400, "remove", root)
	f.call(t, 400, "POST", "/api/folders", `{"action":"preferences","preferences":{"ignore":["*.png"]}}`)
	f.call(t, 423, "POST", "/api/trash", moveJSON(del))
	m.mu.Lock()
	deferred := folder.queued && folder.stopScan == nil
	folder.moving = false
	m.queue(folder)
	m.mu.Unlock()
	if !deferred {
		t.Fatal("lost queued scan")
	}
	f.waitFolders(t, "ready")
	f.call(t, 200, "GET", "/api/preview?path="+url.QueryEscape(del.Path), "")
	if app.previews.get(del.Digest) == nil {
		t.Fatal("missing warm preview")
	}
	results := make(chan int, 2)
	for range 2 {
		go func() {
			req := httptest.NewRequest("POST", origin+"/api/trash", strings.NewReader(moveJSON(del)))
			req.Header.Set("Origin", origin)
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			f.ServeHTTP(w, req)
			results <- w.Code
		}()
	}
	ok := 0
	for range 2 {
		switch code := <-results; code {
		case 200:
			ok++
		case 404, 423:
		default:
			t.Fatal("unexpected response", code)
		}
	}
	if ok != 1 || len(f.trashItems(t)) != 1 || app.previews.get(del.Digest) != nil {
		t.Fatal("duplicate move or stale preview")
	}
}

func TestTrashWatcher(t *testing.T) {
	root := t.TempDir()
	raw := mediaFolder(t, root)
	f, _ := desktopFixture(t, t.TempDir(), nil)
	f.manage(t, 200, "add", root)
	f.waitFolders(t, "ready")
	v := f.galleryItems(t, "")[0]
	row := decode[trashItem](t, f.call(t, 200, "POST", "/api/trash", moveJSON(deleteRequest{v.Path, v.Digest, &v.Size, v.MTimeNS})))
	if err := os.WriteFile(filepath.Join(root, "other.png"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(10 * time.Second)
	for {
		rows := f.galleryItems(t, "")
		if len(rows) == 1 && strings.HasSuffix(rows[0].Path, "/other.png") {
			break
		}
		if time.Now().After(until) {
			t.Fatal("notification lost or deleted row revived")
		}
		time.Sleep(75 * time.Millisecond)
	}
	f.waitFolders(t, "ready")
	f.call(t, 200, "POST", "/api/restore", moveJSON(restoreRequest{row.Folder, row.ID}))
	if len(f.galleryItems(t, "")) != 2 {
		t.Fatal("restore after watch")
	}
}
