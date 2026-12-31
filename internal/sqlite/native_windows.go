//go:build windows && (amd64 || arm64)

package sqlite

import (
	"errors"
	"fmt"
	"path/filepath"
	"syscall"
	"unsafe"
)

// Bind only on 64-bit Windows, where int64 and pointer parameters each use
// one ABI slot. All SQLite buffers passed from Go are copied by SQLite.
var (
	kernel     = syscall.NewLazyDLL("kernel32.dll")
	copyMemory = kernel.NewProc("RtlMoveMemory")
	strlen     = kernel.NewProc("lstrlenA")
	api        = make(map[string]*syscall.Proc)
)

func loadAPI() error {
	var dir [32768]uint16
	n, _, err := kernel.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&dir[0])), uintptr(len(dir)))
	if n == 0 || n >= uintptr(len(dir)) {
		return fmt.Errorf("system directory: %w", err)
	}
	lib, e := syscall.LoadDLL(filepath.Join(syscall.UTF16ToString(dir[:n]), "winsqlite3.dll"))
	if e != nil {
		return e
	}
	version, err := lib.FindProc("sqlite3_libversion_number")
	if err != nil {
		return err
	}
	if n, _, _ := version.Call(); n < 3035000 {
		return errors.New("winsqlite3 requires SQLite 3.35 or newer for RETURNING")
	}
	for _, name := range []string{"open_v2", "close", "busy_timeout", "errmsg", "prepare_v2", "bind_parameter_count",
		"bind_text", "bind_int64", "step", "column_text", "column_bytes", "column_int64", "reset", "clear_bindings", "finalize"} {
		p, err := lib.FindProc("sqlite3_" + name)
		if err != nil {
			return err
		}
		api[name] = p
	}
	return nil
}

func open(path string, mode Mode) (*DB, error) {
	// The first call is inside the process-wide sync.Once probe.
	if len(api) == 0 {
		if err := loadAPI(); err != nil {
			return nil, err
		}
	}
	name, err := syscall.BytePtrFromString(path)
	if err != nil {
		return nil, err
	}
	db := &DB{statements: make(map[string]uintptr)}
	rc, _, _ := api["open_v2"].Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&db.handle)), uintptr(mode), 0)
	if rc == 0 {
		rc, _, _ = api["busy_timeout"].Call(db.handle, 3000)
	}
	if rc != 0 {
		err := db.failure(rc)
		db.Close()
		return nil, err
	}
	return db, nil
}

func (db *DB) Close() error {
	if db.handle == 0 {
		return nil
	}
	for _, stmt := range db.statements {
		api["finalize"].Call(stmt)
	}
	rc, _, _ := api["close"].Call(db.handle)
	if rc != 0 {
		return db.failure(rc)
	}
	db.handle = 0
	db.statements = nil
	return nil
}

// Copy native bytes before the next step/reset. No Go pointers escape to C.
func textCopy(ptr, n uintptr) string {
	if ptr == 0 || n == 0 {
		return ""
	}
	b := make([]byte, n)
	copyMemory.Call(uintptr(unsafe.Pointer(&b[0])), ptr, n)
	return string(b)
}
func (db *DB) failure(rc uintptr) error {
	if db.handle == 0 {
		return fmt.Errorf("SQLite error %d opening database", rc)
	}
	ptr, _, _ := api["errmsg"].Call(db.handle)
	n, _, _ := strlen.Call(ptr)
	return fmt.Errorf("SQLite error %d: %s", rc, textCopy(ptr, n))
}
func (r Row) Text(col int) string {
	p, _, _ := api["column_text"].Call(uintptr(r), uintptr(col))
	n, _, _ := api["column_bytes"].Call(uintptr(r), uintptr(col))
	return textCopy(p, n)
}
func (r Row) Int64(col int) int64 {
	n, _, _ := api["column_int64"].Call(uintptr(r), uintptr(col))
	return int64(n)
}

func (db *DB) Query(sql string, visit func(Row) error, args ...any) error {
	if db.handle == 0 {
		return errors.New("SQLite connection closed")
	}
	stmt := db.statements[sql]
	if stmt == 0 {
		s, err := syscall.BytePtrFromString(sql)
		if err != nil {
			return err
		}
		rc, _, _ := api["prepare_v2"].Call(db.handle, uintptr(unsafe.Pointer(s)), uintptr(len(sql)), uintptr(unsafe.Pointer(&stmt)), 0)
		if rc != 0 {
			return db.failure(rc)
		}
		if stmt == 0 {
			return errors.New("empty SQL statement")
		}
		db.statements[sql] = stmt
	}
	defer api["clear_bindings"].Call(stmt)
	defer api["reset"].Call(stmt)
	n, _, _ := api["bind_parameter_count"].Call(stmt)
	if int(n) != len(args) {
		return fmt.Errorf("expected %d SQL parameters, got %d", n, len(args))
	}
	for i, a := range args {
		var rc uintptr
		switch v := a.(type) {
		case string:
			length := len(v)
			if length == 0 {
				v = "\x00"
			} // Non-nil pointer for empty TEXT, distinct from NULL.
			const transient = ^uintptr(0)
			rc, _, _ = api["bind_text"].Call(stmt, uintptr(i+1), uintptr(unsafe.Pointer(unsafe.StringData(v))), uintptr(length), transient)
		case int64:
			rc, _, _ = api["bind_int64"].Call(stmt, uintptr(i+1), uintptr(v))
		default:
			return fmt.Errorf("unsupported SQL argument %T", a)
		}
		if rc != 0 {
			return db.failure(rc)
		}
	}
	for {
		rc, _, _ := api["step"].Call(stmt)
		switch rc {
		case 100: // SQLITE_ROW
			if visit != nil {
				if err := visit(Row(stmt)); err != nil {
					return err
				}
			}
		case 101: // SQLITE_DONE
			return nil
		default:
			return db.failure(rc)
		}
	}
}
