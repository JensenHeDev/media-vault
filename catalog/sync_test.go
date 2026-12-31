//go:build windows && (amd64 || arm64)

package catalog

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"media-vault/asset"
	"media-vault/scanner"
)

func TestDiscoveryIndex(t *testing.T) {
	s, _, _ := fresh(t)
	image := sample(0)
	image.Path = "a.png"
	video := sample(1)
	video.Path, video.Kind, video.Metadata = "b.mp4", asset.Video, nil
	video.DurationMS, video.FPS, video.Thumbnail = 1200, 23.976, video.SHA256+".webp"
	duplicate := video
	duplicate.Path = "c.mp4"
	retry := video
	retry.Path, retry.Warnings = "d.mp4", []string{"incomplete"}
	replace(t, s, image, video, duplicate, retry)
	err := s.transaction(t.Context(), true, func() error {
		if err := s.stage(scanner.Entry{Path: image.Path, Size: image.Size + 1}); err != nil {
			return err
		}
		return s.stage(scanner.Entry{Path: "new.png", Size: 99})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, verify := range []bool{false, true} {
		index, err := s.discoveryIndex(t.Context(), verify)
		if err != nil {
			t.Fatal(err)
		}
		if len(index.known) != 5 || len(index.pending) != 2 || !index.pending[image.Path] ||
			!index.pending["new.png"] || index.known[image.Path] != image.Entry ||
			index.known["new.png"] != (scanner.Entry{Path: "new.png"}) {
			t.Fatal("pending row lost or replaced an original fingerprint")
		}
		if !index.retryVideo[retry.Path] || index.retryVideo[video.Path] != verify ||
			index.retryVideo[duplicate.Path] != verify {
			t.Fatal("incorrect retry policy")
		}
		if verify {
			if len(index.videos) != 0 {
				t.Fatal("video cache reused during verification")
			}
		} else if cached := index.videos[video.SHA256]; cached == nil || !sameAsset(&cached.item, &duplicate) {
			t.Fatal("lost video analysis or inconsistent duplicate choice")
		}
	}
}

func TestDesktopSyncPreservesAnalysis(t *testing.T) {
	s, db, root := fresh(t)
	a := sample(1)
	a.Path = "example.png"
	file := filepath.Join(root, a.Path)
	data := []byte("synthetic")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	a.Size, a.SHA256 = int64(len(data)), fmt.Sprintf("%x", sha256.Sum256(data))
	replace(t, s, a)
	stars := 3
	if _, err := s.Annotate(t.Context(), a.Path, []string{"example"}, &stars); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		stamp := time.Unix(1700000000+int64(i), 0)
		if err := os.Chtimes(file, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		a.MTimeNS = stamp.UnixNano()
		n, r, err := Sync(t.Context(), db, root)
		if err != nil || n != 1 || r != nil {
			t.Fatal("sync failed", err)
		}
		got, err := s.Inspect(a.Path)
		if err != nil || got.Rating != 3 || len(got.Tags) != 1 || !reflect.DeepEqual(got.Asset, a) {
			t.Fatal("cached analysis or annotation lost after timestamp change", err)
		}
	}
	if err := os.WriteFile(file, []byte("different content"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Sync(t.Context(), db, root); err != nil {
		t.Fatal(err)
	}
	got, err := s.Inspect(a.Path)
	if err != nil || got.Rating != 0 || len(got.Tags) != 0 || got.Metadata != nil || got.SHA256 == a.SHA256 {
		t.Fatal("replacement kept stale data", err)
	}
}

func TestBoundedScanReport(t *testing.T) {
	snapshot := asset.Snapshot{Retained: []string{"album/a.png"}}
	for i := range 500 {
		reason := scanner.PermissionDenied
		if i%2 == 1 {
			reason = scanner.FileBusy
		}
		snapshot.Warnings = append(snapshot.Warnings, scanner.Warning{Path: fmt.Sprintf("item-%d", i), Reason: reason, Directory: i%4 < 2})
	}
	r := Report(snapshot)
	if r.DeniedDirs != 125 || r.DeniedFiles != 125 || r.BusyDirs != 125 || r.BusyFiles != 125 ||
		r.Retained != 1 || len(r.Warnings) != 8 || cap(r.Warnings) > 16 {
		t.Fatal("unbounded or incorrect scan report", r)
	}
}
