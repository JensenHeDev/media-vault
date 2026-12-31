//go:build !windows

package workbench

import (
	"context"
	"os"

	"media-vault/catalog"
)

type pinnedMove struct {
	disposed, readOnly, posterOnly bool
	file                           *os.File
}

func (*pinnedMove) erase() error { return os.ErrInvalid }

func (*pinnedMove) close() {}
func (*pinnedMove) pin(context.Context, string, *catalog.TrashEntry, bool, bool) error {
	return os.ErrInvalid
}
func (*pinnedMove) rename() error { return os.ErrInvalid }
