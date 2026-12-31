package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"media-vault/asset"
	"media-vault/internal/sqlite"
	"media-vault/metadata"
)

// Baseline is an immutable read snapshot. Revision checks prevent a slower scan
// from replacing a newer successful scan that completed in another process.
type Baseline struct {
	Snapshot asset.Snapshot
	revision int64
}

func (s *Store) Previous(ctx context.Context) (Baseline, error) {
	var b Baseline
	err := s.transaction(ctx, false, func() error {
		id, rev, err := s.state()
		if err != nil {
			return err
		}
		b.revision = rev
		b.Snapshot = asset.Snapshot{RootID: id, Version: asset.Version}
		if err := s.db.Query("SELECT count(*) FROM assets", func(r sqlite.Row) error {
			b.Snapshot.Assets = make([]asset.Asset, 0, r.Int64(0))
			return nil
		}); err != nil {
			return err
		}
		return s.db.Query(full+" ORDER BY a.path", func(r sqlite.Row) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			v, err := decode(r, true)
			if err != nil {
				return err
			}
			b.Snapshot.Assets = append(b.Snapshot.Assets, v.Asset)
			return nil
		})
	})
	return b, err
}

// Replace applies only the delta from a completed scan, in one transaction.
// Ratings and tags belong to a path + digest, never a replacement file.
func (s *Store) Replace(ctx context.Context, base Baseline, next asset.Snapshot) error {
	return s.transaction(ctx, true, func() error {
		id, rev, err := s.state()
		if err != nil {
			return err
		}
		if id != next.RootID || base.Snapshot.RootID != id || rev != base.revision || next.Version != asset.Version {
			return errors.New("stale or incompatible scan, rescan the original root")
		}
		// Previous and the incoming scan are both in binary path order.
		// Merge them in place without a second full-library lookup table.
		old := base.Snapshot.Assets
		removeFirst := func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := s.remove(old[0].Path); err != nil {
				return err
			}
			old = old[1:]
			return nil
		}
		for i := range next.Assets {
			a := &next.Assets[i]
			if err := ctx.Err(); err != nil {
				return err
			}
			if !fs.ValidPath(a.Path) || a.Path == "." || (i > 0 && next.Assets[i-1].Path >= a.Path) {
				return errors.New("invalid, unsorted or duplicate asset path")
			}
			for len(old) > 0 && old[0].Path < a.Path {
				if err := removeFirst(); err != nil {
					return err
				}
			}
			if len(old) > 0 && old[0].Path == a.Path {
				before := &old[0]
				old = old[1:]
				if sameAsset(before, a) {
					continue
				}
				if before.SHA256 != a.SHA256 {
					if err := s.remove(a.Path); err != nil {
						return err
					}
				}
			}
			if err := s.put(*a); err != nil {
				return err
			}
		}
		for len(old) > 0 {
			if err := removeFirst(); err != nil {
				return err
			}
		}
		if err := s.clearPending(); err != nil {
			return err
		}
		if err := s.saveReport(next); err != nil {
			return err
		}
		return s.db.Exec("UPDATE library SET revision=revision+1")
	})
}

func sameAsset(a, b *asset.Asset) bool {
	return a.Entry == b.Entry && a.Kind == b.Kind && a.DurationMS == b.DurationMS &&
		a.FPS == b.FPS && a.Thumbnail == b.Thumbnail && a.Width == b.Width &&
		a.Height == b.Height && a.DHash == b.DHash && a.PHash == b.PHash &&
		slices.Equal(a.Warnings, b.Warnings) &&
		(a.Metadata == b.Metadata || reflect.DeepEqual(a.Metadata, b.Metadata))
}

func (s *Store) remove(path string) error {
	if err := s.db.Exec("DELETE FROM asset_fts WHERE rowid=(SELECT id FROM assets WHERE path=?)", path); err != nil {
		return err
	}
	return s.db.Exec("DELETE FROM assets WHERE path=?", path)
}

const upsert = `INSERT INTO assets (path,size,mtime_ns,sha256,kind,width,height,dhash,phash,duration_ms,fps,thumbnail,warnings)
 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(path) DO UPDATE SET size=excluded.size,mtime_ns=excluded.mtime_ns,sha256=excluded.sha256,kind=excluded.kind,
 width=excluded.width,height=excluded.height,dhash=excluded.dhash,phash=excluded.phash,duration_ms=excluded.duration_ms,
 fps=excluded.fps,thumbnail=excluded.thumbnail,warnings=excluded.warnings RETURNING id`

func (s *Store) put(a asset.Asset) error {
	if math.IsNaN(a.FPS) || math.IsInf(a.FPS, 0) || a.FPS < 0 || a.DurationMS < 0 {
		return errors.New("invalid video properties")
	}
	warnings, err := json.Marshal(a.Warnings)
	if err != nil {
		return err
	}
	var id int64
	err = s.db.Query(upsert, func(r sqlite.Row) error { id = r.Int64(0); return nil }, a.Path, a.Size, a.MTimeNS, a.SHA256, string(a.Kind),
		int64(a.Width), int64(a.Height), a.DHash, a.PHash, a.DurationMS, strconv.FormatFloat(a.FPS, 'g', -1, 64), a.Thumbnail, string(warnings))
	if err != nil {
		return err
	}
	m := a.Metadata
	if m == nil {
		if err := s.db.Exec("DELETE FROM prompts WHERE asset_id=?", id); err != nil {
			return err
		}
	} else {
		seed := ""
		if m.Seed != nil {
			seed = strconv.FormatUint(*m.Seed, 10)
		}
		if err := s.db.Exec("INSERT OR REPLACE INTO prompts VALUES(?,?,?,?,?,?)", id, m.Prompt, m.NegativePrompt, m.Model, m.Sampler, seed); err != nil {
			return err
		}
	}
	if m != nil && (len(m.Workflow) > 0 || len(m.PromptGraph) > 0) {
		if (len(m.Workflow) > 0 && !json.Valid(m.Workflow)) || (len(m.PromptGraph) > 0 && !json.Valid(m.PromptGraph)) {
			return errors.New("invalid workflow or prompt graph JSON")
		}
		err = s.db.Exec("INSERT OR REPLACE INTO workflows VALUES(?,?,?)", id, string(m.Workflow), string(m.PromptGraph))
	} else {
		err = s.db.Exec("DELETE FROM workflows WHERE asset_id=?", id)
	}
	if err != nil {
		return err
	}
	return s.reindex(id, a)
}

func (s *Store) reindex(id int64, a asset.Asset) error {
	m := a.Metadata
	if m == nil {
		m = &metadata.Metadata{}
	}
	var tags string
	err := s.db.Query("SELECT group_concat(tag,' ') FROM tags WHERE asset_id=?", func(r sqlite.Row) error { tags = r.Text(0); return nil }, id)
	if err != nil {
		return err
	}
	return s.db.Exec("INSERT OR REPLACE INTO asset_fts(rowid,path,positive,negative,model,sampler,workflow,graph,tags) VALUES(?,?,?,?,?,?,?,?,?)",
		id, tokenize(a.Path), tokenize(m.Prompt), tokenize(m.NegativePrompt), tokenize(m.Model), tokenize(m.Sampler),
		tokenize(string(m.Workflow)), tokenize(string(m.PromptGraph)), tokenize(tags))
}

// Annotate replaces the specified fields and leaves nil fields alone. An empty
// slice clears all tags. A zero rating clears the rating.
func (s *Store) Annotate(ctx context.Context, path string, tags []string, rating *int) (Record, error) {
	return s.AnnotateVersion(ctx, path, "", tags, rating)
}

var ErrReplaced = errors.New("asset replaced since inspection")

// AnnotateVersion checks a nonempty expected digest inside the write
// transaction so a rescan cannot transfer an open editor to new content.
func (s *Store) AnnotateVersion(ctx context.Context, path, digest string, tags []string, rating *int) (Record, error) {
	return s.AnnotateIfCurrent(ctx, path, digest, tags, rating, nil)
}

type Annotation struct {
	Tags   []string `json:"tags"`
	Rating int      `json:"rating"`
}

var ErrAnnotationChanged = errors.New("annotation changed since inspection")

// AnnotateIfCurrent compares the editor's starting values inside the same
// transaction as the update. Legacy clients may omit the comparison.
func (s *Store) AnnotateIfCurrent(ctx context.Context, path, digest string, tags []string, rating *int, base *Annotation) (Record, error) {
	var v Record
	if rating != nil && (*rating < 0 || *rating > 5) {
		return v, errors.New("rating must be 0..5")
	}
	if tags != nil {
		if len(tags) > 128 {
			return v, errors.New("too many tags")
		}
		tags = slices.Clone(tags)
		for i, t := range tags {
			t = strings.TrimSpace(t)
			if t == "" || len(t) > 256 || strings.IndexFunc(t, unicode.IsControl) >= 0 {
				return v, errors.New("invalid tag")
			}
			tags[i] = t
		}
		slices.Sort(tags)
		tags = slices.Compact(tags)
	}
	err := s.transaction(ctx, true, func() error {
		id, before, err := s.inspect(path)
		if err != nil {
			return err
		}
		if id < 0 || (digest != "" && before.SHA256 != digest) {
			return ErrReplaced
		}
		if base != nil && (before.Rating != base.Rating || !slices.Equal(before.Tags, base.Tags)) {
			return ErrAnnotationChanged
		}
		if tags != nil {
			if err := s.db.Exec("DELETE FROM tags WHERE asset_id=?", id); err != nil {
				return err
			}
			for _, tag := range tags {
				if err := s.db.Exec("INSERT INTO tags VALUES(?,?)", id, tag); err != nil {
					return err
				}
			}
			if err := s.reindex(id, before.Asset); err != nil {
				return err
			}
		}
		if rating != nil {
			if *rating == 0 {
				err = s.db.Exec("DELETE FROM ratings WHERE asset_id=?", id)
			} else {
				err = s.db.Exec("INSERT OR REPLACE INTO ratings VALUES(?,?)", id, int64(*rating))
			}
			if err != nil {
				return err
			}
		}
		_, v, err = s.inspect(path)
		return err
	})
	return v, err
}
