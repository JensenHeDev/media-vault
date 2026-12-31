package scanner

import (
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// Directory junctions are common on Windows and can be created without
// the special privilege that a symbolic link would need.
func TestWindowsJunction(t *testing.T) {
	temp := t.TempDir()
	put(t, temp, "source/inside.jpg", []byte("inside"))
	put(t, temp, "other/outside.jpg", []byte("outside"))
	cmd := exec.CommandContext(t.Context(), "cmd.exe", "/d", "/c", "mklink", "/J", `source\link`, "other")
	cmd.Dir = temp
	if err := cmd.Run(); err != nil {
		t.Skip("cannot create a directory junction on this volume")
	}
	root := filepath.Join(temp, "source")
	got := scanOK(t, root, nil, Options{})
	if !slices.Equal(paths(got), []string{"inside.jpg"}) {
		t.Fatal("walked through a junction")
	}
	if _, err := Scan(t.Context(), filepath.Join(root, "link"), nil, Options{}); err == nil {
		t.Fatal("accepted junction as root")
	}
}
