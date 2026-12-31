package catalog

import (
	"context"
	"maps"
	"strings"

	"media-vault/asset"
	"media-vault/internal/sqlite"
	"media-vault/scanner"
)

// Facets describes the entire library, independent of the current search page.
type Facets struct {
	Images int64    `json:"images"`
	Videos int64    `json:"videos"`
	Models []string `json:"models"`
	Tags   []string `json:"tags"`
}

func (s *Store) Facets(ctx context.Context) (Facets, error) {
	f := Facets{Tags: []string{}, Models: []string{}}
	err := s.transaction(ctx, false, func() error {
		_, rev, err := s.state()
		if err != nil {
			return err
		}
		if total, ok := s.directories[""]; ok && rev == s.directoryRevision {
			f.Images, f.Videos = int64(total.Images), int64(total.Videos)
		} else if err := s.db.Query("SELECT count(*),sum(kind='video') FROM inventory", func(r sqlite.Row) error {
			f.Videos = r.Int64(1)
			f.Images = r.Int64(0) - f.Videos
			return nil
		}); err != nil {
			return err
		}
		if err := s.db.Query("SELECT DISTINCT model FROM prompts WHERE asset_id NOT IN (SELECT original FROM pending WHERE original IS NOT NULL) AND model<>'' ORDER BY model", func(r sqlite.Row) error {
			f.Models = append(f.Models, r.Text(0))
			return ctx.Err()
		}); err != nil {
			return err
		}
		return s.db.Query("SELECT DISTINCT tag FROM tags WHERE asset_id NOT IN (SELECT original FROM pending WHERE original IS NOT NULL) ORDER BY tag", func(r sqlite.Row) error {
			f.Tags = append(f.Tags, r.Text(0))
			return ctx.Err()
		})
	})
	return f, err
}

// DirectoryCount includes media in all descendants. The empty path is the root.
type DirectoryCount struct {
	Total  int `json:"total"`
	Images int `json:"images"`
	Videos int `json:"videos"`
}

func countPath(counts map[string]DirectoryCount, name string, video bool) {
	for {
		i := strings.LastIndexByte(name, '/')
		name = name[:max(i, 0)]
		c := counts[name]
		c.Total++
		if video {
			c.Videos++
		} else {
			c.Images++
		}
		counts[name] = c
		if i < 0 {
			return
		}
	}
}

// ApplyProgress advances the desktop reader's cache after a commit on its
// separate writer. Never mutate a map held by an HTTP response. Gaps or
// removals fall back to one fresh aggregation on the next tree request.
func (s *Store) ApplyProgress(p Progress) {
	if !p.Changed && p.Phase != Enriching {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.directories == nil || p.revision != s.directoryRevision+1 {
		return
	}
	if p.TreeChanged && len(p.added) == 0 {
		return
	}
	if len(p.added) > 0 && s.directoryShared {
		s.directories = maps.Clone(s.directories)
		s.directoryShared = false
	}
	for _, name := range p.added {
		countPath(s.directories, name, scanner.IsVideo(name))
	}
	if len(s.directories) > 16384 {
		s.directories = nil
	}
	s.directoryRevision = p.revision
}

// DirectoryStats returns a read-only snapshot, valid after subsequent scans.
// Read the revision and paths in one transaction, even for an offline source.
func (s *Store) DirectoryStats(ctx context.Context) (map[string]DirectoryCount, error) {
	var counts map[string]DirectoryCount
	err := s.transaction(ctx, false, func() error {
		_, revision, err := s.state()
		if err != nil {
			return err
		}
		if s.directories != nil && revision == s.directoryRevision {
			counts = s.directories
			s.directoryShared = true
			return nil
		}
		counts = map[string]DirectoryCount{"": {}}
		err = s.db.Query("SELECT path, kind='video' FROM inventory", func(r sqlite.Row) error {
			countPath(counts, r.Text(0), r.Int64(1) != 0)
			return ctx.Err()
		})
		if err != nil {
			return err
		}
		// Bound idle memory for libraries with a directory per file.
		s.directories = nil
		if len(counts) <= 16384 {
			s.directories, s.directoryRevision, s.directoryShared = counts, revision, true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return counts, nil
}

// Directories preserves the original totals-only API.
func (s *Store) Directories(ctx context.Context) (map[string]int, error) {
	stats, err := s.DirectoryStats(ctx)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int, len(stats))
	for path, c := range stats {
		counts[path] = c.Total
	}
	return counts, nil
}

// Revision advances on a committed scan. Annotation edits do not change
// fingerprints and do not invalidate a duplicate report.
func (s *Store) Revision() (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, rev, err := s.state()
	return rev, err
}

// Gallery returns only tile fields. Search and Gallery share ranking, filters
// and pagination, while prompts, graphs and tags stay out of the tile query.
func (s *Store) Gallery(ctx context.Context, f Filter) ([]Record, error) {
	return s.search(ctx, f, true, nil)
}

// GalleryPage returns the part of a combined page in this catalog and how
// many matching records must still be skipped in the following catalogs.
func (s *Store) GalleryPage(ctx context.Context, f Filter) ([]Record, int, error) {
	var skip int
	rows, err := s.search(ctx, f, true, &skip)
	return rows, skip, err
}

// Media looks up a single indexed path without loading prompts or graphs.
func (s *Store) Media(path string) (asset.Asset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var a asset.Asset
	err := s.db.Query("SELECT "+fields+",a.thumbnail FROM inventory a WHERE a.path=?", func(r sqlite.Row) error {
		a = fingerprint(r)
		a.Thumbnail = r.Text(7)
		return nil
	}, path)
	if err == nil && a.Path == "" {
		err = ErrNotFound
	}
	return a, err
}
