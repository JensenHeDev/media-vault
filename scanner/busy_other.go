//go:build !windows

package scanner

func fileBusy(error) bool { return false }
