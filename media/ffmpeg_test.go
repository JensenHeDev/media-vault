package media

import (
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

// Run a copy of this test binary as a local tool. No shell scripts, real
// media, installed codecs or network access are needed for failure cases.
func TestMain(m *testing.M) {
	switch os.Getenv("MEDIA_VAULT_TEST_PROCESS") {
	case "hang":
		time.Sleep(time.Minute)
		os.Exit(1)
	case "flood":
		os.Stdout.Write(make([]byte, 65536))
		os.Exit(0)
	case "metadata":
		os.Stdout.WriteString(`{"streams":[{"width":48,"height":32,"duration":"0.2","avg_frame_rate":"10/1"}]}`)
		os.Exit(0)
	case "frame":
		if slices.Contains(os.Args, "libwebp") {
			os.Exit(1)
		}
		if png.Encode(os.Stdout, image.NewGray(image.Rect(0, 0, 32, 32))) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	default:
		os.Exit(m.Run())
	}
}

func stubTool(t *testing.T, tool string) string {
	t.Helper()
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name := tool
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dst := filepath.Join(dir, name)
	if err := os.Link(exe, dst); err != nil {
		// Test binaries and temporary directories can be on different volumes.
		data, err := os.ReadFile(exe)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, data, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	path := filepath.Join(dir, "video.mp4")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestToolLimitsAndParentDeadline(t *testing.T) {
	path := stubTool(t, "ffprobe")
	t.Setenv("MEDIA_VAULT_TEST_PROCESS", "hang")
	if data, warning := run(t.Context(), "ffprobe", 100*time.Millisecond, 10, nil); data != nil || warning != "ffprobe_timeout" {
		t.Fatalf("child timeout: %q", warning)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := Analyze(ctx, path); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("parent deadline: %v", err)
	}
	t.Setenv("MEDIA_VAULT_TEST_PROCESS", "flood")
	if data, warning := run(t.Context(), "ffprobe", 5*time.Second, 1024, nil); data != nil || warning != "ffprobe_output_limit" {
		t.Fatalf("output limit: %q", warning)
	}
}

func TestMetadataSurvivesMissingFFmpeg(t *testing.T) {
	path := stubTool(t, "ffprobe")
	t.Setenv("MEDIA_VAULT_TEST_PROCESS", "metadata")
	got, err := Analyze(t.Context(), path)
	if err != nil || got.Width != 48 || got.Height != 32 || got.DurationMS != 200 || got.FPS != 10 ||
		!slices.Equal(got.Warnings, []string{"ffmpeg_unavailable"}) {
		t.Fatalf("metadata lost: %+v %v", got, err)
	}
}

func TestHashesSurviveMissingProbeAndWebPEncoder(t *testing.T) {
	path := stubTool(t, "ffmpeg")
	t.Setenv("MEDIA_VAULT_TEST_PROCESS", "frame")
	got, err := Analyze(t.Context(), path)
	if err != nil || got.PHash != "0000000000000000" || got.DHash != "0000000000000000" ||
		got.WebP != nil || !slices.Equal(got.Warnings, []string{"ffprobe_unavailable", "ffmpeg_failed"}) {
		t.Fatalf("hashes lost: %q %q %q %v", got.PHash, got.DHash, got.Warnings, err)
	}
}
