//go:build !windows || (!amd64 && !arm64)

package sqlite

import "errors"

var unavailable = errors.New("no native SQLite adapter for this platform")

func open(string, Mode) (*DB, error)                    { return nil, unavailable }
func (*DB) Close() error                                { return nil }
func (*DB) Query(string, func(Row) error, ...any) error { return unavailable }
func (Row) Text(int) string                             { return "" }
func (Row) Int64(int) int64                             { return 0 }
