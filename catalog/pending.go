package catalog

import (
	"context"
	"strings"

	"media-vault/asset"
	"media-vault/internal/sqlite"
	"media-vault/scanner"
)

// A pending row masks the old version without overwriting it. Its negative
// search ID cannot join to the old prompts, tags, workflows or ratings. A
// crash leaves a browsable queue, never a fabricated digest in assets.
const pendingSchema = `pending (
 id INTEGER PRIMARY KEY, path TEXT NOT NULL UNIQUE, size INTEGER NOT NULL,
 mtime_ns INTEGER NOT NULL, kind TEXT NOT NULL, original INTEGER UNIQUE)`

// Cover desktop sorting on both sides of the live inventory. Legacy
// indexes are upgraded on their next desktop scan, never on a read.
func (s *Store) indexSorts(ctx context.Context) error {
	return s.transaction(ctx, true, func() error {
		for _, table := range []string{"assets", "pending"} {
			keys := []struct{ name, expr string }{{"recent", "mtime_ns DESC"}, {"size", "size DESC"}, {"filename", basenameSQL}}
			if table == "assets" {
				keys = append(keys, struct{ name, expr string }{"duration", "(duration_ms=0),duration_ms"}, struct{ name, expr string }{"duration_desc", "duration_ms DESC"})
			}
			for _, key := range keys {
				if err := s.db.Exec("CREATE INDEX IF NOT EXISTS " + table + "_" + key.name + " ON " + table + "(" + key.expr + ",path)"); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (s *Store) prepareInventory(mode sqlite.Mode) error {
	var exists bool
	if err := s.db.Query("SELECT 1 FROM sqlite_master WHERE type='table' AND name='pending'", func(sqlite.Row) error {
		exists = true
		return nil
	}); err != nil {
		return err
	}
	if !exists {
		// A legacy read-only catalog must never be migrated on disk.
		create := "CREATE TABLE "
		if mode == sqlite.ReadOnly {
			create = "CREATE TEMP TABLE "
		}
		if err := s.db.Exec(create + pendingSchema); err != nil {
			return err
		}
	}
	return s.db.Exec(`CREATE TEMP VIEW inventory AS
 SELECT a.* FROM assets a WHERE NOT EXISTS (SELECT 1 FROM pending x WHERE x.original=a.id)
 UNION ALL SELECT -id,path,size,mtime_ns,'',kind,0,0,'','',0,0,'','[]' FROM pending`)
}

func inventoryQuery(sql string) string {
	return strings.Replace(sql, "FROM assets a", "FROM inventory a", 1)
}

func (s *Store) HasPending(ctx context.Context) (bool, error) {
	var found bool
	err := s.transaction(ctx, false, func() error {
		var err error
		found, err = s.hasPending()
		return err
	})
	return found, err
}

func (s *Store) hasPending() (bool, error) {
	var found bool
	err := s.db.Query("SELECT 1 FROM pending LIMIT 1", func(sqlite.Row) error { found = true; return nil })
	return found, err
}

func (s *Store) stage(e scanner.Entry) error {
	kind := asset.Image
	if scanner.IsVideo(e.Path) {
		kind = asset.Video
	}
	var id int64
	if err := s.db.Query(`INSERT INTO pending(path,size,mtime_ns,kind,original)
 VALUES(?,?,?,?,(SELECT id FROM assets WHERE path=?))
 ON CONFLICT(path) DO UPDATE SET size=excluded.size,mtime_ns=excluded.mtime_ns
 RETURNING id`, func(r sqlite.Row) error { id = r.Int64(0); return nil }, e.Path, e.Size, e.MTimeNS, string(kind), e.Path); err != nil {
		return err
	}
	return s.db.Exec("INSERT OR REPLACE INTO asset_fts(rowid,path) VALUES(?,?)", -id, tokenize(e.Path))
}

func (s *Store) unstage(path string) error {
	if err := s.db.Exec("DELETE FROM asset_fts WHERE rowid=-(SELECT id FROM pending WHERE path=?)", path); err != nil {
		return err
	}
	return s.db.Exec("DELETE FROM pending WHERE path=?", path)
}

func (s *Store) clearPending() error {
	if err := s.db.Exec("DELETE FROM asset_fts WHERE rowid<0"); err != nil {
		return err
	}
	return s.db.Exec("DELETE FROM pending")
}
