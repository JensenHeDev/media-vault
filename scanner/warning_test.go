package scanner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestWarningBoundary(t *testing.T) {
	native := &os.PathError{Op: "open", Path: "synthetic-root/album", Err: os.ErrPermission}
	got, ok := AccessWarning("album", true, fmt.Errorf("walk: %w", native))
	raw, err := json.Marshal(got)
	if !ok || err != nil || got.Path != "album" || !got.Directory || got.Reason != PermissionDenied || strings.Contains(string(raw), "synthetic-root") {
		t.Fatal("warning must identify only the relative entry and reason")
	}
	for _, path := range []string{".", "", "../album", "/outside"} {
		if _, ok := AccessWarning(path, true, native); ok {
			t.Fatal("downgraded root or invalid path", path)
		}
	}
	for _, err := range []error{context.Canceled, fs.ErrInvalid, fs.ErrNotExist, errors.New("changed during read")} {
		if _, ok := AccessWarning("x.png", false, err); ok {
			t.Fatal("downgraded integrity error", err)
		}
	}
	r := Result{Warnings: []Warning{got, {Path: "x.png", Reason: PermissionDenied}}}
	rules, err := compileIgnore([]string{"*.raw", "tmp/"})
	if err != nil {
		t.Fatal(err)
	}
	r.classifyMissing(map[string]struct{}{"album/a/b.jpg": {}, "album2/c.jpg": {}, "x.png": {}, "x.png/child.png": {}, "album/no.raw": {}, "album/tmp/old.png": {}}, rules)
	slices.Sort(r.Retained)
	slices.Sort(r.Removed)
	if !slices.Equal(r.Retained, []string{"album/a/b.jpg", "x.png"}) ||
		!slices.Equal(r.Removed, []string{"album/no.raw", "album/tmp/old.png", "album2/c.jpg", "x.png/child.png"}) {
		t.Fatal("incorrect boundaries", r)
	}
}
