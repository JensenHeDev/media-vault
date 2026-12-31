// Package media analyzes local video files with optional FFmpeg tools.
package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image/png"
	"math"
	"strconv"
	"strings"

	"media-vault/phash"
)

// Result holds any available stream properties and a preview of the first
// video keyframe. Missing numbers are zero, missing hashes are empty strings.
type Result struct {
	Width, Height int
	DurationMS    int64
	FPS           float64
	PHash, DHash  string
	WebP          []byte
	Warnings      []string
}

// Analyze never writes to the source or caches thumbnails. Failures of optional
// tools are reported as stable warning codes without paths or diagnostics.
// Cancellation of the caller's context is returned as an error.
func Analyze(ctx context.Context, path string) (Result, error) {
	var r Result
	if err := ctx.Err(); err != nil {
		return r, err
	}
	path, ok := localFile(path)
	if !ok {
		r.Warnings = append(r.Warnings, "video_invalid_input")
		return r, ctx.Err()
	}

	data, warning := probe(ctx, path)
	if err := ctx.Err(); err != nil {
		return r, err
	}
	if warning != "" {
		r.Warnings = append(r.Warnings, warning)
	} else {
		r.readProbe(data)
	}

	// ffprobe and ffmpeg can be installed independently. Always try to
	// extract the frame even if metadata was unavailable.
	frame, warning := keyFrame(ctx, path)
	if err := ctx.Err(); err != nil {
		return r, err
	}
	if warning != "" {
		r.Warnings = append(r.Warnings, warning)
		return r, nil
	}
	if !r.hashFrame(frame) {
		r.Warnings = append(r.Warnings, "video_invalid_frame")
		return r, ctx.Err()
	}
	preview, warning := encodeWebP(ctx, frame)
	if err := ctx.Err(); err != nil {
		return r, err
	}
	switch {
	case warning != "":
		r.Warnings = append(r.Warnings, warning)
	case len(preview) < 20 || string(preview[:4]) != "RIFF" || string(preview[8:16]) != "WEBPVP8 " ||
		int(binary.LittleEndian.Uint32(preview[4:8])) != len(preview)-8:
		r.Warnings = append(r.Warnings, "video_invalid_webp")
	default:
		r.WebP = preview
	}
	return r, nil
}

func (r *Result) hashFrame(frame []byte) bool {
	cfg, err := png.DecodeConfig(bytes.NewReader(frame))
	if err != nil || cfg.Width > 320 || cfg.Height > 320 {
		return false
	}
	img, err := png.Decode(bytes.NewReader(frame))
	if err != nil {
		return false
	}
	r.PHash = fmt.Sprintf("%016x", phash.PHash(img))
	r.DHash = fmt.Sprintf("%016x", phash.DHash(img))
	return true
}

func (r *Result) readProbe(data []byte) {
	var info struct {
		Streams []struct {
			Width, Height int
			Duration      string
			Average       string `json:"avg_frame_rate"`
			Rate          string `json:"r_frame_rate"`
		}
		Format struct{ Duration string }
	}
	if json.Unmarshal(data, &info) != nil {
		r.Warnings = append(r.Warnings, "ffprobe_invalid_json")
		return
	}
	r.DurationMS = milliseconds(info.Format.Duration)
	if len(info.Streams) == 0 {
		r.Warnings = append(r.Warnings, "video_no_stream")
		return
	}
	s := info.Streams[0]
	r.Width, r.Height = max(0, s.Width), max(0, s.Height)
	if r.DurationMS == 0 {
		r.DurationMS = milliseconds(s.Duration)
	}
	r.FPS = frameRate(s.Average)
	if r.FPS == 0 {
		r.FPS = frameRate(s.Rate)
	}
	if r.Width == 0 || r.Height == 0 || r.DurationMS == 0 || r.FPS == 0 {
		r.Warnings = append(r.Warnings, "video_incomplete_metadata")
	}
}

func milliseconds(value string) int64 {
	seconds, err := strconv.ParseFloat(value, 64)
	ms := math.Round(seconds * 1000)
	if err == nil && ms > 0 && ms < math.MaxInt64 {
		return int64(ms)
	}
	return 0
}

func frameRate(value string) float64 {
	num, den, ok := strings.Cut(value, "/")
	if !ok {
		den = "1"
	}
	n, errN := strconv.ParseUint(num, 10, 32)
	d, errD := strconv.ParseUint(den, 10, 32)
	if errN != nil || errD != nil || d == 0 {
		return 0
	}
	return float64(n) / float64(d)
}
