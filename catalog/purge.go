package catalog

import (
	"context"

	"media-vault/internal/sqlite"
)

// One durable intent per root. Keep the original trash table and its CHECK
// constraint intact, including on profiles created by the previous release.
// There is no recoverable snapshot for a direct erase.
const purgeSchema = `CREATE TABLE IF NOT EXISTS media_purge (
 slot INTEGER PRIMARY KEY CHECK(slot=1), id TEXT NOT NULL, path TEXT NOT NULL,
 size INTEGER NOT NULL, mtime_ns INTEGER NOT NULL, digest TEXT NOT NULL,
 identity TEXT NOT NULL, deleted_ms INTEGER NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('erase','purge')), parent TEXT NOT NULL)`

func (s *Store) purgeIntent() (TrashEntry, error) {
	var t TrashEntry
	exists := false
	err := s.db.Query("SELECT 1 FROM sqlite_master WHERE type='table' AND name='media_purge'", func(sqlite.Row) error { exists = true; return nil })
	if err != nil || !exists {
		return t, err
	}
	err = s.db.Query("SELECT id,path,size,mtime_ns,digest,identity,deleted_ms,state,parent FROM media_purge", func(r sqlite.Row) error {
		t = trashRow(r)
		t.Parent = r.Text(8)
		return nil
	})
	return t, err
}

func (s *Store) checkPurge(t TrashEntry) error {
	if t.ID == "" || t.Identity == "" || t.Parent == "" || len(t.SHA256) != 64 {
		return ErrReplaced
	}
	switch t.State {
	case "erase":
		id, v, err := s.inspect(t.Path)
		if err != nil {
			return err
		}
		if id <= 0 || v.Entry != t.Entry {
			return ErrReplaced
		}
	case "purge":
		old, _, err := s.trashByID(t.ID)
		if err != nil {
			return err
		}
		t.State, t.Parent = "stored", ""
		if old != t {
			return ErrReplaced
		}
	default:
		return ErrReplaced
	}
	return nil
}

func (s *Store) PreparePurge(ctx context.Context, t TrashEntry) error {
	return s.transaction(ctx, true, func() error {
		if err := s.db.Exec(trashSchema); err != nil {
			return err
		}
		if err := s.db.Exec(purgeSchema); err != nil {
			return err
		}
		if err := s.checkPurge(t); err != nil {
			return err
		}
		return s.db.Exec("INSERT INTO media_purge VALUES(1,?,?,?,?,?,?,?,?,?)", t.ID, t.Path, t.Size,
			t.MTimeNS, t.SHA256, t.Identity, t.DeletedMS, t.State, t.Parent)
	})
}

// Run all fallible SQL before unlink. A lost COMMIT leaves the intent in
// place. Recovery may reconcile the catalog but must never retry the unlink.
func (s *Store) ResolvePurge(ctx context.Context, t TrashEntry, removed bool, unlink func() error) (int, error) {
	var count int
	err := s.transaction(ctx, true, func() error {
		current, err := s.purgeIntent()
		if err != nil {
			return err
		}
		if current != t || t.ID == "" {
			return ErrReplaced
		}
		if removed {
			if err := s.checkPurge(t); err != nil {
				return err
			}
			if t.State == "erase" {
				if err := s.remove(t.Path); err != nil {
					return err
				}
				if err := s.db.Exec("UPDATE library SET revision=revision+1"); err != nil {
					return err
				}
				if err := s.db.Query("SELECT count(*) FROM inventory", func(r sqlite.Row) error { count = int(r.Int64(0)); return nil }); err != nil {
					return err
				}
			} else if err := s.db.Exec("DELETE FROM media_trash WHERE id=? AND state='stored'", t.ID); err != nil {
				return err
			}
		}
		if err := s.db.Exec("DELETE FROM media_purge WHERE slot=1"); err != nil {
			return err
		}
		if removed && unlink != nil {
			return unlink()
		}
		return nil
	})
	return count, err
}
