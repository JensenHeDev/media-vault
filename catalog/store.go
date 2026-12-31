// Package catalog stores one media root per local SQLite file. Store serializes
// access to one connection. Multiple processes can read the same catalog.
package catalog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"media-vault/asset"
	"media-vault/internal/sqlite"
)

type Store struct {
	mu   sync.Mutex
	db   *sqlite.DB
	path string

	// Protected by mu. Scan commits from other connections advance revision.
	directories       map[string]DirectoryCount
	directoryRevision int64
	directoryShared   bool
}

const schemaVersion = 1

var schema = []string{
	`CREATE TABLE library (id INTEGER PRIMARY KEY CHECK(id=1), schema_version INTEGER NOT NULL,
 root_id TEXT NOT NULL, asset_version INTEGER NOT NULL, revision INTEGER NOT NULL)`,
	`CREATE TABLE assets (id INTEGER PRIMARY KEY, path TEXT NOT NULL UNIQUE, size INTEGER NOT NULL CHECK(size>=0),
 mtime_ns INTEGER NOT NULL, sha256 TEXT NOT NULL CHECK(length(sha256)=64), kind TEXT NOT NULL CHECK(kind IN ('image','video')),
 width INTEGER NOT NULL, height INTEGER NOT NULL, dhash TEXT NOT NULL, phash TEXT NOT NULL,
 duration_ms INTEGER NOT NULL, fps REAL NOT NULL, thumbnail TEXT NOT NULL, warnings TEXT NOT NULL)`,
	`CREATE TABLE prompts (asset_id INTEGER PRIMARY KEY REFERENCES assets ON DELETE CASCADE, positive TEXT NOT NULL,
 negative TEXT NOT NULL, model TEXT NOT NULL, sampler TEXT NOT NULL, seed TEXT NOT NULL)`,
	`CREATE INDEX prompts_model ON prompts(model)`,
	`CREATE TABLE workflows (asset_id INTEGER PRIMARY KEY REFERENCES assets ON DELETE CASCADE, workflow TEXT NOT NULL, prompt_graph TEXT NOT NULL)`,
	`CREATE TABLE tags (asset_id INTEGER REFERENCES assets ON DELETE CASCADE, tag TEXT NOT NULL,
 PRIMARY KEY(asset_id,tag)) WITHOUT ROWID`,
	`CREATE INDEX tags_name ON tags(tag)`,
	`CREATE TABLE ratings (asset_id INTEGER PRIMARY KEY REFERENCES assets ON DELETE CASCADE, stars INTEGER NOT NULL CHECK(stars BETWEEN 1 AND 5))`,
	`CREATE VIRTUAL TABLE asset_fts USING fts5(path,positive,negative,model,sampler,workflow,graph,tags,tokenize='unicode61 remove_diacritics 2')`,
}

// Create initializes a new index outside the source or reopens a matching one.
// The database parent must already exist. No directory in the source is created.
func Create(path, root string) (*Store, error) {
	return openRoot(path, root, sqlite.Create)
}

// OpenLibrary opens an existing index for annotations and verifies the media
// root and storage boundaries before allowing the workspace to start.
func OpenLibrary(path, root string) (*Store, error) {
	return openRoot(path, root, sqlite.ReadWrite)
}

func openRoot(path, root string, mode sqlite.Mode) (*Store, error) {
	if root == "" {
		return nil, errors.New("missing media root")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("expected a real source directory")
	}
	name, err := localPath(path)
	if err != nil {
		return nil, err
	}
	if err := outside(name, info); err != nil {
		return nil, err
	}
	return connect(name, mode, asset.RootID(abs))
}

// OpenIndex checks the identity of a previously scanned catalog even if the
// removable drive is offline. It never opens or creates media or thumbnails.
func OpenIndex(path, root string) (*Store, error) {
	name, err := localPath(path)
	if err != nil {
		return nil, err
	}
	return connect(name, sqlite.ReadWrite, asset.RootID(root))
}

// Open never creates a file. Use writable only to edit annotations.
func Open(path string, writable bool) (*Store, error) {
	name, err := localPath(path)
	if err != nil {
		return nil, err
	}
	mode := sqlite.ReadOnly
	if writable {
		mode = sqlite.ReadWrite
	}
	return connect(name, mode, "")
}

func connect(path string, mode sqlite.Mode, rootID string) (*Store, error) {
	db, err := sqlite.Open(path, mode)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, path: path}
	err = s.transaction(context.Background(), mode == sqlite.Create, func() error {
		var tables int64
		if err := db.Query("SELECT count(*) FROM sqlite_master", func(r sqlite.Row) error { tables = r.Int64(0); return nil }); err != nil {
			return err
		}
		if tables == 0 && mode == sqlite.Create {
			for _, q := range schema {
				if err := db.Exec(q); err != nil {
					return err
				}
			}
			if err := db.Exec("INSERT INTO library VALUES(1,?,?,?,0)", int64(schemaVersion), rootID, int64(asset.Version)); err != nil {
				return err
			}
		}
		id, _, err := s.state()
		if err != nil {
			return fmt.Errorf("not a compatible media-vault index: %w", err)
		}
		if rootID != "" && id != rootID {
			return errors.New("index belongs to another root, choose a different -db")
		}
		return s.prepareInventory(mode)
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) state() (string, int64, error) {
	var id string
	var rev int64
	err := s.db.Query("SELECT root_id,revision,schema_version,asset_version FROM library WHERE id=1", func(r sqlite.Row) error {
		if r.Int64(2) != schemaVersion || r.Int64(3) != asset.Version {
			return errors.New("index version mismatch, rebuild with a new database path")
		}
		id, rev = r.Text(0), r.Int64(1)
		return nil
	})
	if err == nil && len(id) != 64 {
		err = errors.New("missing index identity")
	}
	return id, rev, err
}

func (s *Store) Close() error { s.mu.Lock(); defer s.mu.Unlock(); return s.db.Close() }

func (s *Store) transaction(ctx context.Context, write bool, fn func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	begin := "BEGIN"
	if write {
		begin = "BEGIN IMMEDIATE"
	}
	if err := s.db.Exec(begin); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			s.db.Exec("ROLLBACK")
		}
	}()
	if err := fn(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.db.Exec("COMMIT"); err != nil {
		return err
	}
	committed = true
	return nil
}
