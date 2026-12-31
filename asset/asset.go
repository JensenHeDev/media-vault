// Package asset combines read-only file fingerprints with image analysis.
// A Snapshot is an exchange format for a single root, not a database.
package asset

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"media-vault/metadata"
	"media-vault/scanner"
)

// Bump when the snapshot schema or either perceptual hash algorithm changes.
const Version = 2

type Kind string

const (
	Image Kind = "image"
	Video Kind = "video"
)

// Asset hashes are fixed-width lowercase hex, so that zero is distinct from
// unavailable and clients do not lose precision converting them to numbers.
type Asset struct {
	scanner.Entry
	Kind       Kind               `json:"kind"`
	DurationMS int64              `json:"duration_ms,omitempty"`
	FPS        float64            `json:"fps,omitempty"`
	Thumbnail  string             `json:"thumbnail,omitempty"` // content-addressed WebP basename
	Width      int                `json:"width,omitempty"`
	Height     int                `json:"height,omitempty"`
	DHash      string             `json:"dhash,omitempty"`
	PHash      string             `json:"phash,omitempty"`
	Metadata   *metadata.Metadata `json:"metadata,omitempty"`
	Warnings   []string           `json:"warnings,omitempty"`
}

type Snapshot struct {
	Version  int               `json:"version"`
	RootID   string            `json:"root_id"`
	Assets   []Asset           `json:"assets"`
	Removed  []string          `json:"removed"`
	Retained []string          `json:"retained,omitempty"`
	Warnings []scanner.Warning `json:"warnings,omitempty"`
	Hashed   int               `json:"hashed"`
	Reused   int               `json:"reused"`
}

// RootID scopes a database or snapshot to the absolute, cleaned scan path.
func RootID(abs string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(abs))) }

// Scan accepts a previous snapshot produced locally for this directory.
// Verify bypasses both the stat shortcut and cached image analysis.
func Scan(ctx context.Context, root string, previous *Snapshot, opts scanner.Options) (Snapshot, error) {
	if root == "" {
		return Snapshot{}, errors.New("missing media root")
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return Snapshot{}, err
	}
	// Scope the cache to a path without embedding its absolute name in JSON.
	id := RootID(abs)
	known, cached, err := index(previous, id)
	if err != nil {
		return Snapshot{}, err
	}
	before, err := os.Lstat(abs)
	if err != nil {
		return Snapshot{}, err
	}
	result, err := scanner.Scan(ctx, abs, known, opts)
	if err != nil {
		return Snapshot{}, err
	}

	source, err := os.OpenRoot(abs)
	if err != nil {
		return Snapshot{}, err
	}
	defer source.Close()
	opened, err := source.Stat(".")
	if err != nil {
		return Snapshot{}, err
	}
	if !os.SameFile(before, opened) {
		return Snapshot{}, errors.New("media root changed during scan")
	}
	out := Snapshot{
		Version: Version, RootID: id, Hashed: result.Hashed, Reused: result.Reused,
		Assets:  make([]Asset, 0, len(result.Entries)+len(result.Retained)),
		Removed: result.Removed, Retained: result.Retained, Warnings: result.Warnings,
	}
	for _, entry := range result.Entries {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		item := Asset{Entry: entry, Kind: Image}
		switch old := cached[entry.Path]; {
		case scanner.IsVideo(entry.Path):
			item.Kind = Video
		case !opts.Verify && old != nil && old.SHA256 == entry.SHA256:
			item = *old
			item.Entry = entry // a timestamp-only change still updates the snapshot
		default:
			if err := item.analyze(ctx, source); err != nil {
				w, ok := scanner.AccessWarning(entry.Path, false, err)
				if !ok {
					return Snapshot{}, fmt.Errorf("analyze %q: %w", entry.Path, err)
				}
				out.Warnings = append(out.Warnings, w)
				if old != nil {
					out.Retained = append(out.Retained, entry.Path)
				}
				continue
			}
		}
		out.Assets = append(out.Assets, item)
	}
	if len(out.Retained) != 0 {
		// Only the exceptional path needs a second sort. Never analyze the
		// contents of a directory which could not be enumerated.
		slices.Sort(out.Retained)
		for _, name := range out.Retained {
			out.Assets = append(out.Assets, *cached[name])
		}
		slices.SortFunc(out.Assets, func(a, b Asset) int { return strings.Compare(a.Path, b.Path) })
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	return out, nil
}

func index(prev *Snapshot, id string) (map[string]scanner.Entry, map[string]*Asset, error) {
	if prev == nil {
		return nil, nil, nil
	}
	// Version 2 adds optional video fields. Version 1 image hashes remain valid.
	if (prev.Version != Version && prev.Version != 1) || prev.RootID != id {
		return nil, nil, errors.New("snapshot version or root differs, run without -previous")
	}
	known := make(map[string]scanner.Entry, len(prev.Assets))
	cached := make(map[string]*Asset, len(prev.Assets))
	for i := range prev.Assets {
		a := &prev.Assets[i]
		var digest [sha256.Size]byte
		if len(a.SHA256) != hex.EncodedLen(len(digest)) {
			return nil, nil, fmt.Errorf("invalid digest at index %d", i)
		}
		if _, err := hex.Decode(digest[:], []byte(a.SHA256)); err != nil || a.Size < 0 ||
			!fs.ValidPath(a.Path) || a.Path == "." || cached[a.Path] != nil ||
			(a.Kind != Image && a.Kind != Video) || scanner.IsVideo(a.Path) != (a.Kind == Video) {
			return nil, nil, fmt.Errorf("invalid or duplicate asset at index %d", i)
		}
		known[a.Path], cached[a.Path] = a.Entry, a
	}
	return known, cached, nil
}
