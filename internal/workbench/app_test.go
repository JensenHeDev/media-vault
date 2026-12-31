//go:build windows && (amd64 || arm64)

package workbench

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"media-vault/asset"
	"media-vault/catalog"
	"media-vault/metadata"
	"media-vault/scanner"
)

const (
	host     = "127.0.0.1:17831"
	origin   = "http://" + host
	name     = "合成图 + #.png"
	workflow = "{\n  \"seed\": 18446744073709551615, \"title\": \"山谷\"\n}"
)

type fixture struct {
	http.Handler
	root, db, digest string
	raw              []byte
	mtime            string
}

func setup(t *testing.T) fixture {
	t.Helper()
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "test.db")
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1024, 512))); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{name, "B.png", "other.png"} {
		if err := os.WriteFile(filepath.Join(root, path), buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "clip.mp4"), []byte("synthetic video"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := catalog.Scan(t.Context(), db, root, scanner.Options{Ignore: []string{"other.png"}}); err != nil {
		t.Fatal(err)
	}
	app, err := Open(db, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	})
	s := app.store
	base, err := s.Previous(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	next := base.Snapshot
	next.Assets = append([]asset.Asset(nil), next.Assets...)
	seed := ^uint64(0)
	for i := range next.Assets {
		v := &next.Assets[i]
		switch v.Path {
		case name:
			v.Metadata = &metadata.Metadata{Prompt: "sunset 林间山谷 <pre>", NegativePrompt: "blur", Seed: &seed, Model: "test", Workflow: json.RawMessage(workflow)}
		case "clip.mp4":
			v.Thumbnail = v.SHA256 + ".webp"
			v.DurationMS = 2000
		}
	}
	if err := s.Replace(t.Context(), base, next); err != nil {
		t.Fatal(err)
	}
	v, err := s.Media(name)
	if err != nil {
		t.Fatal(err)
	}
	return fixture{app.Handler(host), root, db, v.SHA256, buf.Bytes(), strconv.FormatInt(v.MTimeNS, 10)}
}

func (f fixture) call(t *testing.T, code int, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.ServeHTTP(w, r)
	if w.Code != code {
		t.Fatalf("%s %s status %d, expected %d", method, path, w.Code, code)
	}
	return w
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestDurationMergePages(t *testing.T) {
	var list []source
	for i, name := range []string{"z", "a"} {
		s, err := catalog.Create(filepath.Join(t.TempDir(), "clips.db"), t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		base, err := s.Previous(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		next := base.Snapshot
		for j, ms := range []int64{2000, 0, int64(1000 + 2000*i)} {
			next.Assets = append(next.Assets, asset.Asset{Entry: scanner.Entry{Path: fmt.Sprintf("%s%d.mp4", name, j), SHA256: strings.Repeat("b", 64), Size: 12}, Kind: asset.Video, DurationMS: ms})
		}
		if err := s.Replace(t.Context(), base, next); err != nil {
			t.Fatal(err)
		}
		list = append(list, source{store: s, prefix: name + "/"})
	}
	for order, want := range map[string][]string{
		"duration_asc":  {"z2", "z0", "a0", "a2", "z1", "a1"},
		"duration_desc": {"a2", "z0", "a0", "z2", "z1", "a1"},
	} {
		for i, name := range want {
			rows, err := sortedGallery(t.Context(), list, catalog.Filter{Sort: order, Limit: 1, Offset: i})
			if err != nil || len(rows) != 1 || rows[0].Path != name[:1]+"/"+name+".mp4" {
				t.Fatal(order, i, rows, err)
			}
		}
	}
}

func TestWorkbench(t *testing.T) {
	f := setup(t)
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		return f.call(t, 200, "GET", path, "")
	}
	for _, path := range []string{"/", "/app.css", "/app.js", "/view.js", "/review.js", "/tree.js", "/folders.js", "/timing.js", "/notices.txt", "/mark.svg"} {
		w := get(path)
		if w.Body.Len() < 100 || w.Header().Get("Cache-Control") != "no-store" ||
			!strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'self'") {
			t.Fatal(path)
		}
	}
	q := "?path=" + url.QueryEscape(name)
	v := decode[detail](t, get("/api/asset"+q))
	if v.Seed != "18446744073709551615" || v.MTimeNS != f.mtime || !v.Workflow || v.FullPath != filepath.Join(f.root, name) ||
		v.Negative != "blur" || v.Prompt != "sunset 林间山谷 <pre>" || v.Digest != f.digest {
		t.Fatal("incorrect details or lost precision")
	}
	w := get("/api/workflow" + q)
	if w.Body.String() != workflow || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal("workflow changed")
	}
	update := fmt.Sprintf(`{"path":%q,"sha256":%q,"rating":4,"tags":["云","star","云"]}`, name, f.digest)
	f.call(t, 200, "PATCH", "/api/asset", update)
	facets := decode[catalog.Facets](t, get("/api/library"))
	if facets.Images != 2 || facets.Videos != 1 || strings.Join(facets.Models, ",") != "test" || strings.Join(facets.Tags, ",") != "star,云" {
		t.Fatal("facets")
	}
	type page struct {
		Items []item
		More  bool
	}
	if p := decode[page](t, get("/api/assets?limit=1&offset=1")); !p.More || len(p.Items) != 1 || p.Items[0].Kind != asset.Video {
		t.Fatal("pagination")
	}
	if p := decode[page](t, get("/api/assets?kind=video")); p.More || len(p.Items) != 1 || p.Items[0].Kind != asset.Video {
		t.Fatal("video filter")
	}
	if p := decode[page](t, get("/api/assets?duration_max_ms=2001&sort=duration_asc")); p.More || len(p.Items) != 1 || p.Items[0].Duration != 2000 || p.Items[0].Kind != asset.Video {
		t.Fatal("duration filter")
	}
	if p := decode[page](t, get("/api/assets?duration_max_ms=2000")); len(p.Items) != 0 {
		t.Fatal("duration boundary")
	}
	for _, path := range []string{"/api/assets?duration_max_ms=2001&kind=image", "/api/assets?duration_max_ms=0", "/api/assets?sort=duration_bad"} {
		f.call(t, 400, "GET", path, "")
	}
	w = get("/api/assets?q=" + url.QueryEscape("间山 sunset") + "&kind=image&tag=star&rating=4&model=test")
	p := decode[page](t, w)
	if len(p.Items) != 1 || p.Items[0].Path != name || p.Items[0].Rating != 4 || strings.Contains(w.Body.String(), "seed") {
		t.Fatal("combined search")
	}
	if p := decode[page](t, get("/api/assets?rating=5")); len(p.Items) != 0 {
		t.Fatal("rating filter")
	}
	groups := decode[struct {
		Exact   []struct{ Paths []string }
		Members map[string]member
	}](t, get("/api/duplicates?threshold=0"))
	if len(groups.Exact) != 1 || len(groups.Exact[0].Paths) != 2 || groups.Members[name].Digest != f.digest {
		t.Fatal("duplicate report")
	}
	if !bytes.Equal(get("/api/media"+q).Body.Bytes(), f.raw) {
		t.Fatal("wrong source")
	}
	cfg, err := jpeg.DecodeConfig(get("/api/preview" + q).Body)
	if err != nil || cfg.Width != 512 || cfg.Height != 256 {
		t.Fatal("resized preview", err)
	}
	if got := get("/api/media?path=clip.mp4"); got.Header().Get("Content-Type") != "video/mp4" {
		t.Fatal("video")
	}
	f.call(t, 404, "GET", "/api/preview?path=clip.mp4", "")
	if err := os.MkdirAll(f.db+".thumbs", 0700); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(f.db+".thumbs", fmt.Sprintf("%x.webp", sha256.Sum256([]byte("synthetic video"))))
	if err := os.WriteFile(cache, []byte("RIFF0000WEBPsynthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := get("/api/preview?path=clip.mp4"); got.Header().Get("Content-Type") != "image/webp" || got.Body.String() != "RIFF0000WEBPsynthetic" {
		t.Fatal("video poster")
	}
	if data, err := os.ReadFile(filepath.Join(f.root, name)); err != nil || !bytes.Equal(data, f.raw) {
		t.Fatal("source changed")
	}
}

func TestBoundariesAndStaleData(t *testing.T) {
	f := setup(t)
	for _, path := range []string{"/api/assets?kind=text", "/api/assets?rating=6", "/api/assets?offset=-1", "/api/assets?limit=0", "/api/assets?q=%00", "/api/duplicates?threshold=65"} {
		f.call(t, 400, "GET", path, "")
	}
	for _, path := range []string{"/api/media?path=other.png", "/api/preview?path=../test.db", "/api/workflow?path=B.png", "/api/asset?path=missing", "/static/", "/test.db"} {
		f.call(t, 404, "GET", path, "")
	}
	f.call(t, 405, "DELETE", "/api/asset?path=B.png", "")
	f.call(t, 409, "GET", "/api/media?path=B.png&sha256=old", "")
	f.call(t, 409, "GET", "/api/asset?path=B.png&sha256=old", "")
	patch := fmt.Sprintf(`{"path":"B.png","sha256":%q,"rating":2}`, f.digest)
	f.call(t, 409, "PATCH", "/api/asset", strings.Replace(patch, f.digest, strings.Repeat("0", 64), 1))
	f.call(t, 422, "PATCH", "/api/asset", strings.Replace(patch, ":2", ":9", 1))
	for _, body := range []string{"{}", patch + patch, `{"unknown":true}`, strings.Repeat("x", 130<<10)} {
		f.call(t, 400, "PATCH", "/api/asset", body)
	}
	for _, tc := range []struct {
		host, origin, site, typ string
		code                    int
	}{
		{"localhost", origin, "", "application/json", 403},
		{host, "http://127.0.0.1:1", "", "application/json", 403},
		{host, "", "", "application/json", 403},
		{host, origin, "cross-site", "application/json", 403},
		{host, origin, "same-origin", "text/plain", 415},
	} {
		r := httptest.NewRequest("PATCH", origin+"/api/asset", strings.NewReader(patch))
		r.Host = tc.host
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Sec-Fetch-Site", tc.site)
		r.Header.Set("Content-Type", tc.typ)
		w := httptest.NewRecorder()
		f.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatal(w.Code, tc.code)
		}
	}
	if got := decode[detail](t, f.call(t, 200, "GET", "/api/asset?path=B.png", "")); got.Rating != 0 {
		t.Fatal("invalid edit persisted")
	}
	if err := os.WriteFile(filepath.Join(f.root, "B.png"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	f.call(t, 404, "GET", "/api/media?path=B.png", "")
	f.call(t, 404, "GET", "/api/preview?path=B.png", "")
}
