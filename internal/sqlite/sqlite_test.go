//go:build windows && (amd64 || arm64)

package sqlite

import (
	"errors"
	"testing"
)

func TestNativeBindings(t *testing.T) {
	db, err := Open(":memory:", Create)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	stop := errors.New("stop")
	const sql = "SELECT ?,?,typeof(?),?"
	for _, s := range []string{"", "雪 ' ?\x00x", "new"} {
		err = db.Query(sql, func(r Row) error {
			if r.Text(0) != s || r.Int64(1) != -1234567890123456789 || r.Text(2) != "text" || r.Text(3) != "18446744073709551615" {
				t.Fatal("bind mismatch")
			}
			return stop
		}, s, int64(-1234567890123456789), "", "18446744073709551615")
		if !errors.Is(err, stop) {
			t.Fatal(err)
		}
	}
	if db.Exec(sql) == nil || db.Exec("SELECT * FROM missing") == nil {
		t.Fatal("expected SQL errors")
	}
	if err := db.Close(); err != nil || db.Exec("SELECT 1") == nil {
		t.Fatal("close failed")
	}
}
