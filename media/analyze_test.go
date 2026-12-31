package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestAnalyzeSyntheticVideo(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " unavailable")
		}
	}
	dir := t.TempDir()
	t.Chdir(dir)
	name := "-合成 clip %03d.mp4"
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi",
		"-i", "testsrc2=size=640x360:rate=30000/1001", "-frames:v", "30",
		"-threads", "1", "-c:v", "mpeg4", "-g", "15", "-f", "mp4", filepath.Join(dir, name))
	if err := cmd.Run(); err != nil {
		t.Fatal("generate video:", err)
	}
	before, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FFREPORT", "file=unexpected.log")
	got, err := Analyze(ctx, name)
	if err != nil || len(got.Warnings) > 0 {
		t.Fatalf("Analyze: %v, warnings %q", err, got.Warnings)
	}
	if got.Width != 640 || got.Height != 360 || got.DurationMS != 1001 || math.Abs(got.FPS-30000.0/1001) > 1e-6 {
		t.Fatalf("metadata: %dx%d %dms %f fps", got.Width, got.Height, got.DurationMS, got.FPS)
	}
	hash := regexp.MustCompile("^[0-9a-f]{16}$")
	if !hash.MatchString(got.PHash) || !hash.MatchString(got.DHash) || got.DHash == "0000000000000000" {
		t.Fatalf("bad hashes: %q %q", got.PHash, got.DHash)
	}
	// The lossy VP8 bitstream carries its dimensions in the keyframe header.
	if len(got.WebP) < 30 || len(got.WebP) > 256<<10 ||
		!bytes.Equal(got.WebP[23:26], []byte{0x9d, 0x01, 0x2a}) ||
		binary.LittleEndian.Uint16(got.WebP[26:28])&0x3fff != 320 ||
		binary.LittleEndian.Uint16(got.WebP[28:30])&0x3fff != 180 {
		t.Fatalf("expected 320x180 WebP thumbnail, got %d bytes", len(got.WebP))
	}
	after, err := os.ReadFile(name)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("source changed")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("unexpected source directory contents")
	}
}

func TestInvalidInputAndCancellation(t *testing.T) {
	for _, path := range []string{"", t.TempDir(), "https://invalid.example/clip.mp4", "pipe:0", "//invalid-host/file.mp4", `\\invalid-host\file.mp4`} {
		got, err := Analyze(t.Context(), path)
		if err != nil || !slices.Equal(got.Warnings, []string{"video_invalid_input"}) {
			t.Fatalf("expected local input rejection, got %q %v", got.Warnings, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Analyze(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestRejectDirectoryLink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "video.mp4"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if runtime.GOOS == "windows" {
		// A junction needs no symbolic-link privilege on Windows.
		cmd := exec.CommandContext(t.Context(), "cmd.exe", "/d", "/c", "mklink", "/J", "link", "target")
		cmd.Dir = dir
		if err := cmd.Run(); err != nil {
			t.Skip("directory junction creation unavailable")
		}
	} else if err := os.Symlink(target, link); err != nil {
		t.Skip("directory symlink creation unavailable")
	}
	if _, ok := localFile(filepath.Join(target, "video.mp4")); !ok {
		t.Fatal("rejected the ordinary target file")
	}
	if _, ok := localFile(filepath.Join(link, "video.mp4")); ok {
		t.Fatal("accepted a linked directory")
	}
}

func TestRejectDisguisedImage(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "fake.mp4")
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := Analyze(t.Context(), path)
	if err != nil || len(got.Warnings) == 0 || got.Width != 0 || got.PHash != "" || len(got.WebP) != 0 {
		t.Fatalf("accepted a standalone image as video: %q %v", got.Warnings, err)
	}
}

func TestBadFileAndMissingTools(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "broken.mp4")
	if err := os.WriteFile(name, []byte("not a movie"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := Analyze(t.Context(), name)
	if err != nil || len(got.Warnings) == 0 || got.PHash != "" || got.DHash != "" || len(got.WebP) > 0 {
		t.Fatalf("bad file: %q %v", got.Warnings, err)
	}
	t.Setenv("PATH", dir)
	got, err = Analyze(t.Context(), name)
	if err != nil || !slices.Equal(got.Warnings, []string{"ffprobe_unavailable", "ffmpeg_unavailable"}) {
		t.Fatalf("missing tools: %q %v", got.Warnings, err)
	}
}

func TestProbeFallbacks(t *testing.T) {
	var got Result
	got.readProbe([]byte(`{"format":{"duration":"N/A"},"streams":[{"width":64,"height":24,"duration":"2.1239","avg_frame_rate":"0/0","r_frame_rate":"50/2"}]}`))
	if len(got.Warnings) != 0 || got.Width != 64 || got.Height != 24 || got.DurationMS != 2124 || got.FPS != 25 {
		t.Fatalf("bad fallback: %+v", got)
	}
	for _, raw := range []string{
		`{"streams":[]}`,
		`{"streams":[{"duration":"NaN","avg_frame_rate":"-1/2"}]}`,
		`{"streams":[{"duration":"1e30","r_frame_rate":"1/0"}]}`,
		`not json`,
	} {
		var partial Result
		partial.readProbe([]byte(raw))
		if len(partial.Warnings) == 0 || partial.DurationMS != 0 || partial.FPS != 0 {
			t.Fatalf("bad metadata: %+v", partial)
		}
	}
}
