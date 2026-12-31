package scanner

import (
	"errors"
	"syscall"
)

func fileBusy(err error) bool {
	// ERROR_SHARING_VIOLATION and ERROR_LOCK_VIOLATION.
	return errors.Is(err, syscall.Errno(32)) || errors.Is(err, syscall.Errno(33))
}
