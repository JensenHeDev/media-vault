package scanner

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestIgnore(t *testing.T) {
	root := t.TempDir()
	keep := []string{"album/a/b/thumb4.jpg", "album/thumb1.jpg", "cache.jpg", "other/root.jpg", "sample.TMP.JPG"}
	drop := []string{
		"album/a/thumb3.jpg", "cache/nested/clip.mov", "other/cache/nested.png", "root.jpg",
		"a.tmp.jpg", "more/b.tmp.jpg", "draft/a.png", "draft/a/b/c/a.png",
		"private/file.mp4", "nested/private/sub/clip.mp4",
	}
	for _, name := range slices.Concat(keep, drop) {
		put(t, root, name, []byte(name))
	}
	all := scanOK(t, root, nil, Options{})
	filtered := scanOK(t, root, byPath(all), Options{Ignore: []string{
		"cache/", "cache.jpg/", "*.tmp.jpg", "/root.jpg", "album/*/thumb[0-9].jpg", "draft/**/?.png", "**/private/",
	}})
	slices.Sort(drop)
	if !slices.Equal(paths(filtered), keep) || !slices.Equal(filtered.Removed, drop) || filtered.Hashed != 0 {
		t.Fatalf("kept %v, removed %v", paths(filtered), filtered.Removed)
	}
}

func TestPatterns(t *testing.T) {
	for _, p := range []string{"", "/", "x//y", "../tree", ".", "a/[", "a/b[", "foo/**/z["} {
		if _, err := compileIgnore([]string{p}); err == nil {
			t.Errorf("accepted %q", p)
		}
	}
	rules, err := compileIgnore([]string{"photos/**/draft*/**/x.png"})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{
		"photos/draft/x.png": true, "photos/a/b/draft-1/c/d/x.png": true,
		"photos/draft/draft/x.png": true, "photos/a/b/x.png": false,
		"photos/a/draft/x.png/f.png": false, "nested/photos/draft/x.png": false,
	} {
		if rules.match(name, false) != want {
			t.Errorf("incorrect wildcard match %q", name)
		}
	}
}

func TestReadOnly(t *testing.T) {
	root := t.TempDir()
	data := []byte("synthetic read-only bytes")
	file := put(t, root, "still.jpg", data)
	for _, item := range []struct {
		name          string
		mode, restore os.FileMode
	}{
		{file, 0444, 0644}, {root, 0555, 0755},
	} {
		if err := os.Chmod(item.name, item.mode); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(item.name, item.restore)
	}
	before, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	dirBefore, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	got := scanOK(t, root, nil, Options{Verify: true})
	if got.Hashed != 1 {
		t.Fatal("read-only media missed")
	}
	after, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	dirAfter, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	names, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if !sameVersion(before, after) || before.Mode() != after.Mode() || !bytes.Equal(contents, data) ||
		len(names) != 1 || names[0].Name() != "still.jpg" || !dirBefore.ModTime().Equal(dirAfter.ModTime()) {
		t.Fatal("scan modified the source")
	}
}

func TestLinks(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	outside := put(t, other, "outside.jpg", []byte("outside"))
	inside := put(t, root, "inside.png", []byte("inside"))
	for name, target := range map[string]string{
		"outside.jpg": outside, "outside": other, "internal.jpg": inside, "cycle": root,
	} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Skip("cannot create symbolic links on this system")
		}
	}
	got := scanOK(t, root, nil, Options{})
	if !slices.Equal(paths(got), []string{"inside.png"}) {
		t.Fatalf("traversed links: %v", paths(got))
	}
	if _, err := Scan(t.Context(), filepath.Join(root, "outside")+string(filepath.Separator), nil, Options{}); err == nil {
		t.Fatal("accepted symlink root")
	}
}

// Run a synchronous action at a context checkpoint so tests need no sleeps
// or races with a real concurrent writer.
type checkpointContext struct {
	context.Context
	check func()
}

func (c checkpointContext) Err() error {
	c.check()
	return c.Context.Err()
}

func TestInterruptedScan(t *testing.T) {
	root := t.TempDir()
	put(t, root, "a.jpg", []byte("first"))
	put(t, root, "b.png", make([]byte, 2<<20))
	base, cancel := context.WithCancel(t.Context())
	defer cancel()
	count := 0
	ctx := checkpointContext{base, func() {
		count++
		if count == 8 {
			cancel()
		}
	}}
	got, err := Scan(ctx, root, map[string]Entry{"old.jpg": {Path: "old.jpg"}}, Options{})
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(got, Result{}) {
		t.Fatal("mid-scan cancellation must invalidate every entry and removal")
	}
}

func TestDisappearingFileAbortsInventory(t *testing.T) {
	root := t.TempDir()
	put(t, root, "a.jpg", []byte("first"))
	second := put(t, root, "b.png", []byte("second"))
	previous := byPath(scanOK(t, root, nil, Options{}))
	count := 0
	ctx := checkpointContext{t.Context(), func() {
		count++
		// The directory has already been enumerated when the first read starts.
		if count == 4 {
			if err := os.Remove(second); err != nil {
				t.Fatal(err)
			}
		}
	}}
	got, err := Scan(ctx, root, previous, Options{Verify: true})
	if !errors.Is(err, os.ErrNotExist) || !reflect.DeepEqual(got, Result{}) {
		t.Fatal("a failed read must not report a deletion or partial results")
	}
}

func TestChangedDuringHash(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "x.jpg", []byte("12345678"))
	tree, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	before, err := tree.Lstat("x.jpg")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	ctx := checkpointContext{t.Context(), func() {
		count++
		if count == 2 {
			put(t, dir, "x.jpg", []byte("growing media file"))
		}
	}}
	if h, err := hashFile(ctx, tree, "x.jpg", before, make([]byte, 4)); err == nil || h != "" {
		t.Fatal("file changed while reading but got a hash")
	}
	if h, err := hashFile(t.Context(), tree, "x.jpg", before, make([]byte, 4)); err == nil || h != "" {
		t.Fatal("accepted stale metadata before opening")
	}
}
