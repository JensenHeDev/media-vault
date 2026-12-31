package scanner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// The scanner selects by extension and hashes opaque bytes. Generate all
// payloads here, including empty and deliberately non-decodable media.
func put(t *testing.T, root, name string, data []byte) string {
	t.Helper()
	file := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0644); err != nil {
		t.Fatal(err)
	}
	return file
}

func scanOK(t *testing.T, root string, prev map[string]Entry, options Options) Result {
	t.Helper()
	res, err := Scan(t.Context(), root, prev, options)
	if err != nil {
		t.Fatal(err)
	}
	if res.Hashed+res.Reused != len(res.Entries) {
		t.Fatal("inconsistent counts")
	}
	return res
}

func byPath(res Result) map[string]Entry {
	m := map[string]Entry{}
	for _, entry := range res.Entries {
		m[entry.Path] = entry
	}
	return m
}

func paths(res Result) []string {
	out := make([]string, 0, len(res.Entries))
	for _, e := range res.Entries {
		out = append(out, e.Path)
	}
	return out
}

func setTime(t *testing.T, file string, ns int64) {
	t.Helper()
	stamp := time.Unix(0, ns)
	if err := os.Chtimes(file, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}

func TestIncremental(t *testing.T) {
	root := t.TempDir()
	files := map[string][]byte{
		"a.MOV":       bytes.Repeat([]byte{1, 3, 9, 7}, 300001),
		"a/x.jpg":     []byte("same"),
		"empty.webp":  nil,
		"未命名/相片.HEIC": []byte("same"),
	}
	for name, data := range files {
		put(t, root, name, data)
	}
	put(t, root, "notes.jpg.txt", []byte("skip"))
	first := scanOK(t, root, nil, Options{})
	want := []string{"a.MOV", "a/x.jpg", "empty.webp", "未命名/相片.HEIC"}
	if first.Hashed != len(files) || len(first.Removed) != 0 || !slices.Equal(paths(first), want) {
		t.Fatalf("initial paths/counts: %v, %d hashed", paths(first), first.Hashed)
	}
	for _, e := range first.Entries {
		data := files[e.Path]
		info, err := os.Stat(filepath.Join(root, e.Path))
		if err != nil {
			t.Fatal(err)
		}
		if e.Size != int64(len(data)) || e.MTimeNS != info.ModTime().UnixNano() || e.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) {
			t.Fatalf("wrong metadata or digest for %q", e.Path)
		}
	}
	prev := byPath(first)
	pristine := maps.Clone(prev)
	again := scanOK(t, root, prev, Options{})
	if again.Hashed != 0 || !slices.Equal(again.Entries, first.Entries) || len(again.Removed) != 0 {
		t.Fatal("unchanged scan did not reuse all entries")
	}
	// Change just one cache key field per file.
	changed := put(t, root, "a/x.jpg", []byte("longer payload"))
	setTime(t, changed, prev["a/x.jpg"].MTimeNS)
	setTime(t, filepath.Join(root, "a.MOV"), prev["a.MOV"].MTimeNS+int64(10*time.Second))
	if err := os.Remove(filepath.Join(root, "empty.webp")); err != nil {
		t.Fatal(err)
	}
	prev["earlier.mp4"] = Entry{Path: "earlier.mp4"}
	pristine["earlier.mp4"] = prev["earlier.mp4"]
	put(t, root, "new.AVI", []byte("added"))
	next := scanOK(t, root, prev, Options{})
	if next.Hashed != 3 || next.Reused != 1 || !slices.Equal(next.Removed, []string{"earlier.mp4", "empty.webp"}) ||
		!slices.Equal(paths(next), []string{"a.MOV", "a/x.jpg", "new.AVI", "未命名/相片.HEIC"}) {
		t.Fatalf("incremental scan: %v, %v, %d hashed", paths(next), next.Removed, next.Hashed)
	}
	if !maps.Equal(prev, pristine) {
		t.Fatal("previous inventory mutated")
	}
	if byPath(next)["a/x.jpg"].SHA256 == prev["a/x.jpg"].SHA256 {
		t.Fatal("stale hash")
	}
}

func TestVerifyAndCacheValidation(t *testing.T) {
	root := t.TempDir()
	file := put(t, root, "sample.png", []byte("abc"))
	first := scanOK(t, root, nil, Options{}).Entries[0]
	put(t, root, first.Path, []byte("xyz"))
	setTime(t, file, first.MTimeNS)
	previous := map[string]Entry{first.Path: first}
	cached := scanOK(t, root, previous, Options{})
	if cached.Reused != 1 || cached.Entries[0] != first {
		t.Fatal("same size and mtime should reuse")
	}
	fresh := scanOK(t, root, previous, Options{Verify: true})
	if fresh.Hashed != 1 || fresh.Entries[0].SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte("xyz"))) {
		t.Fatal("verify did not read original data again")
	}
	for _, bad := range []Entry{
		{Path: "different.png", Size: first.Size, MTimeNS: first.MTimeNS, SHA256: first.SHA256},
		{Path: first.Path, Size: first.Size, MTimeNS: first.MTimeNS, SHA256: "ffff"},
		{Path: first.Path, Size: first.Size, MTimeNS: first.MTimeNS, SHA256: strings.Repeat("z", 64)},
		{Path: first.Path, Size: first.Size, MTimeNS: first.MTimeNS + 1, SHA256: first.SHA256},
	} {
		got := scanOK(t, root, map[string]Entry{first.Path: bad}, Options{})
		if got.Hashed != 1 || got.Entries[0] != fresh.Entries[0] {
			t.Fatal("invalid cache entry reused")
		}
	}
}

func TestVideoExtensions(t *testing.T) {
	for _, name := range []string{"a.MP4", "clip.MoV", "test.mKv", "a/b.webm", "name.AVI", "v.m2ts", "x.3gp"} {
		if !IsVideo(name) || !IsMedia(name) {
			t.Errorf("missed %q", name)
		}
	}
	for _, name := range []string{"x.jpg", "a.mp4.tmp", "no-ext", "x.mov/README", "x.gif"} {
		if IsVideo(name) {
			t.Errorf("unexpected video %q", name)
		}
	}
}

func TestScanErrorsDiscardResults(t *testing.T) {
	root := t.TempDir()
	file := put(t, root, "a.png", []byte("first"))
	prev := map[string]Entry{"missing.png": {Path: "missing.png"}}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		ctx  context.Context
		name string
		opts Options
	}{
		{canceled, root, Options{}},
		{t.Context(), filepath.Join(root, "absent"), Options{}},
		{t.Context(), file, Options{}},
		{t.Context(), "", Options{}},
		{t.Context(), root, Options{Ignore: []string{"bad/["}}},
	} {
		got, err := Scan(tc.ctx, tc.name, prev, tc.opts)
		if err == nil || !reflect.DeepEqual(got, Result{}) {
			t.Fatal("failure returned a partial inventory")
		}
		if tc.ctx.Err() != nil && !errors.Is(err, context.Canceled) {
			t.Fatal("cancellation lost")
		}
	}
}
