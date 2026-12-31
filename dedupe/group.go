// Package dedupe groups exact copies and perceptually similar media in one
// root's inventory. It never opens, modifies or removes the underlying files.
package dedupe

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"media-vault/asset"
)

// Report lists only groups with at least two paths. Groups and their members
// are ordered by path. RedundantBytes counts only exact copies.
type Report struct {
	Threshold      int            `json:"threshold"`
	Exact          []ExactGroup   `json:"exact"`
	Similar        []SimilarGroup `json:"similar"`
	RedundantBytes int64          `json:"redundant_bytes"`
}

// ExactGroup accounts for keeping one copy of a SHA-256 digest.
type ExactGroup struct {
	SHA256         string   `json:"sha256"`
	Paths          []string `json:"paths"`
	RedundantBytes int64    `json:"redundant_bytes"`
}

// SimilarGroup is a connected component. Each link satisfies the threshold,
// but the distance between the endpoints of a chain can be greater.
type SimilarGroup struct {
	Kind  asset.Kind `json:"kind"`
	Paths []string   `json:"paths"`
}

type content struct {
	first       *asset.Asset
	group       *ExactGroup
	represented bool
}

// Group compares pHashes at an inclusive Hamming distance of 0 through 64.
// An empty SHA-256 or pHash excludes the item only from that comparison.
// For each digest, only the first path with a pHash enters similarity search.
func Group(items []asset.Asset, threshold int) (Report, error) {
	if threshold < 0 || threshold > 64 {
		return Report{}, errors.New("dedupe: threshold must be between 0 and 64")
	}

	ordered := make([]*asset.Asset, len(items))
	for i := range items {
		ordered[i] = &items[i]
	}
	slices.SortFunc(ordered, func(a, b *asset.Asset) int { return strings.Compare(a.Path, b.Path) })

	report := Report{Threshold: threshold, Exact: []ExactGroup{}, Similar: []SimilarGroup{}}
	seen := make(map[[sha256.Size]byte]*content)
	indexes := make(map[asset.Kind]*index)
	for i, a := range ordered {
		if a.Path == "" || (i > 0 && ordered[i-1].Path == a.Path) || a.Size < 0 {
			return Report{}, fmt.Errorf("dedupe: invalid or duplicate asset at sorted index %d", i)
		}

		c, err := report.addExact(seen, a)
		if err != nil {
			return Report{}, fmt.Errorf("dedupe: sorted index %d: %w", i, err)
		}

		if a.PHash == "" {
			continue
		}
		hash, err := strconv.ParseUint(a.PHash, 16, 64)
		if len(a.PHash) != 16 || err != nil {
			return Report{}, fmt.Errorf("dedupe: invalid pHash at sorted index %d", i)
		}
		if c != nil {
			if c.represented {
				continue
			}
			c.represented = true
		}
		if indexes[a.Kind] == nil {
			indexes[a.Kind] = &index{byHash: make(map[uint64]*node)}
		}
		indexes[a.Kind].add(hash, a.Path, threshold)
	}

	for _, c := range seen {
		if c.group != nil {
			report.Exact = append(report.Exact, *c.group)
		}
	}
	for kind, idx := range indexes {
		report.Similar = append(report.Similar, idx.groups(kind, threshold)...)
	}
	slices.SortFunc(report.Exact, func(a, b ExactGroup) int { return strings.Compare(a.Paths[0], b.Paths[0]) })
	slices.SortFunc(report.Similar, func(a, b SimilarGroup) int { return strings.Compare(a.Paths[0], b.Paths[0]) })
	return report, nil
}

// addExact allocates a group only when a second copy appears.
func (r *Report) addExact(seen map[[sha256.Size]byte]*content, a *asset.Asset) (*content, error) {
	if a.SHA256 == "" {
		return nil, nil
	}
	var digest [sha256.Size]byte
	if len(a.SHA256) != 2*len(digest) {
		return nil, errors.New("invalid SHA-256 length")
	}
	if _, err := hex.Decode(digest[:], []byte(a.SHA256)); err != nil {
		return nil, errors.New("invalid SHA-256 encoding")
	}
	c := seen[digest]
	if c == nil {
		c = &content{first: a}
		seen[digest] = c
		return c, nil
	}
	if c.first.Size != a.Size {
		return nil, errors.New("inconsistent sizes for SHA-256")
	}
	if a.Size > math.MaxInt64-r.RedundantBytes {
		return nil, errors.New("redundant byte count overflows int64")
	}
	if c.group == nil {
		c.group = &ExactGroup{SHA256: hex.EncodeToString(digest[:]), Paths: []string{c.first.Path}}
	}
	c.group.Paths = append(c.group.Paths, a.Path)
	c.group.RedundantBytes += a.Size
	r.RedundantBytes += a.Size
	return c, nil
}
