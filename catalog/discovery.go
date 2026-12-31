package catalog

import (
	"context"

	"media-vault/asset"
	"media-vault/internal/sqlite"
	"media-vault/scanner"
)

// Discovery only needs file identities and reusable video analysis. Build
// the lookup tables directly, without a second, library-sized Asset slice.
// Pending paths and the revision must describe the same SQLite snapshot.
type discoveryIndex struct {
	revision   int64
	known      map[string]scanner.Entry
	pending    map[string]bool
	videos     map[string]*cachedVideo
	retryVideo map[string]bool
}

func (s *Store) discoveryIndex(ctx context.Context, verify bool) (discoveryIndex, error) {
	index := discoveryIndex{
		pending: make(map[string]bool), videos: make(map[string]*cachedVideo), retryVideo: make(map[string]bool),
	}
	err := s.transaction(ctx, false, func() error {
		_, revision, err := s.state()
		if err != nil {
			return err
		}
		index.revision = revision
		if err := s.db.Query("SELECT count(*) FROM assets", func(r sqlite.Row) error {
			index.known = make(map[string]scanner.Entry, r.Int64(0))
			return nil
		}); err != nil {
			return err
		}
		// Ask SQLite for a flag instead of copying the kind string across
		// the native boundary on every row. Keep decodeAnalysis's offsets
		// and the deterministic path order for duplicate videos.
		const columns = fileFields + `,a.kind='video',a.phash` + analysisColumns
		err = s.db.Query("SELECT "+columns+" FROM assets a ORDER BY a.path", func(r sqlite.Row) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			e := fileEntry(r)
			index.known[e.Path] = e
			if r.Int64(5) == 0 {
				return nil
			}
			a := asset.Asset{Entry: e, Kind: asset.Video, PHash: r.Text(6)}
			if err := decodeAnalysis(r, &a); err != nil {
				return err
			}
			if !verify && a.PHash != "" && len(a.Warnings) == 0 && a.Thumbnail == a.SHA256+".webp" {
				index.videos[a.SHA256] = &cachedVideo{item: a}
			} else {
				index.retryVideo[a.Path] = true
			}
			return nil
		})
		if err != nil {
			return err
		}
		return s.db.Query("SELECT path FROM pending", func(r sqlite.Row) error {
			name := r.Text(0)
			index.pending[name] = true
			if _, ok := index.known[name]; !ok {
				index.known[name] = scanner.Entry{Path: name}
			}
			return ctx.Err()
		})
	})
	return index, err
}
