package media

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Keep playlists, concat scripts, image sequences and external protocols out of
// both readers. Only accept the standalone containers used by the scanner.
const containers = "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,avi,mpeg,mpegts,mpegvideo,flv,asf,ogg,mxf,rm"

func localFile(path string) (string, bool) {
	// Reject network/device paths before any filesystem operation. A colon
	// outside the drive prefix can also address a Windows alternate data stream.
	slash := strings.ReplaceAll(path, "\\", "/")
	if path == "" || strings.HasPrefix(slash, "//") || strings.HasPrefix(slash, "/??/") ||
		strings.Contains(path[len(filepath.VolumeName(path)):], ":") {
		return "", false
	}
	abs, err := filepath.Abs(path)
	if err != nil || strings.HasPrefix(filepath.ToSlash(abs), "//") {
		return "", false
	}
	// Walk from the volume root so a directory link (including a Windows
	// junction to a share) is rejected before looking up anything below it.
	root := filepath.VolumeName(abs) + string(filepath.Separator)
	rel := strings.TrimPrefix(abs, root)
	if !filepath.IsLocal(rel) {
		return "", false
	}
	current := root
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return "", false
		}
		if current == abs {
			return abs, info.Mode().IsRegular()
		}
		if !info.IsDir() {
			return "", false
		}
	}
	return "", false
}

func probe(ctx context.Context, path string) ([]byte, string) {
	return run(ctx, "ffprobe", 8*time.Second, 64<<10, nil,
		"-v", "error", "-protocol_whitelist", "file", "-format_whitelist", containers,
		"-threads", "1", "-max_pixels", "32000000", "-select_streams", "V:0",
		"-show_entries", "stream=width,height,duration,avg_frame_rate,r_frame_rate:format=duration",
		"-of", "json", "-i", path)
}

func keyFrame(ctx context.Context, path string) ([]byte, string) {
	// V excludes attached cover art. Check the key flag as well, since some
	// decoders ignore skip_frame. Never upscale a small input.
	return run(ctx, "ffmpeg", 12*time.Second, 512<<10, nil,
		"-nostdin", "-v", "error", "-protocol_whitelist", "file", "-format_whitelist", containers,
		"-threads", "1", "-max_pixels", "32000000", "-skip_frame", "nokey", "-i", path,
		"-map", "0:V:0", "-frames:v", "1", "-filter_threads", "1",
		"-vf", "select=key,scale=w='min(iw,320)':h='min(ih,320)':force_original_aspect_ratio=decrease",
		"-threads", "1", "-pix_fmt", "rgb24", "-c:v", "png", "-f", "image2pipe", "pipe:1")
}

func encodeWebP(ctx context.Context, frame []byte) ([]byte, string) {
	return run(ctx, "ffmpeg", 5*time.Second, 256<<10, frame,
		"-nostdin", "-v", "error", "-protocol_whitelist", "pipe",
		"-f", "image2pipe", "-c:v", "png", "-threads", "1", "-i", "pipe:0",
		"-frames:v", "1", "-filter_threads", "1", "-threads", "1",
		"-c:v", "libwebp", "-quality", "72", "-pix_fmt", "yuv420p", "-f", "image2pipe", "pipe:1")
}

// The first excess write stops the child, even when it ignores a closed pipe.
// Do not embed bytes.Buffer: its ReaderFrom would bypass Write in io.Copy.
type boundedOutput struct {
	buf      bytes.Buffer
	limit    int
	cancel   context.CancelFunc
	exceeded bool
}

func (out *boundedOutput) Write(p []byte) (int, error) {
	if len(p) > out.limit-out.buf.Len() {
		out.exceeded = true
		out.cancel()
		return 0, errors.New("output limit exceeded")
	}
	return out.buf.Write(p)
}

func run(parent context.Context, tool string, timeout time.Duration, limit int, input []byte, args ...string) ([]byte, string) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, args...)
	configureProcess(cmd)
	if cmd.Err != nil || !filepath.IsAbs(cmd.Path) {
		return nil, tool + "_unavailable"
	}
	// Never let a caller's FFREPORT setting create files or log private paths.
	cmd.Env = slices.DeleteFunc(cmd.Environ(), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(key, "FFREPORT")
	})
	cmd.WaitDelay = time.Second
	// nil stdin reads from the null device, stderr is discarded unconditionally.
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	out := boundedOutput{limit: limit, cancel: cancel}
	cmd.Stdout = &out
	err := cmd.Run()
	switch {
	case out.exceeded:
		return nil, tool + "_output_limit"
	case ctx.Err() == context.DeadlineExceeded:
		return nil, tool + "_timeout"
	case err != nil:
		return nil, tool + "_failed"
	default:
		return out.buf.Bytes(), ""
	}
}
