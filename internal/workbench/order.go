package workbench

import (
	"context"
	"path"
	"strings"

	"media-vault/catalog"
)

// Merge bounded, ordered pages. Never load every record to sort the
// combined library. Equal keys keep root order, then SQLite path order.
func sortedGallery(ctx context.Context, list []source, f catalog.Filter) ([]catalog.Record, error) {
	type cursor struct {
		rows   []catalog.Record
		offset int
		done   bool
	}
	cursors := make([]cursor, len(list))
	skip, limit := f.Offset, f.Limit
	f.Limit = min(128, skip+limit)
	out := make([]catalog.Record, 0, limit)
	for len(out) < limit {
		best := -1
		for i, s := range list {
			c := &cursors[i]
			if len(c.rows) == 0 && !c.done {
				f.Offset = c.offset
				rows, err := s.store.Gallery(ctx, f)
				if err != nil {
					return nil, err
				}
				c.rows, c.done = rows, len(rows) < f.Limit
				c.offset += len(rows)
			}
			if len(c.rows) > 0 && (best < 0 || earlier(c.rows[0], cursors[best].rows[0], f.Sort)) {
				best = i
			}
		}
		if best < 0 {
			break
		}
		c := &cursors[best]
		v := c.rows[0]
		c.rows = c.rows[1:]
		if skip > 0 {
			skip--
			continue
		}
		v.Path = list[best].prefix + v.Path
		out = append(out, v)
	}
	return out, nil
}

func earlier(a, b catalog.Record, order string) bool {
	switch order {
	case "size":
		return a.Size > b.Size
	case "mtime":
		return a.MTimeNS > b.MTimeNS
	case "duration_asc":
		return a.DurationMS > 0 && (b.DurationMS == 0 || a.DurationMS < b.DurationMS)
	case "duration_desc":
		return a.DurationMS > b.DurationMS
	default:
		// SQLite NOCASE folds only ASCII.
		fold := func(c rune) rune {
			if c >= 'A' && c <= 'Z' {
				return c + 'a' - 'A'
			}
			return c
		}
		return strings.Map(fold, path.Base(a.Path)) < strings.Map(fold, path.Base(b.Path))
	}
}
