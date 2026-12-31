//go:build !windows

package workbench

import (
	"context"
	"os"

	"media-vault/catalog"
)

type pinnedMove struct{}

func (*pinnedMove) close() {}
func (*pinnedMove) pin(context.Context, string, *catalog.TrashEntry, bool, bool) error {
	return os.ErrInvalid
}
func (*pinnedMove) rename() error { return os.ErrInvalid }
