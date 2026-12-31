//go:build windows && (amd64 || arm64)

package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"media-vault/asset"
	"media-vault/metadata"
	"media-vault/scanner"
)

func fresh(t testing.TB) (*Store, string, string) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(t.TempDir(), "合成 index.db")
	s, err := Create(path, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s, path, root
}

func sample(i int) asset.Asset {
	seed := ^uint64(0) - uint64(i)
	return asset.Asset{Entry: scanner.Entry{Path: fmt.Sprintf("图片/asset-%05d.png", i), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(i)))),
		Size: 1234, MTimeNS: 1790000000123456789 + int64(i)}, Kind: asset.Image, Width: 30, Height: 20,
		DHash: "0000000000000000", PHash: "ffffffffffffffff",
		Metadata: &metadata.Metadata{Prompt: fmt.Sprintf("Aurora 海边日落 group%03d subject%d", i%120, i), NegativePrompt: "haze", Model: "synthetic.safetensors", Sampler: "euler", Seed: &seed,
			Workflow: json.RawMessage(`{"caption":"小径灯光","nodes":[]}`), PromptGraph: json.RawMessage(`{"1":{"node":"graphtext"}}`)}}
}

func replace(t testing.TB, s *Store, items ...asset.Asset) Baseline {
	t.Helper()
	base, err := s.Previous(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	next := base.Snapshot
	next.Assets = items
	if err := s.Replace(t.Context(), base, next); err != nil {
		t.Fatal(err)
	}
	return base
}

func TestDurationPendingPages(t *testing.T) {
	s, _, _ := fresh(t)
	video := func(name string, ms int64) asset.Asset {
		return asset.Asset{Entry: scanner.Entry{Path: name, SHA256: strings.Repeat("a", 64), Size: 10}, Kind: asset.Video, DurationMS: ms}
	}
	replace(t, s, video("a.mp4", 3000), video("b.mp4", 2999), video("c.mp4", 0), sample(1))
	if err := s.indexSorts(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, pending := range []bool{false, true} {
		if pending {
			if err := s.stage(scanner.Entry{Path: "0.mp4", Size: 12}); err != nil {
				t.Fatal(err)
			}
		}
		for _, sort := range []string{"duration_asc", "duration_desc"} {
			want := []string{"b.mp4", "a.mp4"}
			if sort == "duration_desc" {
				want[0], want[1] = want[1], want[0]
			}
			if pending {
				want = append(want, "0.mp4")
			}
			want = append(want, "c.mp4", sample(1).Path)
			for offset, path := range want {
				rows, err := s.Gallery(t.Context(), Filter{Sort: sort, Limit: 1, Offset: offset})
				if err != nil || len(rows) != 1 || rows[0].Path != path {
					t.Fatalf("%s pending=%t offset=%d want %s: %v %v", sort, pending, offset, path, rows, err)
				}
			}
			limit := int64(3000)
			rows, err := s.Gallery(t.Context(), Filter{Sort: sort, Limit: 10, BeforeDurationMS: &limit})
			if err != nil || len(rows) != 1 || rows[0].Path != "b.mp4" {
				t.Fatal(rows, err)
			}
		}
	}
}

func TestIndexLifecycle(t *testing.T) {
	s, path, root := fresh(t)
	a := sample(0)
	v := asset.Asset{Entry: scanner.Entry{Path: "z.mp4", Size: 678, SHA256: strings.Repeat("a", 64)}, Kind: asset.Video, Warnings: []string{"partial"}, DurationMS: 1990, FPS: 23.976, Thumbnail: "key.webp"}
	stale := replace(t, s, v, a)
	item, err := s.Inspect(a.Path)
	if err != nil || !reflect.DeepEqual(item.Asset, a) {
		t.Fatalf("roundtrip: %v %#v", err, item.Asset)
	}
	if item, err = s.Inspect(v.Path); err != nil || !reflect.DeepEqual(item.Asset, v) {
		t.Fatalf("video roundtrip: %v %#v", err, item)
	}
	before := int64(2000)
	hits, err := s.Search(t.Context(), Filter{Kind: asset.Video, BeforeDurationMS: &before, Limit: 10})
	if err != nil || len(hits) != 1 || hits[0].Path != v.Path {
		t.Fatalf("duration filter: %v %#v", err, hits)
	}
	exact := int64(1990)
	hits, err = s.Search(t.Context(), Filter{Kind: asset.Video, BeforeDurationMS: &exact, Limit: 10})
	if err != nil || len(hits) != 0 {
		t.Fatalf("duration boundary: %v %#v", err, hits)
	}
	minimum := int64(1990)
	hits, err = s.Search(t.Context(), Filter{Kind: asset.Video, MinDurationMS: &minimum, Sort: "duration_desc", Limit: 10})
	if err != nil || len(hits) != 1 || hits[0].DurationMS != v.DurationMS {
		t.Fatalf("duration minimum/sort: %v %#v", err, hits)
	}
	if _, err := Create(path, t.TempDir()); err == nil {
		t.Fatal("accepted wrong root")
	}
	if err := s.Replace(t.Context(), stale, stale.Snapshot); err == nil {
		t.Fatal("stale overwrite")
	}
	stars := 5
	rec, err := s.Annotate(t.Context(), a.Path, []string{"  favorite ", "精选", "favorite"}, &stars)
	if err != nil || rec.Rating != 5 || !reflect.DeepEqual(rec.Tags, []string{"favorite", "精选"}) {
		t.Fatalf("annotations: %v %#v", err, rec)
	}
	a.MTimeNS++
	replace(t, s, a)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Create(path, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, q := range []string{"aurora", "图片", "边日", "小径", "graphtext", "haze", "synthetic.safetensors", "asset-00000", "euler", "精选", "favorite", "aurora 日落", "\"Aurora\""} {
		list, err := s.Search(t.Context(), Filter{Query: q, Limit: 10, Tag: "精选", MinRating: 4, Model: "synthetic.safetensors"})
		if err != nil || len(list) != 1 || list[0].Metadata.Workflow != nil || list[0].Path != a.Path {
			t.Fatalf("search %q: %v hits=%d", q, err, len(list))
		}
	}
	for _, q := range []string{"z.mp4", "*", "NOT", "a OR aurora", "日边", "' OR 1=1 --"} {
		list, err := s.Search(t.Context(), Filter{Query: q, Limit: 10})
		if err != nil || len(list) != 0 {
			t.Fatalf("literal search %q: %v hits=%d", q, err, len(list))
		}
	}
	zero := 0
	rec, err = s.Annotate(t.Context(), a.Path, []string{}, &zero)
	if err != nil || rec.Rating != 0 || len(rec.Tags) != 0 {
		t.Fatal("clear annotations", err)
	}
	if _, err := s.Annotate(t.Context(), a.Path, []string{"fresh"}, &stars); err != nil {
		t.Fatal(err)
	}
	a.SHA256 = strings.Repeat("b", 64)
	a.Metadata = nil
	replace(t, s, a)
	rec, err = s.Inspect(a.Path)
	if err != nil || rec.Metadata != nil || rec.Rating != 0 || len(rec.Tags) != 0 {
		t.Fatal("stale metadata", err)
	}
	list, err := s.Search(t.Context(), Filter{Query: "fresh", Limit: 1})
	if err != nil || len(list) != 0 {
		t.Fatal("stale FTS", err)
	}
	replace(t, s)
	if _, err := s.Inspect(a.Path); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestRollbackAndPaths(t *testing.T) {
	s, path, root := fresh(t)
	replace(t, s, sample(0))
	b, err := s.Previous(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	next := b.Snapshot
	next.Assets = []asset.Asset{sample(1), sample(2)}
	next.Assets[1].Metadata.Workflow = json.RawMessage("{")
	if err := s.Replace(t.Context(), b, next); err == nil {
		t.Fatal("expected failure inside transaction")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Replace(ctx, b, b.Snapshot); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	got, err := s.Previous(t.Context())
	if err != nil || !reflect.DeepEqual(b, got) {
		t.Fatal("rollback failed", err)
	}
	if _, err := Create(filepath.Join(root, "bad.db"), root); err == nil {
		t.Fatal("write inside root")
	}
	if _, err := Open(filepath.Join(root, "missing.db"), false); err == nil {
		t.Fatal("opened missing database")
	}
	if files, err := os.ReadDir(root); err != nil || len(files) > 0 {
		t.Fatal("wrote into root")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "linked.png")
	if err := os.Link(path, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(path, root); err == nil {
		t.Fatal("accepted hardlink")
	}
}

func TestJunctionAndFailedScan(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "source")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, alias := range []string{"alias", "test.db.thumbs"} {
		cmd := exec.CommandContext(t.Context(), "cmd.exe", "/d", "/c", "mklink", "/J", alias, "source")
		cmd.Dir = dir
		if err := cmd.Run(); err != nil {
			t.Skip("directory junctions unavailable")
		}
	}
	for _, p := range []string{filepath.Join(dir, "alias", "vault.db"), filepath.Join(dir, "test.db")} {
		if _, err := Scan(t.Context(), p, root, scanner.Options{}); err == nil {
			t.Fatal("accepted junction alias")
		}
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatal("wrote into source")
	}
	db := filepath.Join(dir, "ok.db")
	if err := os.WriteFile(filepath.Join(root, "broken.mp4"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	snap, err := Scan(t.Context(), db, root, scanner.Options{})
	if err != nil || len(snap.Assets) != 1 || len(snap.Assets[0].Warnings) == 0 {
		t.Fatal("missing media tools did not degrade", err)
	}
	if _, err := Scan(t.Context(), db, root, scanner.Options{Ignore: []string{"["}}); err == nil {
		t.Fatal("expected invalid ignore rule")
	}
	ro, err := Open(db, false)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if _, err := ro.Inspect("broken.mp4"); err != nil {
		t.Fatal("lost prior snapshot", err)
	}
	if _, err := ro.Annotate(t.Context(), "broken.mp4", []string{"denied"}, nil); err == nil {
		t.Fatal("wrote through read-only connection")
	}
}

const syntheticCount = 12000

func synthetic(t testing.TB, s *Store) {
	t.Helper()
	items := make([]asset.Asset, syntheticCount)
	for i := range items {
		items[i] = sample(i)
	}
	replace(t, s, items...)
}

func TestSyntheticIndex(t *testing.T) {
	s, _, _ := fresh(t)
	synthetic(t, s)
	items, err := s.Fingerprints(t.Context())
	if err != nil || len(items) != syntheticCount {
		t.Fatal("index size", len(items), err)
	}
	hits, err := s.Search(t.Context(), Filter{Query: "group042 日落", Limit: 200})
	if err != nil || len(hits) != 100 || hits[0].Path != sample(42).Path {
		t.Fatal("ranked search", len(hits), err)
	}
}

func BenchmarkSearch12000(b *testing.B) {
	s, _, _ := fresh(b)
	synthetic(b, s)
	for _, tc := range []struct {
		query string
		count int
	}{{"subject9876", 1}, {"group042 日落", 20}, {"aurora", 20}} {
		b.Run(tc.query, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				hits, err := s.Search(b.Context(), Filter{Query: tc.query, Limit: 20})
				if err != nil || len(hits) != tc.count {
					b.Fatal("unexpected result", err, len(hits))
				}
			}
		})
	}
}
