//go:build !windows

package main

import (
	"context"
	"errors"
	"io"
)

func desktop(context.Context, []string, io.Writer) error {
	return errors.New("desktop mode requires Windows")
}
func launchError(error) {}
