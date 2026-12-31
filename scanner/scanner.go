// Package scanner builds read-only, incremental inventories of local media.
package scanner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Entry identifies a regular file by its slash-separated path relative to root.
type Entry struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	MTimeNS int64  `json:"mtime_ns"`
	SHA256  string `json:"sha256"`
}

type Options struct {
	// Ignore contains case-sensitive path.Match globs. A bare pattern matches
	// basenames at any depth. A slash anchors the pattern to the root, except
	// for a trailing slash, which restricts it to directories. A ** component
	// matches zero or more components. Matching directories are pruned.
	Ignore []string
	// Verify rehashes even when size and modification time are unchanged.
	Verify bool
}

type Result struct {
	Entries  []Entry   `json:"entries"`
	Removed  []string  `json:"removed"`
	Retained []string  `json:"retained,omitempty"`
	Warnings []Warning `json:"warnings,omitempty"`
	Hashed   int       `json:"hashed"`
	Reused   int       `json:"reused"`
}

// Scan returns entries and removed paths in lexical order. Previous is keyed
// by Entry.Path. Removed includes paths excluded by the current filters.
// Inaccessible descendants produce warnings. Their previous paths are retained
// separately from verified entries. A fatal error invalidates the whole result.
func Scan(ctx context.Context, root string, previous map[string]Entry, opts Options) (Result, error) {
	return scan(ctx, root, previous, opts, nil)
}

// Discover emits basic records in traversal order, without reading file contents.
// A nonempty digest comes only from a reusable previous fingerprint. Deletions
// are authoritative only after a successful return.
func Discover(ctx context.Context, root string, previous map[string]Entry, opts Options, visit func(Entry) error) (Result, error) {
	if visit == nil {
		return Result{}, errors.New("scanner: missing discovery callback")
	}
	return scan(ctx, root, previous, opts, visit)
}

func scan(ctx context.Context, root string, previous map[string]Entry, opts Options, visit func(Entry) error) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	rules, err := compileIgnore(opts.Ignore)
	if err != nil {
		return Result{}, err
	}
	if root == "" {
		return Result{}, errors.New("scanner: empty root")
	}
	root = filepath.Clean(root)
	initial, err := os.Lstat(root)
	if err != nil {
		return Result{}, err
	}
	if !initial.IsDir() || initial.Mode()&os.ModeSymlink != 0 {
		return Result{}, errors.New("scanner: root must be a directory, not a symbolic link")
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return Result{}, err
	}
	defer tree.Close()
	current, err := tree.Stat(".")
	if err != nil {
		return Result{}, err
	}
	if !os.SameFile(initial, current) {
		return Result{}, errors.New("scanner: root changed while opening")
	}

	result := Result{Entries: make([]Entry, 0, len(previous)), Removed: []string{}}
	matched := 0
	var buffer []byte
	skip := func(name string, dir bool, err error) error {
		w, ok := AccessWarning(name, dir, err)
		if !ok {
			return err
		}
		result.Warnings = append(result.Warnings, w)
		if dir {
			return fs.SkipDir
		}
		return nil
	}
	// Only this goroutine consumes results. Callbacks, warnings and the
	// removal set must follow traversal order, regardless of stat latency.
	consume := func(name, local string, info fs.FileInfo, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return skip(name, false, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("scanner: file type changed for %q", name)
		}
		old, found := previous[name]
		entry := Entry{Path: name, Size: info.Size(), MTimeNS: info.ModTime().UnixNano()}
		if !opts.Verify && found && reusable(old, entry) {
			entry.SHA256 = old.SHA256
			result.Reused++
		} else if visit == nil {
			if buffer == nil {
				buffer = make([]byte, 256*1024)
			}
			entry.SHA256, err = hashFile(ctx, tree, local, info, buffer)
			if err != nil {
				return skip(name, false, fmt.Errorf("scanner: hash %q: %w", name, err))
			}
			result.Hashed++
		}
		if visit != nil {
			if err := visit(entry); err != nil {
				return err
			}
		}
		// The streaming consumer owns new records. Only old paths are
		// needed here for the final missing/retained classification.
		if visit == nil || found {
			result.Entries = append(result.Entries, entry)
		}
		if found {
			matched++
		}
		return nil
	}
	var batch []fileStat
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		statKnown(ctx, tree, batch)
		for _, f := range batch {
			if err := consume(f.name, f.local, f.info, f.err); err != nil {
				return err
			}
		}
		batch = batch[:0]
		return nil
	}
	walk := func(name string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			if err := flush(); err != nil {
				return err
			}
			return skip(name, d != nil && d.IsDir(), walkErr)
		}
		if name == "." {
			return nil
		}
		if d.IsDir() {
			if d.Type() != fs.ModeDir || rules.match(name, true) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !IsMedia(name) || rules.match(name, false) {
			return nil
		}

		local, err := filepath.Localize(name)
		if err != nil {
			if earlier := flush(); earlier != nil {
				return earlier
			}
			return fmt.Errorf("scanner: invalid path %q: %w", name, err)
		}
		if visit != nil && runtime.GOOS == "windows" {
			// Windows enumeration includes size and write time for new files.
			// Keep root-relative Lstat for known paths to detect new locks.
			if _, known := previous[name]; known {
				batch = append(batch, fileStat{name: name, local: local})
				if len(batch) == 32 {
					return flush()
				}
				return nil
			}
			if err := flush(); err != nil {
				return err
			}
			info, err := d.Info()
			return consume(name, local, info, err)
		}
		info, err := tree.Lstat(local)
		return consume(name, local, info, err)
	}
	if visit == nil {
		err = fs.WalkDir(tree.FS(), ".", walk)
	} else {
		err = walkBatches(tree, ".", nil, walk)
		if err == nil {
			err = flush()
		}
	}
	if err != nil {
		return Result{}, err
	}
	if matched < len(previous) {
		// Only allocate a removal set when some previous paths are missing.
		remaining := make(map[string]struct{}, len(previous))
		for name := range previous {
			remaining[name] = struct{}{}
		}
		for _, e := range result.Entries {
			delete(remaining, e.Path)
		}
		result.classifyMissing(remaining, rules)
		slices.Sort(result.Retained)
	}
	if visit == nil {
		slices.SortFunc(result.Entries, func(a, b Entry) int { return strings.Compare(a.Path, b.Path) })
	} else {
		result.Entries = nil
	}
	slices.Sort(result.Removed)
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	return result, nil
}

func reusable(old, current Entry) bool {
	if old.Path != current.Path || old.Size != current.Size || old.MTimeNS != current.MTimeNS ||
		len(old.SHA256) != sha256.Size*2 {
		return false
	}
	for _, c := range old.SHA256 {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func sameVersion(a, b fs.FileInfo) bool {
	return b.Mode().IsRegular() && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func hashFile(ctx context.Context, tree *os.Root, name string, expected fs.FileInfo, buffer []byte) (string, error) {
	file, err := tree.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !sameVersion(expected, opened) {
		return "", errors.New("file changed before reading")
	}

	digest := sha256.New()
	var read int64
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := file.Read(buffer)
		read += int64(n)
		if read > expected.Size() {
			return "", errors.New("file grew while reading")
		}
		digest.Write(buffer[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	// Check the name again to catch replacement as well as in-place edits.
	latest, err := tree.Lstat(name)
	if err != nil {
		return "", err
	}
	if read != expected.Size() || !sameVersion(opened, latest) {
		return "", errors.New("file changed while reading")
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// IsVideo reports whether name has a supported video extension.
func IsVideo(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".mp4", ".m4v", ".mov", ".mkv", ".webm", ".avi", ".mpg", ".mpeg", ".mpe",
		".mts", ".m2ts", ".ts", ".flv", ".wmv", ".asf", ".3gp", ".3g2", ".ogv",
		".vob", ".mxf", ".m2v", ".f4v", ".rm", ".rmvb":
		return true
	}
	return false
}

// IsMedia includes indexed formats without a native preview decoder.
func IsMedia(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".jpe", ".jfif", ".png", ".apng", ".gif", ".bmp", ".tif",
		".tiff", ".webp", ".avif", ".heif", ".heic", ".jxl", ".dng", ".cr2", ".cr3",
		".nef", ".arw", ".raf", ".rw2", ".orf", ".pef", ".srw", ".raw":
		return true
	}
	return IsVideo(name)
}
