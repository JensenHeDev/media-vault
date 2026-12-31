//go:build windows && (amd64 || arm64)

package catalog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"media-vault/asset"
	"media-vault/scanner"
)

func writePNGs(t testing.TB, root string, n int) {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 64, 48))); err != nil {
		t.Fatal(err)
	}
	for i := range n {
		file := filepath.Join(root, fmt.Sprintf("sample-%04d.png", i))
		if err := os.WriteFile(file, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		stamp := time.Unix(1700000000+int64(i), 0)
		if err := os.Chtimes(file, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStreamVisibilityAndOrder(t *testing.T) {
	s, db, root := fresh(t)
	const n = 384
	writePNGs(t, root, n)
	start := time.Now()
	var first, listed time.Duration
	var processed int
	count, report, err := Stream(t.Context(), db, root, StreamOptions{Workers: 1, Progress: func(p Progress) error {
		if p.Phase == Discovering && p.Count > 0 && first == 0 {
			if p.Count >= n || p.Count != p.Discovered || p.Count > firstDiscoveryBatch {
				t.Fatal("late publication", p.Count)
			}
			hits, err := s.Search(t.Context(), Filter{Query: "sample", Limit: n})
			if err != nil || len(hits) != p.Count || hits[0].SHA256 != "" || hits[0].Size == 0 || hits[0].MTimeNS == 0 {
				t.Fatal("not searchable during walk", len(hits), err)
			}
			dirs, err := s.DirectoryStats(t.Context())
			if err != nil || dirs[""].Total != p.Count {
				t.Fatal("missing live count", err)
			}
			first = time.Since(start)
		}
		if p.Phase == Enriching {
			if p.Total != n || p.Count != n {
				t.Fatal("wrong total")
			}
			if p.Completed == 0 {
				listed = time.Since(start)
				fp, err := s.Fingerprints(t.Context())
				if err != nil || len(fp) != 0 {
					t.Fatal("pending digest included in duplicates", err)
				}
			} else {
				if len(p.Paths) > 16 || len(p.Paths) != p.Completed-processed {
					t.Fatal("batch sizes")
				}
				for _, name := range p.Paths {
					processed++
					if name != fmt.Sprintf("sample-%04d.png", n-processed) {
						t.Fatal("incorrect newest-first order")
					}
				}
				a, err := s.Inspect(p.Paths[0])
				if err != nil || len(a.SHA256) != 64 || len(a.PHash) != 16 || a.Width != 64 {
					t.Fatal("commit not visible", err)
				}
			}
		}
		return nil
	}})
	if err != nil || count != n || processed != n || first == 0 || listed < first || report != nil {
		t.Fatal(count, processed, first, listed, err)
	}
	elapsed := time.Since(start)
	start = time.Now()
	count, _, err = Stream(t.Context(), db, root, StreamOptions{Progress: func(p Progress) error {
		if p.Total != 0 || p.Changed {
			t.Fatal("unchanged files processed again")
		}
		return nil
	}})
	if err != nil || count != n {
		t.Fatal(count, err)
	}
	t.Logf("%d generated PNGs, single worker: first searchable batch %s, listed %s, complete %s, unchanged rescan %s", n, first, listed, elapsed, time.Since(start))
}

func TestMixedInventorySortedAndRankedPages(t *testing.T) {
	s, db, root := fresh(t)
	writePNGs(t, root, 48)
	_, _, err := Stream(t.Context(), db, root, StreamOptions{Workers: 2, Progress: func(p Progress) error {
		if p.Phase != Enriching || p.Completed == 0 || p.Completed == p.Total {
			return nil
		}
		for _, order := range []string{"", "name", "mtime", "size"} {
			for _, text := range []string{"", "sample"} {
				seen := map[string]bool{}
				for offset := 0; offset < 48; offset += 12 {
					rows, err := s.Gallery(t.Context(), Filter{Sort: order, Query: text, Limit: 12, Offset: offset})
					if err != nil || len(rows) != 12 {
						t.Fatal(order, text, offset, len(rows), err)
					}
					for i, v := range rows {
						if seen[v.Path] {
							t.Fatal("duplicated row across pages")
						}
						seen[v.Path] = true
						if order == "mtime" && v.Path != fmt.Sprintf("sample-%04d.png", 47-offset-i) {
							t.Fatal("incorrect modification order")
						}
						if order == "name" && v.Path != fmt.Sprintf("sample-%04d.png", offset+i) {
							t.Fatal("incorrect name order")
						}
					}
				}
			}
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCancelStreamResumeAndStaleWriter(t *testing.T) {
	s, db, root := fresh(t)
	old := sample(1)
	replace(t, s, old)
	writePNGs(t, root, 210)
	for _, phase := range []string{Discovering, Enriching} {
		ctx, cancel := context.WithCancel(t.Context())
		_, _, err := Stream(ctx, db, root, StreamOptions{Progress: func(p Progress) error {
			if p.Phase == phase && p.Changed && (phase == Discovering || p.Completed > 0) {
				cancel()
			}
			return nil
		}})
		cancel()
		if !errors.Is(err, context.Canceled) {
			t.Fatal("cancel ignored", phase, err)
		}
		if ok, err := s.HasPending(t.Context()); err != nil || !ok {
			t.Fatal("lost resumable queue", err)
		}
		if phase == Discovering {
			if _, err := s.Inspect(old.Path); err != nil {
				t.Fatal("incomplete walk pruned an unseen file")
			}
		} else if _, err := s.Inspect(old.Path); !errors.Is(err, ErrNotFound) {
			t.Fatal("complete discovery failed to prune")
		}
	}
	if n, _, err := Sync(t.Context(), db, root); err != nil || n != 210 {
		t.Fatal(n, err)
	}
	if ok, err := s.HasPending(t.Context()); err != nil || ok {
		t.Fatal("queue left behind", err)
	}
	if err := os.WriteFile(filepath.Join(root, "extra.raw"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	raced := false
	_, _, err := Stream(t.Context(), db, root, StreamOptions{Progress: func(p Progress) error {
		if !raced && p.Phase == Enriching {
			raced = true
			_, _, err := Sync(t.Context(), db, root)
			return err
		}
		return nil
	}})
	if err == nil || !strings.Contains(err.Error(), "stale") || !raced {
		t.Fatal("superseded writer was accepted", err)
	}
	if a, err := s.Inspect("extra.raw"); err != nil || len(a.SHA256) != 64 {
		t.Fatal("newer result lost")
	}
}

func TestStreamShadowsOldAnnotations(t *testing.T) {
	s, db, root := fresh(t)
	a := sample(1)
	a.Path = "new.png"
	replace(t, s, a)
	stars := 4
	if _, err := s.Annotate(t.Context(), a.Path, []string{"privateTag"}, &stars); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, a.Path), []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	_, _, err := Stream(t.Context(), db, root, StreamOptions{Progress: func(p Progress) error {
		if p.Phase != Enriching || p.Completed > 0 {
			return nil
		}
		v, err := s.Inspect(a.Path)
		if err != nil || v.SHA256 != "" || v.Rating != 0 || len(v.Tags) > 0 || v.Metadata != nil {
			t.Fatal("old content leaked", err)
		}
		for _, q := range []string{"Aurora", "privateTag"} {
			rows, err := s.Search(t.Context(), Filter{Query: q, Limit: 1})
			if err != nil || len(rows) != 0 {
				t.Fatal("stale FTS entry", q, err)
			}
		}
		if _, err := s.AnnotateVersion(t.Context(), a.Path, a.SHA256, nil, &stars); !errors.Is(err, ErrReplaced) {
			t.Fatal("accepted stale edit", err)
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDiscoveryBatchSizes(t *testing.T) {
	// Pre-fill the channel so no I/O timing influences batch boundaries.
	events := make(chan int, 32+2*96+3)
	for i := range cap(events) {
		events <- i
	}
	close(events)
	want := []int{32, 96, 96, 3}
	next := 0
	err := consume(t.Context(), events, firstDiscoveryBatch, discoveryBatch, func(batch []int) error {
		if len(want) == 0 || len(batch) != want[0] {
			t.Fatalf("unexpected batch of %d at item %d", len(batch), next)
		}
		want = want[1:]
		for _, item := range batch {
			if item != next {
				t.Fatalf("got %d, want %d", item, next)
			}
			next++
		}
		return nil
	})
	if err != nil || len(want) != 0 {
		t.Fatalf("missing batches %v: %v", want, err)
	}
}

func TestFlushWhileProducerBlocked(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	events := make(chan int, 1)
	events <- 42
	flushed := false
	err := consume(ctx, events, firstDiscoveryBatch, discoveryBatch, func(items []int) error {
		if len(items) != 1 || items[0] != 42 {
			t.Fatal("bad timer flush")
		}
		flushed = true
		close(events)
		return nil
	})
	if err != nil || !flushed {
		t.Fatal("first item blocked behind next read", err)
	}
}

func TestLegacyPendingMigration(t *testing.T) {
	s, path, root := fresh(t)
	a := sample(0)
	replace(t, s, a)
	if err := s.db.Exec("DROP TABLE pending"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ro, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := ro.Inspect(a.Path); err != nil || v.Metadata == nil {
		t.Fatal("legacy read failed", err)
	}
	ro.Close()
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("read-only open modified index")
	}
	w, err := OpenLibrary(path, root)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if pending, err := w.HasPending(t.Context()); err != nil || pending {
		t.Fatal("legacy migration", err)
	}
}

func TestDirectoryDeltaKeepsPriorSnapshot(t *testing.T) {
	s, path, root := fresh(t)
	old, err := s.DirectoryStats(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	writePNGs(t, root, 100)
	_, _, err = Stream(t.Context(), path, root, StreamOptions{Progress: func(p Progress) error {
		s.ApplyProgress(p)
		counts, err := s.DirectoryStats(t.Context())
		if err != nil || counts[""].Images != p.Count || old[""].Total != 0 {
			t.Fatal("incorrect shared directory cache", err)
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
}

// Seed reusable analysis and distinct cache files without invoking a codec.
func writeIndexedVideos(t testing.TB, s *Store, root string, n int) []asset.Asset {
	t.Helper()
	if err := os.MkdirAll(s.ThumbnailDir(), 0700); err != nil {
		t.Fatal(err)
	}
	items := make([]asset.Asset, n)
	for i := range items {
		a := sample(i)
		a.Path = fmt.Sprintf("sample-%04d.mp4", i)
		a.Kind, a.Metadata, a.Thumbnail = asset.Video, nil, a.SHA256+".webp"
		if err := os.WriteFile(filepath.Join(s.ThumbnailDir(), a.Thumbnail), make([]byte, 32), 0600); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(root, a.Path)
		if err := os.WriteFile(file, []byte(fmt.Sprint(i)), 0600); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		a.Size, a.MTimeNS = info.Size(), info.ModTime().UnixNano()
		items[i] = a
	}
	replace(t, s, items...)
	return items
}

func TestStreamCachedPosters(t *testing.T) {
	s, db, root := fresh(t)
	const n = 2*discoveryBatch + 1 // multiple discovery and ReadDir batches
	items := writeIndexedVideos(t, s, root, n)
	cache := s.ThumbnailDir()
	path := func(i int) string { return filepath.Join(cache, items[i].Thumbnail) }
	// Stop at the work queue, before a synthetic video reaches a decoder.
	checkJobs := func(verify bool, want int) {
		t.Helper()
		stop := errors.New("queue observed")
		jobs := -1
		_, _, err := Stream(t.Context(), db, root, StreamOptions{
			Scan: scanner.Options{Verify: verify},
			Progress: func(p Progress) error {
				if p.Phase == Enriching {
					jobs = p.Total
					return stop
				}
				return nil
			},
		})
		if !errors.Is(err, stop) || jobs != want {
			t.Fatalf("expected %d jobs, got %d (%v)", want, jobs, err)
		}
	}
	checkJobs(false, 0)
	checkJobs(true, n)
	if err := os.Remove(path(n - 1)); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path(n-2), 19); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path(n - 3)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path(n-3), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path(n-4), 20); err != nil {
		t.Fatal(err)
	}
	index, err := s.discoveryIndex(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s.markPosters(ctx, index.videos)
	for _, v := range index.videos {
		if v.posterListed {
			t.Fatal("marked posters after cancellation")
		}
	}
	s.markPosters(t.Context(), index.videos)
	for i, a := range items {
		if index.videos[a.SHA256].posterListed != (i < n-3) {
			t.Fatalf("incorrect poster classification at %d", i)
		}
	}
	checkJobs(false, 3)
	// Unreferenced cache entries can exhaust the enumeration budget.
	// Any usable poster outside the listing must still be found by Lstat.
	for i := range n {
		if err := os.WriteFile(filepath.Join(cache, fmt.Sprintf("!orphan-%04d", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	checkJobs(false, 3)
	if err := os.Rename(cache, cache+".old"); err != nil {
		t.Fatal(err)
	}
	checkJobs(false, n)
}

func TestStreamPoster(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("optional local video tools unavailable")
		}
	}
	if encoders, err := exec.CommandContext(t.Context(), "ffmpeg", "-hide_banner", "-encoders").Output(); err != nil || !bytes.Contains(encoders, []byte("libwebp ")) {
		t.Skip("optional local WebP encoder unavailable")
	}
	s, db, root := fresh(t)
	cmd := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=blue:size=96x64:duration=0.3", "-c:v", "libvpx", "-threads", "1", filepath.Join(root, "clip.webm"))
	if err := cmd.Run(); err != nil {
		t.Skip("local VP8 encoder unavailable")
	}
	_, _, err := Stream(t.Context(), db, root, StreamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Inspect("clip.webm")
	if err != nil || a.Thumbnail == "" || !s.hasThumbnail(a.Asset) || a.PHash == "" {
		t.Fatal("missing poster or pHash", err, a.Warnings)
	}
}
