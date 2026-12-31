package catalog

import (
	"context"
	"encoding/json"
	"errors"

	"media-vault/internal/sqlite"
	"media-vault/scanner"
)

// ErrRestoreConflict also covers pending or stale inventory occupants.
var ErrRestoreConflict = errors.New("restore destination already indexed")

// The desktop keeps one durable intent across an atomic filesystem rename.
// Neither a scan nor a read-only CLI session has to migrate an old index.
const trashSchema = `CREATE TABLE IF NOT EXISTS media_trash (
 id TEXT PRIMARY KEY, path TEXT NOT NULL, size INTEGER NOT NULL, mtime_ns INTEGER NOT NULL,
 digest TEXT NOT NULL, identity TEXT NOT NULL, deleted_ms INTEGER NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('deleting','stored','restoring')), snapshot TEXT NOT NULL)`

type TrashEntry struct {
	scanner.Entry
	ID, Identity, Parent string
	DeletedMS            int64
	State                string
}

const trashFields = "SELECT id,path,size,mtime_ns,digest,identity,deleted_ms,state FROM media_trash"

func trashRow(r sqlite.Row) TrashEntry {
	return TrashEntry{ID: r.Text(0), Entry: fileEntry(r), Identity: r.Text(5), DeletedMS: r.Int64(6), State: r.Text(7)}
}

func (s *Store) hasTrash() (bool, error) {
	exists := false
	err := s.db.Query("SELECT 1 FROM sqlite_master WHERE type='table' AND name='media_trash'", func(sqlite.Row) error { exists = true; return nil })
	return exists, err
}

// StoredItem resolves an opaque ID in its own catalog without reading every
// snapshot or accepting a restore destination from the client.
func (s *Store) StoredItem(ctx context.Context, id string) (TrashEntry, error) {
	var t TrashEntry
	err := s.transaction(ctx, false, func() error {
		exists, err := s.hasTrash()
		if err != nil || !exists {
			return err
		}
		return s.db.Query(trashFields+" WHERE id=? AND state='stored'", func(r sqlite.Row) error {
			t = trashRow(r)
			return nil
		}, id)
	})
	if err == nil && t.ID == "" {
		err = ErrNotFound
	}
	return t, err
}

// Trash lists lightweight summaries only. Recovery must run even when startup
// scans are disabled, but never loads the graphs of completed moves.
func (s *Store) Trash(ctx context.Context, pending bool) ([]TrashEntry, error) {
	var out []TrashEntry
	err := s.transaction(ctx, false, func() error {
		exists, err := s.hasTrash()
		if err != nil || !exists {
			return err
		}
		q := trashFields + " WHERE state='stored'"
		if pending {
			q = trashFields + " WHERE state!='stored'"
		}
		intent, err := s.purgeIntent()
		if err != nil {
			return err
		}
		if pending && intent.ID != "" {
			out = append(out, intent)
		}
		return s.db.Query(q, func(r sqlite.Row) error {
			if intent.ID == "" || r.Text(0) != intent.ID {
				out = append(out, trashRow(r))
			}
			return ctx.Err()
		})
	})
	return out, err
}

// StoredDetails decodes only the small fields needed by the viewer, on
// demand. Old snapshots can contain large workflow and prompt graphs.
func (s *Store) StoredDetails(ctx context.Context, t TrashEntry) (Record, error) {
	var fields struct {
		Width, Height, Rating int
		Duration              int64 `json:"duration_ms"`
		Tags                  []string
	}
	err := s.transaction(ctx, false, func() error {
		found, body, err := s.trashByID(t.ID)
		if err != nil {
			return err
		}
		if found != t || found.State != "stored" {
			return ErrNotFound
		}
		return json.Unmarshal([]byte(body), &fields)
	})
	var rec Record
	rec.Width, rec.Height, rec.DurationMS = fields.Width, fields.Height, fields.Duration
	rec.Tags, rec.Rating = fields.Tags, fields.Rating
	return rec, err
}

// Keep the original workflow bytes, including whitespace and large numbers.
// json.RawMessage itself would be compacted when encoding the snapshot.
type trashSnapshot struct {
	Record
	Workflow, Graph []byte
}

func (s *Store) PrepareMove(ctx context.Context, t TrashEntry) error {
	return s.transaction(ctx, true, func() error {
		if err := s.db.Exec(trashSchema); err != nil {
			return err
		}
		if err := s.db.Exec("CREATE INDEX IF NOT EXISTS media_trash_pending ON media_trash(state) WHERE state!='stored'"); err != nil {
			return err
		}
		if t.State == "restoring" {
			old, _, err := s.trashByID(t.ID)
			if err != nil {
				return err
			}
			if old.State != "stored" {
				return ErrReplaced
			}
			old.State = "restoring"
			if old != t {
				return ErrReplaced
			}
			if _, _, err := s.inspect(t.Path); !errors.Is(err, ErrNotFound) {
				if err != nil {
					return err
				}
				return ErrRestoreConflict
			}
			return s.db.Exec("UPDATE media_trash SET state='restoring' WHERE id=? AND state='stored'", t.ID)
		}
		id, v, err := s.inspect(t.Path)
		if err != nil {
			return err
		}
		if id <= 0 || t.State != "deleting" || v.Entry != t.Entry || len(t.SHA256) != 64 {
			return ErrReplaced
		}
		snapshot := trashSnapshot{Record: v}
		if m := v.Metadata; m != nil {
			snapshot.Workflow, snapshot.Graph = m.Workflow, m.PromptGraph
			m.Workflow, m.PromptGraph = nil, nil
		}
		data, err := json.Marshal(snapshot)
		if err != nil {
			return err
		}
		return s.db.Exec("INSERT INTO media_trash VALUES(?,?,?,?,?,?,?,?,?)", t.ID, t.Path, t.Size, t.MTimeNS, t.SHA256, t.Identity, t.DeletedMS, t.State, string(data))
	})
}

func (s *Store) trashByID(id string) (TrashEntry, string, error) {
	var t TrashEntry
	var body string
	err := s.db.Query("SELECT id,path,size,mtime_ns,digest,identity,deleted_ms,state,snapshot FROM media_trash WHERE id=?", func(r sqlite.Row) error {
		t, body = trashRow(r), r.Text(8)
		return nil
	}, id)
	if err == nil && t.ID == "" {
		err = ErrNotFound
	}
	return t, body, err
}

// ResolveMove publishes inventory, FTS, annotations and revision together.
// Run the handle rename last, after all fallible SQL except COMMIT. The
// previous transaction's intent survives a crash on either side of rename.
func (s *Store) ResolveMove(ctx context.Context, t TrashEntry, moved bool, rename func() error) (int, error) {
	var count int
	err := s.transaction(ctx, true, func() error {
		current, body, err := s.trashByID(t.ID)
		if err != nil {
			return err
		}
		if current != t || (t.State != "deleting" && t.State != "restoring") {
			return ErrReplaced
		}
		restoring := t.State == "restoring"
		if moved {
			id, existing, err := s.inspect(t.Path)
			if restoring {
				if err == nil {
					return ErrRestoreConflict
				}
				if !errors.Is(err, ErrNotFound) {
					return err
				}
				var saved trashSnapshot
				if err := json.Unmarshal([]byte(body), &saved); err != nil {
					return err
				}
				if saved.Entry != t.Entry {
					return ErrReplaced
				}
				if m := saved.Metadata; m != nil {
					m.Workflow, m.PromptGraph = saved.Workflow, saved.Graph
				}
				if err := s.restoreRecord(saved.Record); err != nil {
					return err
				}
			} else {
				if err != nil {
					return err
				}
				if id <= 0 || existing.Entry != t.Entry {
					return ErrReplaced
				}
				if err := s.remove(t.Path); err != nil {
					return err
				}
			}
			if err := s.db.Exec("UPDATE library SET revision=revision+1"); err != nil {
				return err
			}
			if err := s.db.Query("SELECT count(*) FROM inventory", func(r sqlite.Row) error { count = int(r.Int64(0)); return nil }); err != nil {
				return err
			}
		}
		// Successful restore and cancelled delete both leave the file
		// at its original name. The opposite outcomes keep the snapshot.
		if moved == restoring {
			err = s.db.Exec("DELETE FROM media_trash WHERE id=?", t.ID)
		} else {
			err = s.db.Exec("UPDATE media_trash SET state='stored' WHERE id=?", t.ID)
		}
		if err == nil && moved && rename != nil {
			err = rename()
		}
		return err
	})
	return count, err
}

func (s *Store) restoreRecord(v Record) error {
	if err := s.put(v.Asset); err != nil {
		return err
	}
	id, _, err := s.inspect(v.Path)
	if err != nil {
		return err
	}
	if v.Rating > 0 {
		if err := s.db.Exec("INSERT INTO ratings VALUES(?,?)", id, int64(v.Rating)); err != nil {
			return err
		}
	}
	for _, tag := range v.Tags {
		if err := s.db.Exec("INSERT INTO tags VALUES(?,?)", id, tag); err != nil {
			return err
		}
	}
	if len(v.Tags) > 0 {
		return s.reindex(id, v.Asset)
	}
	return nil
}
