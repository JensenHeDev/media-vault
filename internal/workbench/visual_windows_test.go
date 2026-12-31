//go:build windows && (amd64 || arm64)

package workbench

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTrashVisualIdentity(t *testing.T) {
	f, home, root, d, closeApp := trashSetup(t)
	path := filepath.FromSlash(d.Path)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f.call(t, 200, "PATCH", "/api/asset", moveJSON(map[string]any{"path": d.Path, "sha256": d.Digest, "tags": []string{"精选"}, "rating": 5}))
	row := decode[trashItem](t, f.call(t, 200, "POST", "/api/trash", moveJSON(d)))
	closeApp()
	f, _ = desktopFixture(t, home, nil)
	if err := os.WriteFile(path, []byte("new unrelated file"), 0600); err != nil {
		t.Fatal(err)
	}
	q := "?folder=" + url.QueryEscape(root) + "&id=" + row.ID
	if !bytes.Equal(f.call(t, 200, "GET", "/api/trash/media"+q, "").Body.Bytes(), data) {
		t.Fatal("wrong content")
	}
	if got := f.call(t, 200, "GET", "/api/trash/preview"+q, "").Header().Get("Content-Type"); got != "image/jpeg" {
		t.Fatal(got)
	}
	meta := decode[struct {
		Width, Height, Rating int
		Tags                  []string
	}](t, f.call(t, 200, "GET", "/api/trash/info"+q, ""))
	if meta.Width != 64 || meta.Height != 48 || meta.Rating != 5 || !slices.Equal(meta.Tags, []string{"精选"}) {
		t.Fatal(meta)
	}
	for _, bad := range []string{q + "&path=other", q + "&id=" + row.ID, strings.Replace(q, row.ID, "..", 1), strings.Replace(q, row.ID, strings.Repeat("0", 32), 1), strings.Replace(q, "folder=", "folder=other", 1)} {
		f.call(t, 404, "GET", "/api/trash/media"+bad, "")
	}
	req := httptest.NewRequest("GET", origin+"/api/trash/media"+q, nil)
	req.Header.Set("Range", "bytes=5-20")
	w := httptest.NewRecorder()
	f.ServeHTTP(w, req)
	if w.Code != 206 || !bytes.Equal(w.Body.Bytes(), data[5:21]) {
		t.Fatalf("seek failed %d", w.Code)
	}
	payload := filepath.Join(root, trashDir, row.ID+".mvtrash")
	stat, err := os.Stat(payload)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err := os.WriteFile(payload, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(payload, stat.ModTime(), stat.ModTime()); err != nil {
		t.Fatal(err)
	}
	f.call(t, 409, "GET", "/api/trash/media"+q, "")
	f.call(t, 409, "GET", "/api/trash/preview"+q, "")
}

func TestCleanupWholeAndSimilar(t *testing.T) {
	for _, mode := range []string{"exact", "similar"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			for i := 0; i < 4; i++ {
				img := image.NewRGBA(image.Rect(0, 0, 64, 64))
				for y := 0; y < 64; y++ {
					for x := 0; x < 64; x++ {
						img.SetRGBA(x, y, color.RGBA{uint8(x * 3), uint8(y * 3), uint8(i / 2 * 12), 255})
					}
				}
				var buf bytes.Buffer
				if err := png.Encode(&buf, img); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("%d.png", i)), buf.Bytes(), 0600); err != nil {
					t.Fatal(err)
				}
			}
			f, _ := desktopFixture(t, t.TempDir(), nil)
			f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{}}`)
			f.manage(t, 200, "add", root)
			f.waitFolders(t, "ready")
			files := f.galleryItems(t, "")
			target := func(i int) *deleteRequest {
				v := files[i]
				return &deleteRequest{v.Path, v.Digest, &v.Size, v.MTimeNS}
			}
			last := 1
			if mode == "similar" {
				last = 2
			}
			group := files[0].Path
			q := cleanupRequest{Mode: mode, Threshold: 64, Action: "erase", Items: []cleanupTarget{{File: target(0), Whole: group}, {File: target(last), Whole: group}}}
			f.call(t, 400, "POST", "/api/cleanup", moveJSON(q))
			q.ConfirmWhole = true
			q.Items[1].Whole = files[last].Path
			f.call(t, 409, "POST", "/api/cleanup", moveJSON(q))
			q.Items[1].Whole = group
			q.Items[1].File.MTime = "1"
			f.call(t, 409, "POST", "/api/cleanup", moveJSON(q))
			q.Items[1].File = target(last)
			partial := q
			partial.Items = q.Items[:1]
			f.call(t, 409, "POST", "/api/cleanup", moveJSON(partial))
			if len(f.galleryItems(t, "")) != 4 {
				t.Fatal("invalid plan changed files")
			}
			if mode == "exact" {
				q.Items = append(q.Items, cleanupTarget{File: target(2), Keep: target(3)})
			}
			for _, r := range batchCall(t, f, q) {
				if r.Row == nil {
					t.Fatal(r.Error)
				}
			}
			survivors := f.galleryItems(t, "")
			if len(survivors) != 4-len(q.Items) || survivors[len(survivors)-1].Path != files[3].Path {
				t.Fatalf("wrong survivors %+v", survivors)
			}
			if mode == "similar" && survivors[0].Path != files[1].Path {
				t.Fatal("hidden copy removed")
			}
		})
	}
}

func TestCleanupFilterSnapshot(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "clips"), 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 505; i++ {
		if err := os.WriteFile(filepath.Join(root, "clips", fmt.Sprintf("%04d.webm", i)), []byte("clip"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	mediaFolder(t, root)
	f, _ := desktopFixture(t, t.TempDir(), nil)
	f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{}}`)
	f.manage(t, 200, "add", root)
	f.waitFolders(t, "ready")
	path := "/api/selection?folder=" + url.QueryEscape(root) + "&dir=clips&kind=video&sort=name"
	page := decode[galleryPage](t, f.call(t, 200, "GET", path, ""))
	if len(page.Items) != 505 || !strings.HasSuffix(page.Items[504].Path, "0504.webm") {
		t.Fatalf("incomplete %d", len(page.Items))
	}
	if len(decode[galleryPage](t, f.call(t, 200, "GET", path+"&rating=5", "")).Items) != 0 {
		t.Fatal("rating ignored")
	}
}
