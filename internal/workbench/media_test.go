//go:build windows && (amd64 || arm64)

package workbench

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"media-vault/catalog"
	"media-vault/scanner"
)

func TestMovedDirectoryIsNotServedThroughJunction(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "source")
	album := filepath.Join(root, "album")
	if err := os.MkdirAll(album, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(album, "file.png"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "library.db")
	if _, err := catalog.Scan(t.Context(), db, root, scanner.Options{}); err != nil {
		t.Fatal(err)
	}
	app, err := Open(db, root)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	f := fixture{Handler: app.Handler(host)}
	f.call(t, 200, "GET", "/api/media?path=album/file.png", "")
	// Moving the same synthetic file preserves both mtime and size.
	if err := os.Rename(album, filepath.Join(dir, "other")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "cmd.exe", "/d", "/c", "mklink", "/J", `source\album`, "other")
	cmd.Dir = dir
	if err := cmd.Run(); err != nil {
		t.Skip("junctions unavailable")
	}
	f.call(t, 404, "GET", "/api/media?path=album/file.png", "")
	f.call(t, 404, "GET", "/api/preview?path=album/file.png", "")
}

func TestPreviewLimits(t *testing.T) {
	for _, size := range []int64{-1, 0, 2, 1024, (64 << 20) + 1} {
		if _, err := render(bytes.NewReader([]byte("invalid")), size); err == nil {
			t.Fatalf("accepted invalid image of size %d", size)
		}
	}
}
