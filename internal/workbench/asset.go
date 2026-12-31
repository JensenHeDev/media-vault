package workbench

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"

	"media-vault/asset"
	"media-vault/catalog"
)

// Send small gallery pages even when each file contains a large prompt graph.
type item struct {
	member
	MTimeNS  string `json:"mtime_ns"`
	Poster   bool   `json:"poster"`
	Path     string `json:"path"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Duration int64  `json:"duration_ms"`
	Rating   int    `json:"rating"`
}

func summary(v catalog.Record) item {
	return item{member: member{v.Kind, v.SHA256, v.Size}, Path: v.Path, Width: v.Width, Height: v.Height,
		Duration: v.DurationMS, Rating: v.Rating, MTimeNS: strconv.FormatInt(v.MTimeNS, 10), Poster: v.Thumbnail != ""}
}

type detail struct {
	item
	FullPath string   `json:"full_path"`
	Tags     []string `json:"tags"`
	FPS      float64  `json:"fps"`
	Prompt   string   `json:"prompt"`
	Negative string   `json:"negative_prompt"`
	Model    string   `json:"model"`
	Sampler  string   `json:"sampler"`
	Seed     string   `json:"seed"`
	Workflow bool     `json:"has_workflow"`
	Warnings []string `json:"warnings,omitempty"`
}

// Until a digest exists the tile is tied to the discovered stat version.
// Matching size and time continue to work after the worker commits the hash.
func sameRequest(q url.Values, a asset.Asset) bool {
	return (q.Get("sha256") == "" || q.Get("sha256") == a.SHA256) &&
		(!q.Has("mtime") || q.Get("mtime") == strconv.FormatInt(a.MTimeNS, 10)) &&
		(!q.Has("size") || q.Get("size") == strconv.FormatInt(a.Size, 10))
}

func (a *App) inspect(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s, rel, release := a.resolve(q.Get("path"))
	if release == nil {
		fail(w, catalog.ErrNotFound)
		return
	}
	v, err := s.store.Inspect(rel)
	release()
	if err != nil {
		fail(w, err)
		return
	}
	if !sameRequest(q, v.Asset) {
		fail(w, catalog.ErrReplaced)
		return
	}
	name, err := filepath.Localize(v.Path)
	if err != nil || name == "." {
		fail(w, catalog.ErrNotFound)
		return
	}
	m := v.Metadata
	if r.URL.Path == "/api/workflow" {
		if m == nil || len(m.Workflow) == 0 {
			fail(w, catalog.ErrNotFound)
			return
		}
		// Preserve the original JSON, including whitespace and large integers.
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(name) + ".workflow.json"}))
		w.Header().Set("Content-Type", "application/json")
		w.Write(m.Workflow)
		return
	}
	v.Path = s.prefix + v.Path
	d := detail{
		item: summary(v), Tags: v.Tags, FPS: v.FPS, Warnings: v.Warnings,
		FullPath: filepath.Join(s.dir, name),
	}
	if m != nil {
		d.Prompt, d.Negative = m.Prompt, m.NegativePrompt
		d.Model, d.Sampler = m.Model, m.Sampler
		d.Workflow = len(m.Workflow) != 0
		if m.Seed != nil {
			d.Seed = strconv.FormatUint(*m.Seed, 10)
		}
	}
	respond(w, d)
}

func (a *App) annotate(w http.ResponseWriter, r *http.Request) {
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" {
		http.Error(w, "Expected JSON", http.StatusUnsupportedMediaType)
		return
	}
	var update struct {
		Path   string              `json:"path"`
		Digest string              `json:"sha256"`
		Tags   []string            `json:"tags"`
		Rating *int                `json:"rating"`
		Base   *catalog.Annotation `json:"base"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&update) != nil || dec.Decode(new(any)) != io.EOF ||
		update.Path == "" || len(update.Digest) != 64 || (update.Tags == nil && update.Rating == nil) {
		http.Error(w, "Invalid annotation", http.StatusBadRequest)
		return
	}
	s, rel, release := a.resolve(update.Path)
	if release == nil {
		fail(w, catalog.ErrNotFound)
		return
	}
	// resolve holds the manager read lock. A durable move intent owns its
	// annotation snapshot until the corresponding disk state is reconciled.
	if a.manager != nil {
		for _, f := range a.manager.entries {
			if f.store == s.store && f.repair {
				release()
				http.Error(w, "Move recovery pending", http.StatusLocked)
				return
			}
		}
	}
	v, err := s.store.AnnotateIfCurrent(r.Context(), rel, update.Digest, update.Tags, update.Rating, update.Base)
	release()
	if errors.Is(err, catalog.ErrAnnotationChanged) {
		http.Error(w, "Annotation changed", http.StatusPreconditionFailed)
		return
	}
	if errors.Is(err, catalog.ErrReplaced) || errors.Is(err, catalog.ErrNotFound) {
		fail(w, err)
		return
	}
	if err != nil {
		http.Error(w, "Cannot save annotation", http.StatusUnprocessableEntity)
		return
	}
	if a.manager != nil {
		a.manager.annotations.Add(1)
	}
	respond(w, map[string]any{"tags": v.Tags, "rating": v.Rating})
}
