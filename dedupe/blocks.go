package dedupe

import (
	"slices"

	"media-vault/asset"
	"media-vault/phash"
)

// For distance <= k at least one of k+1 disjoint bit ranges must match
// exactly. Only compare those candidates, and still verify the full distance.
// Use at most eight blocks so a typical bucket remains selective.
func (idx *index) blockGroups(kind asset.Kind, k int) []SimilarGroup {
	type block struct {
		mask    uint64
		buckets map[uint64][]*node
	}
	blocks := make([]block, k+1)
	for i := range blocks {
		lo, hi := 64*i/len(blocks), 64*(i+1)/len(blocks)
		b := &blocks[i]
		b.mask = (uint64(1)<<(hi-lo) - 1) << lo
		b.buckets = make(map[uint64][]*node)
		for _, n := range idx.byHash {
			key := n.hash & b.mask
			b.buckets[key] = append(b.buckets[key], n)
		}
	}
	var groups []SimilarGroup
	var queue []*node
	for _, seed := range idx.byHash {
		if seed.seen {
			continue
		}
		seed.seen = true
		queue = append(queue[:0], seed)
		paths := seed.paths
		for i := 0; i < len(queue); i++ {
			h := queue[i].hash
			if i > 0 {
				paths = append(paths, queue[i].paths...)
			}
			for _, b := range blocks {
				key := h & b.mask
				candidates := b.buckets[key]
				keep := candidates[:0]
				for _, n := range candidates {
					if n.seen {
						continue
					}
					if phash.Distance(h, n.hash) <= k {
						n.seen = true
						queue = append(queue, n)
					} else {
						keep = append(keep, n)
					}
				}
				b.buckets[key] = keep
			}
		}
		if len(paths) > 1 {
			slices.Sort(paths)
			groups = append(groups, SimilarGroup{Kind: kind, Paths: paths})
		}
	}
	return groups
}
