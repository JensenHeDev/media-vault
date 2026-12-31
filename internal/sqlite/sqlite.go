// Package sqlite is the small, single-connection subset of SQLite used by the
// catalog. The owner serializes calls. Statements are cached until Close.
package sqlite

import (
	"errors"
	"fmt"
	"sync"
)

type DB struct {
	handle     uintptr
	statements map[string]uintptr
}

// A Row is valid only during its Query callback. Text copies the column.
type Row uintptr

type Mode int

const (
	ReadOnly  Mode = 1
	ReadWrite Mode = 2
	Create    Mode = 2 | 4
)

var probe = sync.OnceValue(func() error {
	db, err := open(":memory:", Create)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := db.Exec("CREATE VIRTUAL TABLE probe USING fts5(body)"); err != nil {
		return err
	}
	if err := db.Exec("INSERT INTO probe VALUES(?)", "local test"); err != nil {
		return err
	}
	found := false
	err = db.Query("SELECT body FROM probe WHERE probe MATCH ?", func(r Row) error { found = r.Text(0) == "local test"; return nil }, "test")
	if err == nil && !found {
		return errors.New("FTS5 MATCH self-test failed")
	}
	return err
})

// Open checks FTS5 on a disposable in-memory connection before touching a file.
func Open(path string, mode Mode) (*DB, error) {
	if err := probe(); err != nil {
		return nil, fmt.Errorf("SQLite FTS5 unavailable (use Windows 64-bit with winsqlite3 or scan without -db): %w", err)
	}
	db, err := open(path, mode)
	if err != nil {
		return nil, err
	}
	for _, q := range []string{"PRAGMA foreign_keys=ON", "PRAGMA temp_store=MEMORY", "PRAGMA trusted_schema=OFF"} {
		if err := db.Exec(q); err != nil {
			db.Close()
			return nil, err
		}
	}
	return db, nil
}

func (db *DB) Exec(sql string, args ...any) error { return db.Query(sql, nil, args...) }
