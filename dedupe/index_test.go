package dedupe_test

import (
	"fmt"
	"math/bits"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"media-vault/asset"
	"media-vault/dedupe"
)

// Compare against an independent, exhaustive graph traversal on a small
// inventory. Nearby variants form chains, and unrelated hashes exercise
// pruning on both sides of the allowed distance interval.
func TestIndexMatchesExhaustiveSearch(t *testing.T) {
	rng := rand.New(rand.NewPCG(19, 46))
	var hashes []uint64
	var items []asset.Asset
	for range 24 {
		h := rng.Uint64()
		for j := range 8 {
			if j > 1 {
				h ^= 1 << rng.IntN(64)
			}
			hashes = append(hashes, h)
			items = append(items, item(fmt.Sprintf("%03d", len(items)), "", h))
		}
	}
	for threshold := 0; threshold <= 64; threshold++ {
		visited := make([]bool, len(items))
		want := []dedupe.SimilarGroup{}
		for i := range items {
			if visited[i] {
				continue
			}
			visited[i] = true
			queue := []int{i}
			var paths []string
			for len(queue) > 0 {
				k := queue[0]
				queue = queue[1:]
				paths = append(paths, items[k].Path)
				for j, h := range hashes {
					if !visited[j] && bits.OnesCount64(hashes[k]^h) <= threshold {
						visited[j] = true
						queue = append(queue, j)
					}
				}
			}
			if len(paths) > 1 {
				slices.Sort(paths)
				want = append(want, dedupe.SimilarGroup{Kind: asset.Image, Paths: paths})
			}
		}
		if got := group(t, items, threshold); !reflect.DeepEqual(got.Similar, want) {
			t.Fatalf("threshold %d: got %d groups, expected %d with matching members", threshold, len(got.Similar), len(want))
		}
	}
}

func TestLargeInventory(t *testing.T) {
	const count = 20000
	items := make([]asset.Asset, count)
	for i := range items {
		// Repeating each 16-bit word four times gives minimum distance 4.
		items[i] = item(fmt.Sprintf("%05d", i), "", uint64(i)*0x0001000100010001)
	}
	if r := group(t, items, 3); len(r.Similar) != 0 || r.RedundantBytes != 0 {
		t.Fatalf("unexpected matches: %d groups, %d bytes", len(r.Similar), r.RedundantBytes)
	}
	for _, threshold := range []int{4, 63} {
		r := group(t, items, threshold)
		if len(r.Similar) != 1 || len(r.Similar[0].Paths) != count {
			t.Fatalf("threshold %d: expected one connected component of size %d", threshold, count)
		}
	}
	for i := range items {
		items[i].PHash = "0000000000000000"
	}
	if r := group(t, items, 5); len(r.Similar) != 1 || len(r.Similar[0].Paths) != count {
		t.Fatal("equal pHashes should form a single group")
	}
	for i := range items {
		items[i].SHA256 = fmt.Sprintf("%064x", i%2)
		items[i].Size = 17
	}
	r := group(t, items, 5)
	if len(r.Exact) != 2 || r.RedundantBytes != (count-2)*17 || len(r.Similar) != 1 ||
		!slices.Equal(r.Similar[0].Paths, []string{"00000", "00001"}) {
		t.Fatal("exact copies should contribute bytes but only one representative per digest")
	}
}
