//go:build windows && (amd64 || arm64)

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"media-vault/asset"
	"media-vault/catalog"
	"media-vault/dedupe"
)

func invoke[T any](t *testing.T, args ...string) T {
	t.Helper()
	var out bytes.Buffer
	if err := run(t.Context(), args, &out, io.Discard); err != nil {
		t.Fatalf("%s: %v", args[0], err)
	}
	var got T
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestStreamingPNGMetadata(t *testing.T) {
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "stream.db")
	writeFixture(t, filepath.Join(root, "meta.png"), generatedPNG(t, "synthetic mountains"))
	n, _, err := catalog.Sync(t.Context(), db, root)
	if err != nil || n != 1 {
		t.Fatal("desktop scan failed", err)
	}
	s, err := catalog.Open(db, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	v, err := s.Inspect("meta.png")
	if err != nil || v.Metadata == nil || v.Metadata.Prompt != "synthetic mountains" || len(v.Metadata.Workflow) == 0 || len(v.Metadata.PromptGraph) == 0 || len(v.PHash) != 16 {
		t.Fatal("missing image analysis", err)
	}
	hits, err := s.Search(t.Context(), catalog.Filter{Query: "mountains", Limit: 2})
	if err != nil || len(hits) != 1 {
		t.Fatal("metadata not searchable", err)
	}
}

func TestIndexedCLI(t *testing.T) {
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "库.db")
	data := generatedPNG(t, "sunset 日落黄昏")
	writeFixture(t, filepath.Join(root, "a.png"), data)
	writeFixture(t, filepath.Join(root, "b.png"), data)
	writeFixture(t, filepath.Join(root, "c.png"), generatedPNG(t, "lake"))
	cold := invoke[asset.Snapshot](t, "scan", "-db", db, root)
	if cold.Hashed != 3 || len(cold.Assets) != 3 {
		t.Fatal("cold scan")
	}
	got := invoke[catalog.Record](t, "inspect", "-db", db, "-rating", "4", "-tag", "scenic", "-tag", "summer", "a.png")
	if got.Rating != 4 || len(got.Tags) != 2 || got.Metadata == nil || *got.Metadata.Seed != ^uint64(0) || !bytes.Contains(got.Metadata.Workflow, []byte("合成")) {
		t.Fatal("inspect roundtrip")
	}
	warm := invoke[asset.Snapshot](t, "scan", "-db", db, root)
	if warm.Reused != 3 || warm.Hashed != 0 {
		t.Fatal("not incremental")
	}
	hits := invoke[[]catalog.Record](t, "search", "-db", db, "-tag", "summer", "-min-rating", "4", "-model", "demo.safetensors", "落黄", "scenic")
	if len(hits) != 1 || hits[0].Path != "a.png" || hits[0].Metadata.Workflow != nil {
		t.Fatal("filter search")
	}
	page := invoke[[]catalog.Record](t, "search", "-db", db, "-offset", "1", "-limit", "1")
	if len(page) != 1 || page[0].Path != "b.png" {
		t.Fatal("browse pagination")
	}
	report := invoke[dedupe.Report](t, "dedupe", "-db", db, "-threshold", "0")
	if report.Threshold != 0 || len(report.Exact) != 1 || len(report.Similar) != 1 || report.RedundantBytes != int64(len(data)) ||
		!reflect.DeepEqual(report.Similar[0].Paths, []string{"a.png", "c.png"}) {
		t.Fatalf("incorrect report: %#v", report)
	}
	for _, args := range [][]string{
		{"search"}, {"search", "-db", db, "-limit", "0"}, {"search", "-db", db, "-offset", "-1"},
		{"inspect", "-db", db, "-rating", "6", "a.png"}, {"inspect", "-db", db, "-tag", "x", "-clear-tags", "a.png"},
		{"inspect", "-db", db, "absent.png"}, {"inspect", "-db", db, "-tag", " ", "a.png"},
		{"dedupe", "-db", db, "-threshold", "65"}, {"dedupe", "-db", db, "extra"},
		{"scan", "-db", db, "-ignore", "[", root}, {"scan", "-db", db, "-previous", "unused", root},
		{"scan", "-db", db, t.TempDir()}, {"scan", "-db", filepath.Join(root, "forbidden.db"), root},
	} {
		var out bytes.Buffer
		if run(t.Context(), args, &out, io.Discard) == nil || out.Len() != 0 {
			t.Errorf("accepted invalid %s", args[0])
		}
	}
	if got := invoke[catalog.Record](t, "inspect", "-db", db, "a.png"); got.Rating != 4 || len(got.Tags) != 2 {
		t.Fatal("failed commands changed index")
	}
	if got := invoke[catalog.Record](t, "inspect", "-db", db, "-rating", "0", "-clear-tags", "a.png"); got.Rating != 0 || len(got.Tags) > 0 {
		t.Fatal("clear annotations")
	}
	after := invoke[asset.Snapshot](t, "scan", "-db", db, "-ignore", "a.png", root)
	if !reflect.DeepEqual(after.Removed, []string{"a.png"}) {
		t.Fatal("ignore delta")
	}
	if got := invoke[[]catalog.Record](t, "search", "-db", db, "sunset"); len(got) != 1 || got[0].Path != "b.png" {
		t.Fatal("stale search results")
	}
	for _, name := range []string{"a.png", "b.png"} {
		if file, err := os.ReadFile(filepath.Join(root, name)); err != nil || !bytes.Equal(file, data) {
			t.Fatal("source changed")
		}
	}
	for _, cmd := range []string{"search", "inspect", "dedupe"} {
		var out bytes.Buffer
		if run(t.Context(), []string{cmd, "-h"}, &out, &out) != nil || !strings.Contains(out.String(), "usage:") {
			t.Fatal("help", cmd)
		}
	}
}

func TestVideoCacheAndRecovery(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("local ffmpeg unavailable")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("local ffprobe unavailable")
	}
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "test.db")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=96x64:rate=10", "-frames:v", "10", "-c:v", "mpeg4", "-threads", "1", "clip.mp4")
	cmd.Dir = root
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "clip.mp4")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	call := func(t *testing.T) asset.Asset {
		t.Helper()
		snap := invoke[asset.Snapshot](t, "scan", "-db", db, root)
		if len(snap.Assets) != 1 {
			t.Fatal("unexpected video count")
		}
		return snap.Assets[0]
	}
	a := call(t)
	if a.Width != 96 || a.Height != 64 || a.DurationMS != 1000 || a.FPS != 10 || len(a.PHash) != 16 || len(a.DHash) != 16 || a.Thumbnail != a.SHA256+".webp" || len(a.Warnings) > 0 {
		t.Fatalf("video missing data: %+v", a)
	}
	thumb := filepath.Join(db+".thumbs", a.Thumbnail)
	data, err := os.ReadFile(thumb)
	if err != nil || len(data) < 20 || string(data[8:12]) != "WEBP" {
		t.Fatal("missing thumbnail", err)
	}
	t.Run("without tools", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if b := call(t); !reflect.DeepEqual(a, b) {
			t.Fatal("did not reuse video")
		}
		if err := os.Remove(thumb); err != nil {
			t.Fatal(err)
		}
		if b := call(t); len(b.Warnings) == 0 || b.SHA256 != a.SHA256 || b.Thumbnail != "" {
			t.Fatal("missing tools should degrade")
		}
	})
	if b := call(t); !reflect.DeepEqual(a, b) {
		t.Fatal("failed to retry incomplete analysis")
	}
	if rec := invoke[catalog.Record](t, "inspect", "-db", db, "clip.mp4"); !reflect.DeepEqual(a, rec.Asset) {
		t.Fatal("video database mismatch")
	}
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("video changed")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatal("unexpected writes to source")
	}
}
