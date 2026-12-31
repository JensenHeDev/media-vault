//go:build windows && (amd64 || arm64)

package catalog

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The first zero-progress callback follows index setup and baseline loading.
// On an unchanged image library the next callback requires file checks but
// no writes. Keep the full scan in the loop to catch throughput regressions.
func BenchmarkStreamStartup(b *testing.B) {
	_, db, root := fresh(b)
	const n = 800
	writePNGs(b, root, n)
	if count, _, err := Sync(b.Context(), db, root); err != nil || count != n {
		b.Fatal(count, err)
	}
	benchmarkUnchangedStream(b, db, root, n)
}

// Keep the item count fixed while isolating parent directory traversal and
// poster checks. Synthetic indexed rows avoid calling external video tools.
func BenchmarkStreamRescan(b *testing.B) {
	const n = 800
	b.Run("nested-images", func(b *testing.B) {
		_, db, root := fresh(b)
		for i := range 8 {
			dir := filepath.Join(root, fmt.Sprintf("group-%02d/set-%02d", i/4, i))
			if err := os.MkdirAll(dir, 0700); err != nil {
				b.Fatal(err)
			}
			writePNGs(b, dir, n/8)
		}
		if count, _, err := Sync(b.Context(), db, root); err != nil || count != n {
			b.Fatal(count, err)
		}
		benchmarkUnchangedStream(b, db, root, n)
	})
	b.Run("flat-videos", func(b *testing.B) {
		s, db, root := fresh(b)
		writeIndexedVideos(b, s, root, n)
		if count, _, err := Sync(b.Context(), db, root); err != nil || count != n {
			b.Fatal(count, err)
		}
		benchmarkUnchangedStream(b, db, root, n)
	})
}

func benchmarkUnchangedStream(b *testing.B, db, root string, n int) {
	var setup, checks, first, atLeast96 time.Duration
	b.ReportAllocs()
	for b.Loop() {
		start := time.Now()
		var ready, published, checkpoint time.Time
		count, report, err := Stream(b.Context(), db, root, StreamOptions{Progress: func(p Progress) error {
			if p.Phase == Discovering && p.Discovered == 0 {
				ready = time.Now()
			} else if p.Discovered > 0 && published.IsZero() {
				published = time.Now()
			}
			// The second normal publication covers 128 entries. Include this
			// checkpoint so a smaller first batch cannot hide slower work.
			if p.Discovered >= 96 && checkpoint.IsZero() {
				checkpoint = time.Now()
			}
			if p.Changed || p.Total > 0 || (p.Phase == Enriching && p.Discovered != n) {
				return errors.New("unexpected work on unchanged library")
			}
			return nil
		}})
		if err != nil || count != n || report != nil || ready.IsZero() || published.Before(ready) || checkpoint.Before(published) {
			b.Fatal(count, err)
		}
		setup += ready.Sub(start)
		checks += published.Sub(ready)
		first += published.Sub(start)
		atLeast96 += checkpoint.Sub(start)
	}
	b.ReportMetric(float64(setup.Microseconds())/float64(b.N), "us/index")
	b.ReportMetric(float64(checks.Microseconds())/float64(b.N), "us/checks")
	b.ReportMetric(float64(atLeast96.Microseconds())/float64(b.N), "us/min96")
	b.ReportMetric(float64(first.Microseconds())/float64(b.N), "us/first")
}
