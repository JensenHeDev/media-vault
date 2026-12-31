package workbench

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"media-vault/asset"
	"media-vault/catalog"
)

// One database per media root keeps all existing path, annotation and scan
// invariants local to the catalog. Only desktop responses qualify paths.
type source struct {
	store       *catalog.Store
	root        *os.Root // pinned for single-root CLI sessions
	dir, prefix string
}

// Keep the store open through the DB lookup only, never through a video
// stream or a CPU-heavy similarity comparison.
func (a *App) sources() ([]source, func()) {
	if a.manager == nil {
		return []source{a.source}, func() {}
	}
	m := a.manager
	m.mu.RLock()
	list := make([]source, 0, len(m.entries))
	for _, f := range m.entries {
		if f.store != nil {
			list = append(list, f.source)
		}
	}
	return list, m.mu.RUnlock
}

func (a *App) resolve(key string) (source, string, func()) {
	list, release := a.sources()
	for _, s := range list {
		if rel, ok := strings.CutPrefix(key, s.prefix); ok {
			return s, rel, release
		}
	}
	release()
	return source{}, "", nil
}

func (s source) open(v asset.Asset) (*os.File, error) {
	root := s.root
	if root == nil {
		if err := checkDirectory(s.dir); err != nil {
			return nil, err
		}
		var err error
		root, err = os.OpenRoot(s.dir)
		if err != nil {
			return nil, err
		}
		defer root.Close()
	}
	return openRegular(root, v.Path, &v)
}

type treeRoot struct {
	Folder string                            `json:"folder"`
	Name   string                            `json:"name"`
	Counts map[string]catalog.DirectoryCount `json:"counts"`
}

func (a *App) tree(w http.ResponseWriter, r *http.Request) {
	list, release := a.sources()
	roots := make([]treeRoot, 0, len(list))
	for _, s := range list {
		counts, err := s.store.DirectoryStats(r.Context())
		if err != nil {
			release()
			fail(w, err)
			return
		}
		root := treeRoot{Name: filepath.Base(s.dir), Counts: counts}
		if a.manager != nil {
			root.Folder = s.dir
		}
		roots = append(roots, root)
	}
	release()
	respond(w, roots)
}

func (a *App) facets(ctx context.Context) (catalog.Facets, error) {
	list, release := a.sources()
	defer release()
	all := catalog.Facets{Tags: []string{}, Models: []string{}}
	for _, s := range list {
		f, err := s.store.Facets(ctx)
		if err != nil {
			return all, err
		}
		all.Images += f.Images
		all.Videos += f.Videos
		all.Tags = append(all.Tags, f.Tags...)
		all.Models = append(all.Models, f.Models...)
	}
	slices.Sort(all.Tags)
	slices.Sort(all.Models)
	all.Tags = slices.Compact(all.Tags)
	all.Models = slices.Compact(all.Models)
	return all, nil
}

func (a *App) gallery(ctx context.Context, folder string, filter catalog.Filter) ([]catalog.Record, error) {
	list, release := a.sources()
	defer release()
	if folder == "" && filter.Sort != "" && len(list) > 1 {
		return sortedGallery(ctx, list, filter)
	}
	var out []catalog.Record
	for _, s := range list {
		if folder != "" && folder != s.dir {
			continue
		}
		rows, skip, err := s.store.GalleryPage(ctx, filter)
		if err != nil {
			return nil, err
		}
		for i := range rows {
			rows[i].Path = s.prefix + rows[i].Path
		}
		out = append(out, rows...)
		filter.Offset = skip
		filter.Limit -= len(rows)
		if filter.Limit == 0 {
			break
		}
	}
	return out, nil
}

func (a *App) revision() (int64, error) {
	if a.manager == nil {
		return a.store.Revision()
	}
	a.manager.mu.RLock()
	defer a.manager.mu.RUnlock()
	return a.manager.version, nil
}

func (a *App) fingerprints(ctx context.Context) ([]asset.Asset, error) {
	list, release := a.sources()
	defer release()
	var all []asset.Asset
	for _, s := range list {
		items, err := s.store.Fingerprints(ctx)
		if err != nil {
			return nil, err
		}
		for i := range items {
			items[i].Path = s.prefix + items[i].Path
		}
		all = append(all, items...)
	}
	return all, nil
}

func prefix(dir string) string {
	return strings.TrimSuffix(filepath.ToSlash(dir), "/") + "/"
}
