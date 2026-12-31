package asset

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"

	"media-vault/metadata"
	"media-vault/phash"
	"media-vault/scanner"
)

// Bound per-worker memory before decoding untrusted headers.
const (
	maxImageBytes = 64 << 20
	maxPixels     = 32_000_000
)

// Enrich fingerprints and analyzes a discovered image from one bounded read.
// A matching prior digest leaves the existing analysis in SQLite untouched.
// Large files and videos use the streaming hasher instead.
func Enrich(ctx context.Context, source *os.Root, entry scanner.Entry, previous string, buffer []byte) (Asset, error) {
	a := Asset{Entry: entry, Kind: Image}
	if err := ctx.Err(); err != nil {
		return a, err
	}
	if scanner.IsVideo(entry.Path) {
		a.Kind = Video
	} else if a.canDecode() {
		data, err := a.readImage(source)
		if err != nil {
			return a, err
		}
		a.SHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
		if a.SHA256 != previous && ctx.Err() == nil {
			a.decode(data)
		}
		return a, ctx.Err()
	}
	if a.SHA256 == "" {
		var err error
		a.SHA256, err = scanner.Hash(ctx, source, entry, buffer)
		if err != nil {
			return a, err
		}
	}
	return a, ctx.Err()
}

func (a *Asset) canDecode() bool {
	switch strings.ToLower(filepath.Ext(a.Path)) {
	case ".png", ".apng", ".jpg", ".jpeg", ".jpe", ".jfif", ".gif":
	default:
		a.Warnings = append(a.Warnings, "unsupported_format")
		return false
	}
	if a.Size > maxImageBytes {
		a.Warnings = append(a.Warnings, "byte_limit")
		return false
	}
	return true
}

func (a *Asset) analyze(ctx context.Context, source *os.Root) error {
	if !a.canDecode() {
		return nil
	}

	// Hashing and decoding are separate passes. Use a single bounded snapshot
	// for both decoders, and never attach results to a different fingerprint.
	data, err := a.readImage(source)
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != a.SHA256 {
		return errors.New("content changed during scan")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	a.decode(data)
	return ctx.Err()
}

func (a *Asset) readImage(source *os.Root) ([]byte, error) {
	name, err := filepath.Localize(a.Path)
	if err != nil {
		return nil, err
	}
	before, err := source.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() || before.Size() != a.Size || before.ModTime().UnixNano() != a.MTimeNS {
		return nil, errors.New("file changed during scan")
	}
	f, err := source.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(before, info) {
		return nil, errors.New("file replaced during scan")
	}
	data := make([]byte, a.Size)
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, err
	}
	after, err := source.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, after) || after.Size() != a.Size || after.ModTime().UnixNano() != a.MTimeNS {
		return nil, errors.New("file changed during analysis")
	}
	return data, nil
}

func (a *Asset) decode(data []byte) {
	if bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		m, err := metadata.ParsePNG(bytes.NewReader(data))
		if err != nil {
			a.Warnings = append(a.Warnings, "invalid_metadata")
		} else {
			a.Metadata = &m
		}
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 {
		a.Warnings = append(a.Warnings, "invalid_image")
		return
	}
	a.Width, a.Height = cfg.Width, cfg.Height
	if cfg.Width > maxPixels/cfg.Height {
		a.Warnings = append(a.Warnings, "pixel_limit")
		return
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		a.Warnings = append(a.Warnings, "invalid_image")
		return
	}
	a.DHash = fmt.Sprintf("%016x", phash.DHash(img))
	a.PHash = fmt.Sprintf("%016x", phash.PHash(img))
}
