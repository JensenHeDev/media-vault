//go:build windows && (amd64 || arm64)

package workbench

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/png"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"media-vault/asset"
	"media-vault/catalog"
	"media-vault/metadata"
	"media-vault/scanner"
)

func BenchmarkRenderPNG(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 1280, 960))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = byte(i/4), byte(i/97), byte(i/1024), 255
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := render(bytes.NewReader(buf.Bytes()), int64(buf.Len())); err != nil {
			b.Fatal(err)
		}
	}
}

// Include storage, grouping, JSON and middleware, without network or fixture cost.
func BenchmarkWorkbench12000(b *testing.B) {
	root := b.TempDir()
	path := filepath.Join(b.TempDir(), "catalog.db")
	s, err := catalog.Create(path, root)
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	base, err := s.Previous(b.Context())
	if err != nil {
		b.Fatal(err)
	}
	next := base.Snapshot
	for i := range 12000 {
		digest := sha256.Sum256([]byte(fmt.Sprint(i)))
		a := asset.Asset{Kind: asset.Image, Entry: scanner.Entry{Path: fmt.Sprintf("%05d.png", i), Size: 1000, SHA256: fmt.Sprintf("%x", digest)}, Width: 800, Height: 600, PHash: fmt.Sprintf("%x", digest[:8]), Metadata: &metadata.Metadata{Prompt: fmt.Sprintf("ocean group%03d", i%120), Model: "demo"}}
		if i%100 == 99 {
			a.SHA256 = next.Assets[i-1].SHA256
		}
		next.Assets = append(next.Assets, a)
	}
	if err := s.Replace(b.Context(), base, next); err != nil {
		b.Fatal(err)
	}
	app, err := Open(path, root)
	if err != nil {
		b.Fatal(err)
	}
	defer app.Close()
	h := app.Handler(host)
	for _, tc := range []struct {
		name, path string
		cold       bool
	}{
		{"gallery", "assets", false},
		{"search", "assets?q=group042", false},
		{"duplicates-cold", "duplicates?threshold=6", true},
		{"duplicates-warm", "duplicates?threshold=6", false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			req := httptest.NewRequest("GET", origin+"/api/"+tc.path, nil)
			h.ServeHTTP(httptest.NewRecorder(), req)
			b.ReportAllocs()
			for b.Loop() {
				if tc.cold {
					app.reports.data = nil
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				if w.Code != 200 || w.Body.Len() < 500 {
					b.Fatalf("invalid response %d", w.Code)
				}
			}
		})
	}
}
