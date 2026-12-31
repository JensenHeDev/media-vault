package workbench

import (
	"bytes"
	"encoding/hex"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"media-vault/asset"
	"media-vault/catalog"
)

// Only fixed, inert media types are served. No directory or arbitrary file
// handler points at either the library or the thumbnail cache.
var formats = map[string]string{
	".png": "image/png", ".apng": "image/apng", ".gif": "image/gif",
	".jpeg": "image/jpeg", ".jpg": "image/jpeg", ".jpe": "image/jpeg", ".jfif": "image/jpeg",
	".webp": "image/webp", ".avif": "image/avif", ".bmp": "image/bmp",
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".mov": "video/quicktime",
	".mkv": "video/x-matroska", ".ogv": "video/ogg", ".avi": "video/x-msvideo",
	".mpg": "video/mpeg", ".mpeg": "video/mpeg",
}

func (a *App) media(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s, rel, release := a.resolve(q.Get("path"))
	if release == nil {
		fail(w, catalog.ErrNotFound)
		return
	}
	v, err := s.store.Media(rel)
	release()
	if err != nil {
		fail(w, err)
		return
	}
	if !sameRequest(q, v) {
		fail(w, catalog.ErrReplaced)
		return
	}
	preview := r.URL.Path == "/api/preview"
	typ := formats[strings.ToLower(filepath.Ext(v.Path))]
	var file *os.File
	if preview && v.Kind == asset.Video {
		file, err = s.thumbnail(v)
		typ = "image/webp"
	} else {
		if typ == "" {
			http.Error(w, "Unsupported format", http.StatusUnsupportedMediaType)
			return
		}
		file, err = s.open(v)
	}
	if err != nil {
		fail(w, catalog.ErrNotFound)
		return
	}
	defer file.Close()
	if preview && v.Kind == asset.Image {
		switch typ {
		case "image/png", "image/apng", "image/gif", "image/jpeg":
			a.preview(w, r, file, v)
			return
		}
		// Browser-native WebP, BMP and AVIF have no standard Go decoder.
		if v.Size > 64<<20 {
			http.Error(w, "Preview too large", http.StatusRequestEntityTooLarge)
			return
		}
	}
	w.Header().Set("Content-Type", typ)
	http.ServeContent(w, r, v.Path, time.Time{}, file)
}

// Resolve only slash-separated catalog paths inside the pinned root. Skip
// links, including a directory replaced by a junction since the last scan.
func openRegular(root *os.Root, path string, expected *asset.Asset) (*os.File, error) {
	name, err := filepath.Localize(path)
	if err != nil || name == "." {
		return nil, os.ErrInvalid
	}
	for p := filepath.Dir(name); p != "."; p = filepath.Dir(p) {
		d, err := root.Lstat(p)
		if err != nil || !d.IsDir() || d.Mode()&os.ModeSymlink != 0 {
			return nil, os.ErrInvalid
		}
	}
	before, err := root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(info, before) || (expected != nil &&
		(info.Size() != expected.Size || info.ModTime().UnixNano() != expected.MTimeNS)) {
		f.Close()
		return nil, os.ErrInvalid
	}
	return f, nil
}

func (a source) thumbnail(v asset.Asset) (*os.File, error) {
	dir := a.store.ThumbnailDir()
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 ||
		len(v.SHA256) != 64 || v.Thumbnail != v.SHA256+".webp" {
		return nil, os.ErrInvalid
	}
	if _, err := hex.DecodeString(v.SHA256); err != nil {
		return nil, os.ErrInvalid
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := openRegular(root, v.Thumbnail, nil)
	if err != nil {
		return nil, err
	}
	var header [12]byte
	if _, err := f.ReadAt(header[:], 0); err != nil || string(header[:4]) != "RIFF" || string(header[8:]) != "WEBP" {
		f.Close()
		return nil, os.ErrInvalid
	}
	return f, nil
}

// media validates the current file, root and digest before every cache hit.
// Keep the original one-image decode budget even for simultaneous cold loads.
func (a *App) preview(w http.ResponseWriter, r *http.Request, f *os.File, v asset.Asset) {
	// A pending asset has no content identity. Never share cache entries
	// under an empty key, even across two different libraries.
	var data []byte
	if v.SHA256 != "" {
		data = a.previews.get(v.SHA256)
	}
	if data == nil {
		select {
		case a.decoders <- struct{}{}:
		case <-r.Context().Done():
			return
		}
		// A matching request may have populated the cache while we waited.
		if v.SHA256 != "" {
			data = a.previews.get(v.SHA256)
		}
		var err error
		if data == nil && r.Context().Err() == nil {
			data, err = render(f, v.Size)
			if err == nil && v.SHA256 != "" {
				a.previews.put(v.SHA256, data)
			}
		}
		<-a.decoders
		if err != nil {
			http.Error(w, "Preview unavailable", http.StatusUnprocessableEntity)
			return
		}
		if r.Context().Err() != nil {
			return
		}
	}
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeContent(w, r, "preview.jpg", time.Time{}, bytes.NewReader(data))
}

func render(f io.Reader, size int64) ([]byte, error) {
	if size > 64<<20 || size < 1 {
		return nil, os.ErrInvalid
	}
	raw := make([]byte, size)
	if _, err := io.ReadFull(f, raw); err != nil {
		return nil, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 32_000_000/cfg.Height {
		return nil, os.ErrInvalid
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	long := max(512, b.Dx(), b.Dy())
	width, height := max(1, b.Dx()*512/long), max(1, b.Dy()*512/long)
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	// Preserve the four original sample locations and 16-bit premultiplied
	// colors. RGBA64At avoids allocating a color interface for each sample.
	xs := samplePositions(b.Min.X, b.Dx(), width)
	ys := samplePositions(b.Min.Y, b.Dy(), height)
	fast, _ := img.(image.RGBA64Image)
	for y, yp := range ys {
		for x, xp := range xs {
			var r, g, bv uint32
			for _, sy := range yp {
				for _, sx := range xp {
					var red, green, blue uint32
					if fast != nil {
						c := fast.RGBA64At(sx, sy)
						red, green, blue = uint32(c.R), uint32(c.G), uint32(c.B)
					} else {
						red, green, blue, _ = img.At(sx, sy).RGBA()
					}
					r, g, bv = r+red, g+green, bv+blue
				}
			}
			out.SetRGBA(x, y, color.RGBA{uint8(r >> 10), uint8(g >> 10), uint8(bv >> 10), 255})
		}
	}
	var dst bytes.Buffer
	err = jpeg.Encode(&dst, out, &jpeg.Options{Quality: 86})
	return dst.Bytes(), err
}

func samplePositions(minimum, src, dst int) [][2]int {
	positions := make([][2]int, dst)
	for i := range positions {
		positions[i] = [2]int{minimum + (4*i+1)*src/(4*dst), minimum + (4*i+3)*src/(4*dst)}
	}
	return positions
}
