package scanner

import (
	"slices"
	"syscall"
	"testing"
)

func TestSharingViolationSkipsOnlyOneFile(t *testing.T) {
	t.Run("root", func(t *testing.T) { checkBusyFile(t, "") })
	t.Run("siblings", func(t *testing.T) { checkBusyFile(t, "group/相册/") })
}

func checkBusyFile(t *testing.T, prefix string) {
	root := t.TempDir()
	put(t, root, prefix+"a.png", []byte("a"))
	busy := put(t, root, prefix+"busy.mp4", []byte("b"))
	put(t, root, prefix+"z.png", []byte("z"))
	old := byPath(scanOK(t, root, nil, Options{}))
	name, err := syscall.UTF16PtrFromString(busy)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(h)
	var seen []string
	result, err := Discover(t.Context(), root, old, Options{}, func(e Entry) error {
		seen = append(seen, e.Path)
		return nil
	})
	slices.Sort(seen)
	if err != nil || result.Reused != 2 || !slices.Equal(seen, []string{prefix + "a.png", prefix + "z.png"}) ||
		!slices.Equal(result.Retained, []string{prefix + "busy.mp4"}) || len(result.Removed) != 0 ||
		!slices.Equal(result.Warnings, []Warning{{Path: prefix + "busy.mp4", Reason: FileBusy}}) {
		t.Fatal("discovery did not retain locked file", err, result)
	}
	for _, verify := range []bool{false, true} {
		got := scanOK(t, root, old, Options{Verify: verify})
		if !slices.Equal(paths(got), []string{prefix + "a.png", prefix + "z.png"}) || len(got.Removed) != 0 ||
			!slices.Equal(got.Retained, []string{prefix + "busy.mp4"}) ||
			!slices.Equal(got.Warnings, []Warning{{Path: prefix + "busy.mp4", Reason: FileBusy}}) {
			t.Fatal("unexpected sharing violation result", got)
		}
	}
}
