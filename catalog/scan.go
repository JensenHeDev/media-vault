package catalog

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"media-vault/asset"
	"media-vault/media"
	"media-vault/scanner"
)

// Scan keeps the previous revision visible during hashing and video processing.
// A failed scan may leave unreferenced, content-addressed cache files, but no
// partial set of search results. Never delete a source or an old thumbnail.
func Scan(ctx context.Context, path, root string, opts scanner.Options) (asset.Snapshot, error) {
	var empty asset.Snapshot
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	s, err := Create(path, root)
	if err != nil {
		return empty, err
	}
	defer s.Close()
	base, err := s.Previous(ctx)
	if err != nil {
		return empty, err
	}
	next, err := asset.Scan(ctx, root, &base.Snapshot, opts)
	if err != nil {
		return empty, err
	}
	if err := s.videos(ctx, root, base.Snapshot.Assets, &next, opts.Verify); err != nil {
		return empty, err
	}
	if err := s.Replace(ctx, base, next); err != nil {
		return empty, err
	}
	return next, nil
}

// Sync updates the desktop index without materializing prior prompt graphs.
func Sync(ctx context.Context, path, root string) (int, *ScanReport, error) {
	return Stream(ctx, path, root, StreamOptions{})
}

func (s *Store) ThumbnailDir() string { return s.path + ".thumbs" }

func (s *Store) videos(ctx context.Context, root string, old []asset.Asset, next *asset.Snapshot, verify bool) error {
	cache := map[string]*asset.Asset{}
	if !verify {
		for i := range old {
			a := &old[i]
			if a.Kind == asset.Video && a.Thumbnail == a.SHA256+".webp" && len(a.Warnings) == 0 && a.PHash != "" {
				cache[a.SHA256] = a
			}
		}
	}
	retained := next.Retained
	dropped := false
	for i := range next.Assets {
		a := &next.Assets[i]
		if a.Kind != asset.Video {
			continue
		}
		if _, skip := slices.BinarySearch(retained, a.Path); skip {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if v, ok := cache[a.SHA256]; ok {
			if s.hasThumbnail(*v) {
				entry := a.Entry
				*a = *v
				a.Entry = entry
				continue
			}
		}
		if err := s.video(ctx, root, a); err != nil {
			w, ok := scanner.AccessWarning(a.Path, false, err)
			if !ok {
				return fmt.Errorf("analyze %q: %w", a.Path, err)
			}
			next.Warnings = append(next.Warnings, w)
			// Previous reads rows in path order. Restore annotations only
			// with the original fingerprint, never a partially analyzed one.
			j, found := slices.BinarySearchFunc(old, a.Path, func(v asset.Asset, path string) int {
				return strings.Compare(v.Path, path)
			})
			if found {
				next.Retained = append(next.Retained, a.Path)
				*a = old[j]
			} else {
				*a = asset.Asset{}
				dropped = true
			}
			continue
		}
		if len(a.Warnings) == 0 && a.Thumbnail != "" {
			cache[a.SHA256] = a
		}
	}
	if dropped {
		next.Assets = slices.DeleteFunc(next.Assets, func(a asset.Asset) bool { return a.Path == "" })
	}
	if len(next.Retained) != len(retained) {
		slices.Sort(next.Retained)
	}
	return nil
}

func (s *Store) video(ctx context.Context, root string, a *asset.Asset) error {
	name, err := filepath.Localize(a.Path)
	if err != nil {
		return err
	}
	full := filepath.Join(root, name)
	before, err := os.Lstat(full)
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() || before.Size() != a.Size || before.ModTime().UnixNano() != a.MTimeNS {
		return errors.New("video changed before analysis")
	}
	v, err := media.Analyze(ctx, full)
	if err != nil {
		return err
	}
	// External decoders suppress OS errors. Check whether access was lost
	// during analysis before treating a failed decode as a format warning.
	if len(v.Warnings) > 0 {
		file, err := os.OpenInRoot(root, name)
		if err != nil {
			return err
		}
		file.Close()
	}
	after, err := os.Lstat(full)
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return errors.New("video changed during analysis")
	}
	a.Width, a.Height, a.DurationMS, a.FPS = v.Width, v.Height, v.DurationMS, v.FPS
	a.PHash, a.DHash, a.Warnings = v.PHash, v.DHash, v.Warnings
	if len(v.WebP) > 0 {
		thumb := a.SHA256 + ".webp"
		if err := s.saveThumbnail(thumb, v.WebP); err != nil {
			a.Warnings = append(a.Warnings, "thumbnail_write_failed")
		} else {
			a.Thumbnail = thumb
		}
	}
	return ctx.Err()
}

func (s *Store) saveThumbnail(name string, data []byte) error {
	dir := s.ThumbnailDir()
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("invalid thumbnail directory")
	}
	tree, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer tree.Close()
	tmp := rand.Text() + ".tmp"
	f, err := tree.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer tree.Remove(tmp)
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return tree.Rename(tmp, name)
}
