package dedupe

import (
	"slices"

	"media-vault/asset"
	"media-vault/phash"
)

// Keep separate indexes by media kind. Store equal pHashes once, even if
// thousands of different files (e.g. solid images) share that hash.
type index struct {
	byHash map[uint64]*node
	root   *node
}

type node struct {
	hash     uint64
	paths    []string
	seen     bool
	children map[int]*node
}

func (idx *index) add(hash uint64, path string, threshold int) {
	if threshold == 64 {
		hash = 0 // Every available hash of this kind is adjacent.
	}
	if n := idx.byHash[hash]; n != nil {
		n.paths = append(n.paths, path)
		return
	}
	n := &node{hash: hash, paths: []string{path}}
	idx.byHash[hash] = n
	if threshold <= 7 || threshold == 64 {
		return // Small radii use exact block matches instead of a BK-tree.
	}
	if idx.root == nil {
		idx.root = n
		return
	}
	for parent := idx.root; ; {
		d := phash.Distance(parent.hash, hash)
		if next := parent.children[d]; next != nil {
			parent = next
			continue
		}
		if parent.children == nil {
			parent.children = make(map[int]*node)
		}
		parent.children[d] = n
		return
	}
}

// claim enqueues all unseen neighbors and returns whether the subtree is
// exhausted. Pruning it avoids revisiting every edge in a dense component.
func (n *node) claim(hash uint64, threshold int, queue *[]*node) bool {
	d := phash.Distance(n.hash, hash)
	if !n.seen && d <= threshold {
		n.seen = true
		*queue = append(*queue, n)
	}
	for edge, child := range n.children {
		// All descendants have distance edge to n. The triangle inequality
		// rules out the entire branch outside [d-threshold, d+threshold].
		if edge >= d-threshold && edge <= d+threshold && child.claim(hash, threshold, queue) {
			delete(n.children, edge)
		}
	}
	return n.seen && len(n.children) == 0
}

func (idx *index) groups(kind asset.Kind, threshold int) []SimilarGroup {
	if threshold > 0 && threshold <= 7 && len(idx.byHash) > 1 {
		return idx.blockGroups(kind, threshold)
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
			if idx.root != nil && idx.root.claim(queue[i].hash, threshold, &queue) {
				idx.root = nil
			}
			if i > 0 {
				paths = append(paths, queue[i].paths...)
			}
		}
		if len(paths) > 1 {
			slices.Sort(paths)
			groups = append(groups, SimilarGroup{Kind: kind, Paths: paths})
		}
	}
	return groups
}
