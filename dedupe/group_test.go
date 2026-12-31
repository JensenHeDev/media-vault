package dedupe_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"media-vault/asset"
	"media-vault/dedupe"
	"media-vault/scanner"
)

func item(path, content string, hash uint64) asset.Asset {
	a := asset.Asset{
		Entry: scanner.Entry{Path: path, Size: int64(len(content))},
		Kind:  asset.Image,
		PHash: fmt.Sprintf("%016x", hash),
	}
	if content != "" {
		a.SHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
	}
	return a
}

func group(t *testing.T, items []asset.Asset, threshold int) dedupe.Report {
	t.Helper()
	r, err := dedupe.Group(items, threshold)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestGroup(t *testing.T) {
	items := []asset.Asset{
		item("y", "copy", 0), item("z", "copy", 0), item("a", "copy", 0),
		item("b", "other", 1), item("d", "other", 1), item("c", "last", 3),
		item("g", "unrelated", 0xffff), item("e", "video", 0), item("f", "video2", 2),
	}
	items[7].Kind, items[8].Kind = asset.Video, asset.Video
	items[0].SHA256 = strings.ToUpper(items[0].SHA256)
	before := slices.Clone(items)
	got := group(t, items, 1)
	want := dedupe.Report{
		Threshold: 1, RedundantBytes: 13,
		Exact: []dedupe.ExactGroup{
			{SHA256: items[2].SHA256, Paths: []string{"a", "y", "z"}, RedundantBytes: 8},
			{SHA256: items[3].SHA256, Paths: []string{"b", "d"}, RedundantBytes: 5},
		},
		Similar: []dedupe.SimilarGroup{
			{Kind: asset.Image, Paths: []string{"a", "b", "c"}},
			{Kind: asset.Video, Paths: []string{"e", "f"}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(items, before) {
		t.Fatal("input was modified")
	}
	slices.Reverse(items)
	if got := group(t, items, 1); !reflect.DeepEqual(got, want) {
		t.Fatalf("order affected grouping: %+v", got)
	}
}

func TestMissingAndZero(t *testing.T) {
	items := []asset.Asset{
		item("a", "same", 0), item("b", "same", 0),
		item("c", "", 0), item("d", "", 0),
		item("e", "", 0), item("f", "", 0),
		item("g", "", 1), item("h", "", 0),
	}
	for _, i := range []int{0, 2, 3} {
		items[i].PHash = ""
		items[i].DHash = "0000000000000000"
	}
	items[7].Kind = asset.Video
	for _, threshold := range []int{0, 64} {
		got := group(t, items, threshold)
		want := []string{"b", "e", "f"}
		if threshold == 64 {
			want = append(want, "g")
		}
		if len(got.Exact) != 1 || !slices.Equal(got.Exact[0].Paths, []string{"a", "b"}) ||
			got.RedundantBytes != 4 || len(got.Similar) != 1 || !slices.Equal(got.Similar[0].Paths, want) {
			t.Fatalf("threshold %d: %+v", threshold, got)
		}
	}
}

func TestOnlyCopies(t *testing.T) {
	items := []asset.Asset{item("a", "one", 0), item("b", "one", 0), item("c", "one", 0)}
	items[2].Kind = asset.Video
	for _, threshold := range []int{0, 4, 64} {
		r := group(t, items, threshold)
		if len(r.Similar) != 0 || len(r.Exact) != 1 || r.RedundantBytes != 6 ||
			!slices.Equal(r.Exact[0].Paths, []string{"a", "b", "c"}) {
			t.Fatalf("threshold %d: %+v", threshold, r)
		}
	}
}

func TestDistanceBoundaries(t *testing.T) {
	items := []asset.Asset{item("a", "one", 0), item("b", "two", math.MaxUint64)}
	for _, threshold := range []int{0, 63, 64} {
		r := group(t, items, threshold)
		if (len(r.Similar) == 1) != (threshold == 64) || r.RedundantBytes != 0 {
			t.Fatalf("threshold %d: %+v", threshold, r)
		}
	}
	for _, threshold := range []int{-1, 65} {
		if _, err := dedupe.Group(nil, threshold); err == nil {
			t.Fatalf("accepted invalid threshold %d", threshold)
		}
	}
}

func TestEmptyReportJSON(t *testing.T) {
	data, err := json.Marshal(group(t, nil, 4))
	if err != nil || string(data) != `{"threshold":4,"exact":[],"similar":[],"redundant_bytes":0}` {
		t.Fatalf("empty report: %s, %v", data, err)
	}
}

func TestInvalidInventory(t *testing.T) {
	good := item("a", "content", 0)
	for name, mutate := range map[string]func(*asset.Asset){
		"duplicate path": func(a *asset.Asset) { a.Path = good.Path },
		"missing path":   func(a *asset.Asset) { a.Path = "" },
		"negative size":  func(a *asset.Asset) { a.Size = -1 },
		"different size": func(a *asset.Asset) { a.Size++ },
		"short digest":   func(a *asset.Asset) { a.SHA256 = "0" },
		"bad digest":     func(a *asset.Asset) { a.SHA256 = strings.Repeat("x", 64) },
		"short pHash":    func(a *asset.Asset) { a.PHash = "0" },
		"bad pHash":      func(a *asset.Asset) { a.PHash = strings.Repeat("x", 16) },
	} {
		t.Run(name, func(t *testing.T) {
			bad := good
			bad.Path = "b"
			mutate(&bad)
			if _, err := dedupe.Group([]asset.Asset{good, bad}, 5); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
	items := []asset.Asset{item("a", "1", 0), item("b", "1", 0), item("c", "2", 0), item("d", "2", 0)}
	items[0].Size, items[1].Size = math.MaxInt64, math.MaxInt64
	if _, err := dedupe.Group(items, 0); err == nil {
		t.Fatal("accepted redundant byte overflow")
	}
}
