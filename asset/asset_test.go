package asset

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"media-vault/scanner"
)

func TestImageAnalysisAndLimits(t *testing.T) {
	root := t.TempDir()
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	img := image.NewGray(image.Rect(0, 0, 12, 7))
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	write("flat.jpg", buf.Bytes())
	buf.Reset()
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	write("flat.gif", buf.Bytes())
	// Alter only the generated logical screen dimensions. No large allocation.
	binary.LittleEndian.PutUint16(buf.Bytes()[6:], 65535)
	binary.LittleEndian.PutUint16(buf.Bytes()[8:], 65535)
	write("large.gif", buf.Bytes())
	write("broken.png", []byte("\x89PNG\r\n\x1a\n"))
	write("unknown.raw", img.Pix)

	s, err := Scan(t.Context(), root, nil, scanner.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Assets) != 5 || s.Hashed != 5 {
		t.Fatal("missing assets")
	}
	for _, a := range s.Assets {
		switch a.Path {
		case "flat.jpg", "flat.gif":
			if a.Width != 12 || a.Height != 7 || a.DHash != "0000000000000000" ||
				a.PHash != "0000000000000000" || a.Metadata != nil || len(a.Warnings) > 0 {
				t.Errorf("incorrect flat image properties: %+v", a)
			}
			continue
		case "large.gif":
			if !slices.Equal(a.Warnings, []string{"pixel_limit"}) {
				t.Fatal("missing pixel limit")
			}
		case "broken.png":
			if !slices.Equal(a.Warnings, []string{"invalid_metadata", "invalid_image"}) {
				t.Fatal("missing invalid image warnings")
			}
		case "unknown.raw":
			if !slices.Equal(a.Warnings, []string{"unsupported_format"}) {
				t.Fatal("missing format warning")
			}
		}
		if a.PHash != "" || a.DHash != "" || len(a.SHA256) != 64 {
			t.Fatal("failed analysis must retain only the exact digest")
		}
	}
	oversized := Asset{Entry: scanner.Entry{Path: "big.png", Size: maxImageBytes + 1}}
	if err := oversized.analyze(t.Context(), nil); err != nil ||
		!slices.Equal(oversized.Warnings, []string{"byte_limit"}) {
		t.Fatal("must check byte limit before reading")
	}
}

func TestSnapshotBoundaries(t *testing.T) {
	root := t.TempDir()
	if _, err := Scan(t.Context(), "", nil, scanner.Options{}); err == nil {
		t.Fatal("empty root accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Scan(ctx, root, nil, scanner.Options{}); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation ignored")
	}
	s, err := Scan(t.Context(), root, nil, scanner.Options{})
	if err != nil || s.Assets == nil || s.Removed == nil || len(s.Assets) > 0 {
		t.Fatal("empty result should encode as arrays")
	}
	if _, err := Scan(t.Context(), t.TempDir(), &s, scanner.Options{}); err == nil {
		t.Fatal("accepted a snapshot from a different root")
	}
	good := Asset{Kind: Image, Entry: scanner.Entry{Path: "test.png", SHA256: strings.Repeat("0", 64)}}
	for _, bad := range [][]Asset{
		{good, good},
		{{Kind: Image, Entry: scanner.Entry{Path: "../test.png", SHA256: good.SHA256}}},
		{{Kind: Video, Entry: good.Entry}},
		{{Kind: Image, Entry: scanner.Entry{Path: "test.png", SHA256: "bad"}}},
	} {
		s.Assets = bad
		if _, err := Scan(t.Context(), root, &s, scanner.Options{}); err == nil {
			t.Fatal("accepted invalid cache")
		}
	}
}

func TestVersionOneCompatibility(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "legacy.png"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	old, err := Scan(t.Context(), root, nil, scanner.Options{})
	if err != nil {
		t.Fatal(err)
	}
	old.Version = 1
	next, err := Scan(t.Context(), root, &old, scanner.Options{})
	if err != nil || next.Version != Version || next.Reused != 1 {
		t.Fatal("failed to upgrade compatible snapshot", err)
	}
	old.Version = Version + 1
	if _, err := Scan(t.Context(), root, &old, scanner.Options{}); err == nil {
		t.Fatal("accepted a future snapshot")
	}
}

func TestChangedBetweenHashAndDecode(t *testing.T) {
	root := t.TempDir()
	name := filepath.Join(root, "changed.png")
	if err := os.WriteFile(name, []byte("generated"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := scanner.Scan(t.Context(), root, nil, scanner.Options{})
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	a := Asset{Entry: result.Entries[0]}
	a.SHA256 = strings.Repeat("0", 64)
	if err := a.analyze(t.Context(), source); err == nil || len(a.Warnings) != 0 {
		t.Fatal("must not analyze bytes belonging to another digest")
	}
	a.Size++
	if err := a.analyze(t.Context(), source); err == nil {
		t.Fatal("must detect changed size")
	}
}

func TestGeneratedVideo(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("local ffmpeg unavailable")
	}
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	// The only input is a two-frame color source generated by libavfilter.
	cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=blue:size=32x32:rate=10", "-frames:v", "2",
		"-c:v", "mpeg4", "-threads", "1", "-f", "mp4", "clip.mp4")
	cmd.Dir = root
	if err := cmd.Run(); err != nil {
		t.Fatalf("generate synthetic video: %v", err)
	}
	s, err := Scan(ctx, root, nil, scanner.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Assets) != 1 || s.Assets[0].Kind != Video || s.Assets[0].Size < 1 ||
		len(s.Assets[0].SHA256) != 64 || len(s.Assets[0].Warnings) != 0 || s.Assets[0].PHash != "" {
		t.Fatal("expected one fingerprinted video")
	}
}
