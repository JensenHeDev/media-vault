package scanner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestDiscoverNoHashIgnoreAndCancel(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"nested/one.png", "two.webm", "temp/hidden.jpg", "deep/Cache/image.jpg", "temp.tmp.jpg"} {
		put(t, root, name, []byte("synthetic"))
	}
	previous := byPath(scanOK(t, root, nil, Options{}))
	delete(previous, "two.webm")
	var seen []string
	r, err := Discover(t.Context(), root, previous, Options{Ignore: []string{"temp/", "Cache/", "*.tmp.jpg"}}, func(e Entry) error {
		if e.Size == 0 || e.MTimeNS == 0 || (e.SHA256 != "" && e.Path != "nested/one.png") {
			t.Fatal("unexpected fingerprint during discovery")
		}
		seen = append(seen, e.Path)
		return nil
	})
	slices.Sort(seen)
	if err != nil || !slices.Equal(seen, []string{"nested/one.png", "two.webm"}) || r.Reused != 1 || r.Hashed != 0 || len(r.Entries) != 0 || len(r.Removed) != 3 {
		t.Fatal(seen, r, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r, err = Discover(ctx, root, previous, Options{}, func(Entry) error { cancel(); return nil })
	if !errors.Is(err, context.Canceled) || len(r.Removed) != 0 {
		t.Fatal("cancellation reported removals", err)
	}
	abort := errors.New("stop writer")
	if _, err = Discover(t.Context(), root, nil, Options{}, func(Entry) error { return abort }); !errors.Is(err, abort) {
		t.Fatal("lost consumer error", err)
	}
}

func TestHashRejectsStaleDiscovery(t *testing.T) {
	root := t.TempDir()
	name := put(t, root, "movie.mp4", []byte("sample"))
	var entry Entry
	if _, err := Discover(t.Context(), root, nil, Options{}, func(e Entry) error { entry = e; return nil }); err != nil {
		t.Fatal(err)
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	if err := os.WriteFile(name, []byte("new sample"), 0600); err != nil {
		t.Fatal(err)
	}
	if digest, err := Hash(t.Context(), tree, entry, nil); err == nil || digest != "" {
		t.Fatal("fingerprinted a different version")
	}
}

func TestIncrementalDiscoveryOrderAndStop(t *testing.T) {
	root := t.TempDir()
	for i := range 138 {
		put(t, root, fmt.Sprintf("%02d/%03d.png", i/46, i), []byte("test"))
	}
	old := byPath(scanOK(t, root, nil, Options{}))
	delete(old, "00/033.png") // mixed new and known files
	put(t, root, "01/063.png", []byte("longer"))
	old["removed.png"] = Entry{Path: "removed.png"}
	var want, got []string
	if _, err := Discover(t.Context(), root, nil, Options{}, func(e Entry) error {
		want = append(want, e.Path)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r, err := Discover(t.Context(), root, old, Options{}, func(e Entry) error {
		if (e.SHA256 == "") != (e.Path == "00/033.png" || e.Path == "01/063.png") {
			t.Fatal("unexpected reuse decision")
		}
		got = append(got, e.Path)
		return nil
	})
	if err != nil || !slices.Equal(got, want) || r.Reused != 136 || r.Hashed != 0 ||
		!slices.Equal(r.Removed, []string{"removed.png"}) || len(r.Warnings) != 0 {
		t.Fatal("incremental order or accounting changed", err, r)
	}
	for _, stop := range []error{context.Canceled, errors.New("consumer stopped")} {
		ctx, cancel := context.WithCancel(t.Context())
		n := 0
		r, err := Discover(ctx, root, old, Options{}, func(e Entry) error {
			n++
			if n != 37 {
				return nil
			}
			if stop == context.Canceled {
				cancel()
				return nil
			}
			return stop
		})
		cancel()
		if n != 37 || !errors.Is(err, stop) || len(r.Removed) != 0 {
			t.Fatal("failed to stop ordered delivery", n, err)
		}
	}
}

func BenchmarkIncrementalDiscovery(b *testing.B) {
	root := b.TempDir()
	const count = 800
	for i := range count {
		dir := filepath.Join(root, fmt.Sprintf("set-%d", i/100))
		if i%100 == 0 {
			if err := os.Mkdir(dir, 0700); err != nil {
				b.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%04d.png", i)), []byte("sample"), 0600); err != nil {
			b.Fatal(err)
		}
	}
	seed, err := Scan(b.Context(), root, nil, Options{})
	if err != nil {
		b.Fatal(err)
	}
	old := byPath(seed)
	b.ReportAllocs()
	// Compare the first and third Windows attribute batches at a fixed
	// file count, independent of when the catalog publishes progress.
	var first32, first96 time.Duration
	for b.Loop() {
		seen := 0
		start := time.Now()
		r, err := Discover(b.Context(), root, old, Options{}, func(Entry) error {
			seen++
			switch seen {
			case 32:
				first32 += time.Since(start)
			case 96:
				first96 += time.Since(start)
			}
			return nil
		})
		if err != nil || seen != count || r.Reused != count || r.Hashed != 0 {
			b.Fatal("unexpected discovery", err)
		}
	}
	b.ReportMetric(float64(first32.Microseconds())/float64(b.N), "us/first32")
	b.ReportMetric(float64(first96.Microseconds())/float64(b.N), "us/first96")
}
