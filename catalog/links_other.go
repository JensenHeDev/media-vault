//go:build !windows

package catalog

// No native database will be opened on unsupported platforms.
func singleLink(string) bool { return true }
