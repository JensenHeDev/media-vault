// Package workbench implements the embedded desktop library and its local handlers.
package workbench

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"media-vault/asset"
	"media-vault/catalog"
	"media-vault/dedupe"
)

//go:embed static
var site embed.FS

type App struct {
	source
	launchMS int64
	manager  *manager
	decoders chan struct{}
	previews previewCache
	reports  reportCache
}

func Open(db, dir string) (*App, error) {
	store, err := catalog.OpenLibrary(db, dir)
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		store.Close()
		return nil, err
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		store.Close()
		return nil, err
	}
	app := newApp()
	app.source = source{store: store, root: root, dir: abs}
	return app, nil
}

func newApp() *App {
	return &App{
		decoders: make(chan struct{}, 1),
		previews: previewCache{limit: 32 << 20},
		reports:  reportCache{busy: make(chan struct{}, 1)},
	}
}

func (a *App) Close() error {
	if a.manager != nil {
		return a.manager.close()
	}
	return errors.Join(a.root.Close(), a.store.Close())
}

func (a *App) Handler(host string) http.Handler {
	mux := http.NewServeMux()
	// The first mime.TypeByExtension call enumerates the Windows registry.
	// These embedded files have known types, independent of file associations.
	serve := func(path, file, contentType string) {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", contentType)
			http.ServeFileFS(w, r, site, "static/"+file)
		})
	}
	serve("/{$}", "index.html", "text/html; charset=utf-8")
	serve("/app.css", "app.css", "text/css; charset=utf-8")
	serve("/mark.svg", "mark.svg", "image/svg+xml")
	serve("/notices.txt", "notices.txt", "text/plain; charset=utf-8")
	for _, file := range []string{"app.js", "i18n.js", "locales/en.js", "locales/zh-CN.js", "view.js", "folders.js", "timing.js", "tree.js", "review.js", "trash.js", "selection.js", "visual.js", "strategy.js", "plan.js"} {
		serve("/"+file, file, "text/javascript; charset=utf-8")
	}
	mux.HandleFunc("GET /api/library", a.library)
	mux.HandleFunc("GET /api/tree", a.tree)
	mux.HandleFunc("GET /api/folders", a.folders)
	if a.manager != nil {
		mux.HandleFunc("POST /api/folders", a.manage)
		mux.HandleFunc("GET /api/trash", a.trashList)
		mux.HandleFunc("GET /api/trash/preview", a.storedMedia)
		mux.HandleFunc("GET /api/trash/media", a.storedMedia)
		mux.HandleFunc("GET /api/trash/info", a.storedMedia)
		mux.HandleFunc("GET /api/selection", a.search)
		mux.HandleFunc("POST /api/trash", a.moveAsset)
		mux.HandleFunc("POST /api/restore", a.moveAsset)
		mux.HandleFunc("POST /api/cleanup", a.cleanup)
	}
	mux.HandleFunc("GET /api/assets", a.search)
	mux.HandleFunc("GET /api/asset", a.inspect)
	mux.HandleFunc("PATCH /api/asset", a.annotate)
	mux.HandleFunc("GET /api/workflow", a.inspect)
	mux.HandleFunc("GET /api/duplicates", a.duplicates)
	mux.HandleFunc("GET /api/media", a.media)
	mux.HandleFunc("GET /api/preview", a.media)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; frame-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		origin, from := r.Header.Get("Origin"), r.Header.Get("Sec-Fetch-Site")
		if r.Host != host || (origin != "" && origin != "http://"+host) ||
			(from != "" && from != "none" && from != "same-origin") ||
			((r.Method == http.MethodPatch || r.Method == http.MethodPost) && origin == "") {
			http.Error(w, "Local requests only", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func respond(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(data)
}

func fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		http.Error(w, "Asset unavailable", http.StatusNotFound)
	case errors.Is(err, catalog.ErrReplaced):
		http.Error(w, "Reload the asset", http.StatusConflict)
	default:
		http.Error(w, "Library unavailable", http.StatusInternalServerError)
	}
}

func (a *App) library(w http.ResponseWriter, r *http.Request) {
	f, err := a.facets(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	respond(w, f)
}

func number(r *http.Request, key string, fallback, low, high int) (int, bool) {
	v := r.URL.Query()
	if !v.Has(key) {
		return fallback, true
	}
	n, err := strconv.Atoi(v.Get(key))
	return n, err == nil && n >= low && n <= high
}

const galleryPageSize = 48

type galleryPage struct {
	Items []item `json:"items"`
	More  bool   `json:"more"`
}

func (a *App) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, l := number(r, "limit", galleryPageSize, 1, 100)
	offset, o := number(r, "offset", 0, 0, 1<<31-1)
	stars, s := number(r, "rating", 0, 0, 5)
	kind := asset.Kind(q.Get("kind"))
	maxDuration, maxDurationOK := number(r, "duration_max_ms", 0, 0, 365*24*60*60*1000)
	minDuration, minDurationOK := number(r, "duration_min_ms", 0, 0, 365*24*60*60*1000)
	durationFilter := q.Has("duration_max_ms") || q.Has("duration_min_ms")
	dir := q.Get("dir")
	if dir != "" && (!fs.ValidPath(dir) || dir == "." || strings.ContainsAny(dir, "\\\x00:") || (a.manager != nil && q.Get("folder") == "")) {
		http.Error(w, "Invalid directory", http.StatusBadRequest)
		return
	}
	sortBy := q.Get("sort")
	if sortBy != "" && sortBy != "mtime" && sortBy != "size" && sortBy != "name" && sortBy != "duration_asc" && sortBy != "duration_desc" {
		http.Error(w, "Invalid sort", http.StatusBadRequest)
		return
	}
	query := q.Get("q")
	if !l || !o || !s || !maxDurationOK || !minDurationOK ||
		(durationFilter && ((q.Has("duration_max_ms") && maxDuration < 1) || (q.Has("duration_min_ms") && minDuration < 1))) ||
		(durationFilter && kind == asset.Image) || (kind != "" && kind != asset.Image && kind != asset.Video) ||
		len(query) > 4096 || len(strings.Fields(query)) > 64 || strings.ContainsRune(query, 0) {
		http.Error(w, "Invalid search", http.StatusBadRequest)
		return
	}
	if durationFilter && kind == "" {
		kind = asset.Video
	}
	filter := catalog.Filter{
		Sort: sortBy, Directory: dir, Query: query, Tag: q.Get("tag"), Model: q.Get("model"), Kind: kind,
		MinRating: stars, Offset: offset,
	}
	if q.Has("duration_min_ms") {
		value := int64(minDuration)
		filter.MinDurationMS = &value
	}
	if q.Has("duration_max_ms") {
		value := int64(maxDuration)
		filter.BeforeDurationMS = &value
	}
	if !basicFilters(&filter) {
		http.Error(w, "Invalid file filter", http.StatusBadRequest)
		return
	}
	if r.URL.Path == "/api/selection" {
		filter.Offset = 0
		a.freezeSelection(w, r, q.Get("folder"), filter)
		return
	}
	page, err := a.page(r.Context(), q.Get("folder"), filter, limit)
	if err != nil {
		fail(w, err)
		return
	}
	respond(w, page)
}

func (a *App) page(ctx context.Context, folder string, filter catalog.Filter, limit int) (*galleryPage, error) {
	filter.Limit = limit + 1
	results, err := a.gallery(ctx, folder, filter)
	if err != nil {
		return nil, err
	}
	items := make([]item, min(len(results), limit))
	for i := range items {
		items[i] = summary(results[i])
	}
	return &galleryPage{Items: items, More: len(results) > limit}, nil
}

func (a *App) duplicates(w http.ResponseWriter, r *http.Request) {
	threshold, ok := number(r, "threshold", 6, 0, 64)
	if !ok {
		http.Error(w, "Invalid threshold", http.StatusBadRequest)
		return
	}
	data, err := a.duplicateJSON(r, threshold)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Write(data)
}

// Serialize expensive grouping, but never hold a database lock while computing
// distances or writing a response. A completed rescan changes the revision.
func (a *App) duplicateJSON(r *http.Request, threshold int) ([]byte, error) {
	c := &a.reports
	select {
	case c.busy <- struct{}{}:
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
	defer func() { <-c.busy }()
	revision, err := a.revision()
	if err != nil {
		return nil, err
	}
	var annotations int64
	if a.manager != nil {
		annotations = a.manager.annotations.Load()
	}
	if c.data != nil && c.revision == revision && c.annotations == annotations && c.threshold == threshold {
		return c.data, nil
	}
	items, err := a.fingerprints(r.Context())
	if err != nil {
		return nil, err
	}
	report, err := dedupe.Group(items, threshold)
	if err != nil {
		return nil, err
	}
	type versionedMember struct {
		item
		Tags []string `json:"tags,omitempty"`
	}
	members := map[string]versionedMember{}
	for _, group := range report.Exact {
		for _, p := range group.Paths {
			members[p] = versionedMember{}
		}
	}
	for _, group := range report.Similar {
		for _, p := range group.Paths {
			members[p] = versionedMember{}
		}
	}
	for _, file := range items {
		if _, ok := members[file.Path]; ok {
			members[file.Path] = versionedMember{item: summary(catalog.Record{Asset: file})}
		}
	}
	if len(members) > 0 {
		sources, release := a.sources()
		for _, s := range sources {
			err = s.store.ReviewMetadata(r.Context(), func(v catalog.Record) {
				key := s.prefix + v.Path
				if dst, ok := members[key]; ok && dst.Digest == v.SHA256 {
					dst.Width, dst.Height, dst.Duration, dst.Poster = v.Width, v.Height, v.DurationMS, v.Thumbnail != ""
					dst.Rating, dst.Tags = v.Rating, v.Tags
					members[key] = dst
				}
			})
			if err != nil {
				release()
				return nil, err
			}
		}
		release()
	}
	data, err := json.Marshal(struct {
		dedupe.Report
		Members map[string]versionedMember `json:"members"`
	}{report, members})
	if err == nil && len(data) <= 8<<20 {
		c.revision, c.threshold, c.data, c.annotations = revision, threshold, data, annotations
	}
	return data, err
}

type member struct {
	Kind   asset.Kind `json:"kind"`
	Digest string     `json:"sha256"`
	Size   int64      `json:"size"`
}
