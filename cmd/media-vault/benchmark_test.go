//go:build windows && (amd64 || arm64)

package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"path/filepath"
	"testing"

	"media-vault/asset"
	"media-vault/catalog"
	"media-vault/metadata"
	"media-vault/scanner"
)

// Include argument parsing, opening the existing DB, fetching results, encoding
// JSON and closing the DB. Fixture creation and OS process startup are excluded.
func BenchmarkCLI12000(b *testing.B) {
	db := filepath.Join(b.TempDir(), "synthetic.db")
	s, err := catalog.Create(db, b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { s.Close() })
	base, err := s.Previous(b.Context())
	if err != nil {
		b.Fatal(err)
	}
	next := base.Snapshot
	for i := range 12000 {
		path := fmt.Sprintf("synthetic/%05d.png", i)
		next.Assets = append(next.Assets, asset.Asset{Kind: asset.Image,
			Entry:    scanner.Entry{Path: path, Size: 1234, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(path)))},
			Metadata: &metadata.Metadata{Prompt: fmt.Sprintf("海边日落 group%03d", i%120)},
		})
	}
	if err := s.Replace(b.Context(), base, next); err != nil {
		b.Fatal(err)
	}
	if err := s.Close(); err != nil {
		b.Fatal(err)
	}
	for _, args := range [][]string{
		{"search", "-db", db, "-limit", "20", "group042", "日落"},
		{"inspect", "-db", db, "synthetic/09876.png"},
	} {
		b.Run(args[0], func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := run(b.Context(), args, io.Discard, io.Discard); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
