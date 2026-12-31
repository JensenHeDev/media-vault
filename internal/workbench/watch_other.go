//go:build !windows

package workbench

type subscription struct{}

func subscribe(string) *subscription     { return nil }
func (*subscription) close()             {}
func (*subscription) poll() (bool, bool) { return false, false }
