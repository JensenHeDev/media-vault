package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"media-vault/asset"
)

func generatedPNG(t *testing.T, prompt string) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 16, 10))
	for y := 0; y < 10; y++ {
		for x := 0; x < 16; x++ {
			img.SetGray(x, y, color.Gray{Y: uint8((15 - x) * 16)})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	// Put text after the pixel stream to exercise traversal all the way to IEND.
	raw := encoded.Bytes()
	data := bytes.Clone(raw[:len(raw)-12])
	add := func(kind, value string) {
		data = binary.BigEndian.AppendUint32(data, uint32(len(value)))
		payload := []byte(kind + value)
		data = append(data, payload...)
		data = binary.BigEndian.AppendUint32(data, crc32.ChecksumIEEE(payload))
	}
	graph := fmt.Sprintf(`{
		"1":{"class_type":"CheckpointLoaderSimple","inputs":{"ckpt_name":"demo.safetensors"}},
		"2":{"class_type":"CLIPTextEncode","inputs":{"text":%q}},
		"3":{"class_type":"CLIPTextEncode","inputs":{"text":"fog"}},
		"4":{"class_type":"KSampler","inputs":{"model":["1",0],"positive":["2",0],
		    "negative":["3",0],"seed":18446744073709551615,"sampler_name":"euler"}}
	}`, prompt)
	add("tEXt", "prompt\x00"+graph)
	add("iTXt", "workflow\x00\x00\x00\x00\x00"+`{"nodes":[],"title":"合成"}`)
	return append(data, raw[len(raw)-12:]...)
}

func writeFixture(t *testing.T, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestScanSnapshotLifecycle(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(t.TempDir(), "snapshot.json")
	name := filepath.Join(root, "one.PNG")
	data := generatedPNG(t, "fern")
	writeFixture(t, name, data)
	if err := os.Mkdir(filepath.Join(root, "drafts"), 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(root, "drafts", "one.PNG"), data)
	writeFixture(t, filepath.Join(root, "two_bak.png"), data)
	before, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}

	scan := func(args ...string) asset.Snapshot {
		t.Helper()
		var out bytes.Buffer
		args = append([]string{"scan", "-ignore", "drafts/", "-ignore", "*_bak.png"}, args...)
		if err := run(t.Context(), append(args, root), &out, io.Discard); err != nil {
			t.Fatal(err)
		}
		var s asset.Snapshot
		if err := json.Unmarshal(out.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(out.Bytes(), []byte(filepath.Base(root)+"/one.PNG")) {
			t.Fatal("path should be root-relative")
		}
		writeFixture(t, cache, out.Bytes())
		return s
	}
	cold := scan()
	if cold.Hashed != 1 || cold.Reused != 0 || len(cold.Assets) != 1 || len(cold.Removed) != 0 {
		t.Fatal("unexpected first scan counts")
	}
	a := cold.Assets[0]
	if a.Path != "one.PNG" || a.Kind != asset.Image || a.Width != 16 || a.Height != 10 ||
		len(a.DHash) != 16 || len(a.PHash) != 16 || len(a.Warnings) != 0 ||
		a.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) {
		t.Errorf("unexpected image properties: %+v", a)
	}
	m := a.Metadata
	if m == nil || m.Prompt != "fern" || m.NegativePrompt != "fog" || m.Seed == nil ||
		*m.Seed != ^uint64(0) || m.Model != "demo.safetensors" || m.Sampler != "euler" ||
		!bytes.Contains(m.Workflow, []byte("合成")) || !json.Valid(m.PromptGraph) {
		t.Fatal("ComfyUI data did not survive the JSON round trip")
	}
	warm := scan("-previous", cache)
	if warm.Hashed != 0 || warm.Reused != 1 || !reflect.DeepEqual(warm.Assets, cold.Assets) {
		t.Fatal("warm scan did not preserve image analysis")
	}
	after, err := os.Stat(name)
	if err != nil || !before.ModTime().Equal(after.ModTime()) || !os.SameFile(before, after) {
		t.Fatal("scan changed the source")
	}

	// Simulate another program replacing bytes while preserving the stat key.
	replacement := generatedPNG(t, "lake")
	if len(data) != len(replacement) {
		t.Fatal("expected equal-size fixtures")
	}
	writeFixture(t, name, replacement)
	if err := os.Chtimes(name, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	fast := scan("-previous", cache)
	if fast.Reused != 1 || fast.Assets[0].SHA256 != a.SHA256 {
		t.Fatal("stat shortcut unexpectedly bypassed")
	}
	verified := scan("-previous", cache, "-verify")
	if verified.Hashed != 1 || verified.Assets[0].SHA256 == a.SHA256 ||
		verified.Assets[0].Metadata.Prompt != "lake" || verified.Assets[0].PHash != a.PHash {
		t.Fatal("verification should detect metadata-only edits")
	}
	excluded := scan("-previous", cache, "-ignore", "one.PNG")
	if len(excluded.Assets) != 0 || !reflect.DeepEqual(excluded.Removed, []string{"one.PNG"}) {
		t.Fatal("new ignore rule did not remove entry from snapshot")
	}
	if b, err := os.ReadFile(name); err != nil || !bytes.Equal(b, replacement) {
		t.Fatal("filtering affected original file")
	}
}

func TestLocalizedCLI(t *testing.T) {
	for _, cmd := range []string{"scan", "inspect", "search", "dedupe", "desktop"} {
		var out bytes.Buffer
		err := run(t.Context(), []string{"--lang", "zh-CN", cmd, "-h"}, &out, &out)

		if err != nil || !bytes.Contains(out.Bytes(), []byte("用法")) {
			t.Fatalf("help %s: %v", cmd, err)
		}
	}
	if run(t.Context(), []string{"--lang", "bad", "-h"}, io.Discard, io.Discard) == nil {
		t.Fatal("invalid language")
	}
	root := t.TempDir()
	var en, zh bytes.Buffer
	for lang, out := range map[string]*bytes.Buffer{"zh-CN": &zh, "en": &en} {
		if err := run(t.Context(), []string{"--lang", lang, "scan", root}, out, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	if !json.Valid(zh.Bytes()) || !bytes.Equal(en.Bytes(), zh.Bytes()) {
		t.Fatal("language changed snapshot JSON")
	}
}

func TestCommandErrorsAndHelp(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(t.TempDir(), "bad.json")
	for _, input := range []string{"{", "{}{}", "null", `{"version":1,"root_id":"another"}`} {
		writeFixture(t, cache, []byte(input))
		var out bytes.Buffer
		if err := run(t.Context(), []string{"scan", "-previous", cache, root}, &out, io.Discard); err == nil || out.Len() != 0 {
			t.Fatal("invalid snapshot should fail without producing output")
		}
	}
	for _, args := range [][]string{{"desktop", "-bad"}, {"scan"}, {"other"}, {"scan", "-bad"}, {"scan", root, root}} {
		if run(t.Context(), args, io.Discard, io.Discard) == nil {
			t.Fatalf("accepted invalid invocation with %d arguments", len(args))
		}
	}
	for _, args := range [][]string{{"-h"}, {"scan", "-h"}} {
		var buf bytes.Buffer
		if run(t.Context(), args, &buf, &buf) != nil || !bytes.Contains(buf.Bytes(), []byte("usage:")) {
			t.Fatal("missing usage")
		}
	}
}
