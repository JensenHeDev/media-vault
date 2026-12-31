package scanner

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sync"
	"sync/atomic"
)

type fileStat struct {
	name, local string
	parent      *os.Root
	info        fs.FileInfo
	err         error
}

// A small batch bounds memory and the amount of speculative work on
// cancellation. os.Root permits concurrent use. Join before callbacks or Close.
func statKnown(ctx context.Context, tree *os.Root, batch []fileStat) {
	const workers = 3
	// Root.Lstat opens every intermediate directory. Share a pinned parent
	// for adjacent siblings, but keep the full lookup for sparse directories
	// and when opening a subroot fails. Never reuse a handle across callbacks.
	for i := 0; i < len(batch) && ctx.Err() == nil; {
		dir := filepath.Dir(batch[i].local)
		end := i + 1
		for end < len(batch) && filepath.Dir(batch[end].local) == dir {
			end++
		}
		if dir != "." && end-i >= workers {
			if parent, err := tree.OpenRoot(dir); err == nil {
				defer parent.Close()
				for j := i; j < end; j++ {
					batch[j].parent = parent
				}
			}
		}
		i = end
	}
	// Faster workers can take the next file without waiting for a slow
	// sibling. Only the caller consumes the slots, in their original order.
	var next atomic.Int32
	check := func() {
		for ctx.Err() == nil {
			i := int(next.Add(1)) - 1
			if i >= len(batch) {
				return
			}
			f := &batch[i]
			if f.parent != nil {
				f.info, f.err = f.parent.Lstat(filepath.Base(f.local))
			} else {
				f.info, f.err = tree.Lstat(f.local)
			}
		}
	}
	var group sync.WaitGroup
	for i := 1; i < min(workers, len(batch)); i++ {
		group.Go(check)
	}
	check()
	group.Wait()
}

// ReadDir(n) avoids materializing and sorting a large flat directory before
// the first item is available. All opens stay relative to the pinned root.
func walkBatches(tree *os.Root, name string, entry fs.DirEntry, visit fs.WalkDirFunc) error {
	dir, err := tree.Open(filepath.FromSlash(name))
	if err != nil {
		return visit(name, entry, err)
	}
	defer dir.Close()
	for {
		children, err := dir.ReadDir(128)
		for _, child := range children {
			key := path.Join(name, child.Name())
			e := visit(key, child, nil)
			if e == nil && child.IsDir() {
				e = walkBatches(tree, key, child, visit)
			}
			if e != nil && e != fs.SkipDir {
				return e
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return visit(name, entry, err)
		}
	}
}

// Hash verifies a discovered version before and after reading it. The caller
// can reuse a private buffer across many files.
func Hash(ctx context.Context, tree *os.Root, entry Entry, buffer []byte) (string, error) {
	name, err := filepath.Localize(entry.Path)
	if err != nil {
		return "", err
	}
	info, err := tree.Lstat(name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() != entry.Size || info.ModTime().UnixNano() != entry.MTimeNS {
		return "", errors.New("file changed since discovery")
	}
	if len(buffer) == 0 {
		buffer = make([]byte, 256<<10)
	}
	return hashFile(ctx, tree, name, info, buffer)
}
