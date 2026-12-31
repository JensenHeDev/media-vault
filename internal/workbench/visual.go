package workbench

import (
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"media-vault/asset"
	"media-vault/catalog"
	"media-vault/scanner"
)

// A selection is a bounded snapshot of the current filters, never a query
// executed during deletion. Refuse partial lists after an index change.
func (a *App) freezeSelection(w http.ResponseWriter, r *http.Request, folder string, filter catalog.Filter) {
	annotations := a.manager.annotations.Load()
	start, err := a.revision()
	if err != nil {
		fail(w, err)
		return
	}
	rows := []item{}
	skipped := 0
	for {
		page, err := a.page(r.Context(), folder, filter, 499)
		if err != nil {
			fail(w, err)
			return
		}
		for _, v := range page.Items {
			if v.Digest == "" {
				skipped++
				continue
			}
			rows = append(rows, v)
			if len(rows) > 20000 {
				http.Error(w, "超过 20,000 项，请缩小筛选范围。", 413)
				return
			}
		}
		if !page.More {
			break
		}
		filter.Offset += len(page.Items)
	}
	if end, err := a.revision(); err != nil || end != start || a.manager.annotations.Load() != annotations {
		http.Error(w, "索引已变化，请重新选择。", 409)
		return
	}
	respond(w, struct {
		Items   []item `json:"items"`
		Skipped int    `json:"skipped"`
	}{rows, skipped})
}

// Never open the original pathname: it may have been reused. A registered
// ID and the matching library are the only inputs accepted here.
func (a *App) storedMedia(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id := q.Get("id")
	if len(q) != 2 || !validTrashID(id) || len(q["id"]) != 1 || len(q["folder"]) != 1 {
		fail(w, catalog.ErrNotFound)
		return
	}
	m := a.manager
	m.mu.RLock()
	var src source
	for _, f := range m.entries {
		if f.dir == q.Get("folder") && !f.repair && !f.moving && f.store != nil {
			src = f.source
			break
		}
	}
	if src.store == nil {
		m.mu.RUnlock()
		fail(w, catalog.ErrNotFound)
		return
	}
	t, err := src.store.StoredItem(r.Context(), id)
	if err != nil || !validTrashPath(t.Path) || t.Identity == "" || len(t.SHA256) != 64 {
		m.mu.RUnlock()
		fail(w, catalog.ErrNotFound)
		return
	}
	if r.URL.Path == "/api/trash/info" {
		info, err := src.store.StoredDetails(r.Context(), t)
		m.mu.RUnlock()
		if err != nil {
			fail(w, err)
			return
		}
		respond(w, map[string]any{"width": info.Width, "height": info.Height, "duration_ms": info.DurationMS, "rating": info.Rating, "tags": info.Tags})
		return
	}
	m.mu.RUnlock()
	typ := formats[strings.ToLower(filepath.Ext(t.Path))]
	video := scanner.IsVideo(t.Path)
	preview := r.URL.Path == "/api/trash/preview"
	if typ == "" && !(video && preview) {
		http.Error(w, "Unsupported format", 415)
		return
	}
	p := pinnedMove{readOnly: true, posterOnly: video && preview}
	defer p.close()
	if err := p.pin(r.Context(), src.dir, &t, true, false); err != nil {
		fail(w, catalog.ErrReplaced)
		return
	}
	v := asset.Asset{Entry: t.Entry, Thumbnail: t.SHA256 + ".webp"}
	if preview && video {
		file, err := src.thumbnail(v)
		if err != nil {
			fail(w, catalog.ErrNotFound)
			return
		}
		defer file.Close()
		w.Header().Set("Content-Type", "image/webp")
		http.ServeContent(w, r, v.Thumbnail, time.Time{}, file)
		return
	}
	if _, err := p.file.Seek(0, 0); err != nil {
		fail(w, err)
		return
	}
	if preview {
		if v.Size > 64<<20 {
			http.Error(w, "Preview too large", 413)
			return
		}
		switch typ {
		case "image/png", "image/apng", "image/gif", "image/jpeg":
			a.preview(w, r, p.file, v)
			return
		}
	}
	w.Header().Set("Content-Type", typ)
	http.ServeContent(w, r, v.Path, time.Time{}, p.file)
}
