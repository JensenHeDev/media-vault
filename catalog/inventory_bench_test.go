//go:build windows && (amd64 || arm64)

package catalog

import (
	"fmt"
	"testing"

	"media-vault/asset"
	"media-vault/scanner"
)

// Include both live and complete rows so this exercises the same queries
// that serve the desktop between worker commits.
func BenchmarkStreamingGallery12000(b *testing.B) {
	s, _, _ := fresh(b)
	if err := s.indexSorts(b.Context()); err != nil {
		b.Fatal(err)
	}
	err := s.transaction(b.Context(), true, func() error {
		for i := range 12000 {
			a := sample(i)
			if i%2 == 0 {
				if err := s.put(a); err != nil {
					return err
				}
			} else if err := s.stage(scanner.Entry{Path: a.Path, Size: a.Size, MTimeNS: a.MTimeNS}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		f    Filter
	}{
		{"default", Filter{Limit: 48}}, {"recent", Filter{Limit: 48, Sort: "mtime"}}, {"filename", Filter{Limit: 48, Sort: "name"}}, {"search", Filter{Limit: 48, Query: "asset-00001"}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				rows, err := s.Gallery(b.Context(), tc.f)
				if err != nil || len(rows) == 0 {
					b.Fatal("missing rows", err)
				}
			}
		})
	}
}

func BenchmarkInventory12000(b *testing.B) {
	s, _, _ := fresh(b)
	items := make([]asset.Asset, 12000)
	for i := range items {
		a := sample(i)
		a.Path = fmt.Sprintf("group%02d/album%04d/%05d.png", i/1000, i/20, i)
		if i%10 == 0 {
			a.Kind = asset.Video
			a.Path = a.Path[:len(a.Path)-3] + "mp4"
			a.Metadata = nil
		}
		items[i] = a
	}
	replace(b, s, items...)
	base, err := s.Previous(b.Context())
	if err != nil {
		b.Fatal(err)
	}
	b.Run("full-baseline", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			previous, err := s.Previous(b.Context())
			if err != nil || len(previous.Snapshot.Assets) != len(items) {
				b.Fatal(err)
			}
		}
	})
	b.Run("desktop-baseline", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			index, err := s.discoveryIndex(b.Context(), false)
			if err != nil || len(index.known) != len(items) || len(index.retryVideo) != 1200 {
				b.Fatal("incomplete discovery index", err)
			}
		}
	})
	b.Run("directories-cold", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			s.directories = nil
			dirs, err := s.DirectoryStats(b.Context())
			if err != nil || len(dirs) != 613 || dirs[""].Videos != 1200 {
				b.Fatal(len(dirs), err)
			}
		}
	})
	b.Run("directories", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			dirs, err := s.DirectoryStats(b.Context())
			if err != nil || len(dirs) != 613 {
				b.Fatal(len(dirs), err)
			}
		}
	})
	next := base.Snapshot
	next.Assets = append([]asset.Asset(nil), next.Assets...)
	b.Run("unchanged", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := s.Replace(b.Context(), base, next); err != nil {
				b.Fatal(err)
			}
			base.revision++
		}
	})
}
