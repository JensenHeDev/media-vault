package workbench

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"media-vault/catalog"
	"media-vault/scanner"
)

func defaultIgnore() []string {
	return []string{".git/", "node_modules/", "__pycache__/", "Cache/", "Apps/", "VoiceStudio/", "*.tmp"}
}

func validateRules(rules []string) error {
	if len(rules) > 256 {
		return &folderError{code: "folder.tooMany", message: "忽略规则最多 256 条。"}
	}
	for i, rule := range rules {
		if len(rule) > 512 || strings.TrimSpace(rule) == "" || strings.IndexFunc(rule, unicode.IsControl) >= 0 ||
			scanner.ValidateIgnore([]string{rule}) != nil {
			return &folderError{code: "folder.pattern", rule: i + 1, message: "第 " + strconv.Itoa(i+1) + " 条忽略规则无效，请检查路径和通配符。"}
		}
	}
	return nil
}

// A gap or membership change asks the client to reconcile its loaded range.
// For ordinary enrichment polls keep only the last 32 batches of paths.
type changeBatch []string

func (m *manager) advance(tree bool, paths []string) {
	m.version++
	if tree {
		m.treeVersion++
	}
	if tree || len(paths) == 0 {
		m.changes = nil
		return
	}
	if len(m.changes) == 32 {
		m.changes = slices.Delete(m.changes, 0, 1)
	}
	m.changes = append(m.changes, paths)
}

// Keep the text response for older readers. UI behavior uses stable identifiers.
type folderError struct {
	code, message string
	rule          int
}

func (e *folderError) Error() string { return e.message }

type folderAction struct {
	Action      string       `json:"action"`
	Path        string       `json:"path"`
	Preferences *Preferences `json:"preferences"`
}

// SetBackground installs the only visibility control available to the UI.
// Restoration is a Windows event from a second launch.
func (a *App) SetBackground(fn func() error) { a.manager.background = fn }

type folderList struct {
	FirstPage   *galleryPage   `json:"first_page,omitempty"`
	LaunchMS    int64          `json:"launch_ms,omitempty"`
	TreeVersion int64          `json:"tree_version"`
	Updates     []string       `json:"updates,omitempty"`
	Defaults    []string       `json:"defaults,omitempty"`
	Annotations int64          `json:"annotations"`
	Version     int64          `json:"version"`
	Folders     []folderStatus `json:"folders"`
	Preferences Preferences    `json:"preferences"`
}

func (a *App) folders(w http.ResponseWriter, r *http.Request) {
	m := a.manager
	result := folderList{Folders: []folderStatus{}, LaunchMS: a.launchMS}
	if m != nil {
		m.mu.RLock()
		result.Preferences, result.Version = m.prefs, m.version
		result.Annotations = m.annotations.Load()
		result.TreeVersion, result.Defaults = m.treeVersion, defaultIgnore()
		if since, err := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64); err == nil && since >= 0 && since < m.version && m.version-since <= int64(len(m.changes)) {
			for _, batch := range m.changes[len(m.changes)-int(m.version-since):] {
				result.Updates = append(result.Updates, batch...)
			}
		}
		now := time.Now()
		for _, f := range m.entries {
			result.Folders = append(result.Folders, f.snapshot(now))
		}
		m.mu.RUnlock()

		// Read the revision before the page so a concurrent commit can
		// never be missed by the next poll. Do not re-enter sources under
		// the manager lock. A failed hint falls back to normal browsing.
		if len(result.Folders) > 0 && r.URL.Query().Get("initial") == "1" && !r.URL.Query().Has("since") {
			result.FirstPage, _ = a.page(r.Context(), "", catalog.Filter{}, galleryPageSize)
		}
	}
	respond(w, result)
}

func (a *App) manage(w http.ResponseWriter, r *http.Request) {
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" {
		http.Error(w, "Expected JSON", http.StatusUnsupportedMediaType)
		return
	}
	var action folderAction
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&action) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}
	m := a.manager
	switch action.Action {
	case "background":
		if m.background == nil || action.Path != "" || action.Preferences != nil {
			http.Error(w, "无效的窗口操作。", http.StatusBadRequest)
			return
		}
		if err := m.background(); err != nil {
			w.Header().Set("X-Media-Error", "folder.window")
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		respond(w, map[string]bool{"ok": true})
		return
	case "pick":
		m.mu.Lock()
		if m.picking || m.pick == nil || m.ctx.Err() != nil {
			m.mu.Unlock()
			w.Header().Set("X-Media-Error", "folder.picker")
			http.Error(w, "请先关闭已打开的文件夹选择窗口。", http.StatusConflict)
			return
		}
		m.picking = true
		m.mu.Unlock()
		paths, err := m.pick()
		m.mu.Lock()
		m.picking = false
		m.mu.Unlock()
		if err != nil {
			w.Header().Set("X-Media-Error", "folder.manual")
			http.Error(w, "无法打开系统选择器，请手动输入文件夹路径。", http.StatusUnprocessableEntity)
			return
		}
		respond(w, map[string]any{"paths": paths})
		return
	case "quit":
		respond(w, map[string]bool{"closed": true})
		m.quit()
		return
	}
	if err := m.change(action); err != nil {
		var detail *folderError
		if errors.As(err, &detail) {
			w.Header().Set("X-Media-Error", detail.code)
			if detail.rule > 0 {
				w.Header().Set("X-Media-Rule", strconv.Itoa(detail.rule))
			}
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	a.folders(w, r)
}

func (m *manager) change(action folderAction) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return &folderError{code: "folder.closing", message: "媒体库正在关闭。"}
	}
	switch action.Action {
	case "add":
		return m.add(action.Path)
	case "preferences":
		if action.Preferences == nil {
			break
		}
		p := *action.Preferences
		if p.Language == "" {
			p.Language = m.prefs.Language
		}
		if !validLanguage(p.Language) {
			return &folderError{code: "folder.language", message: "无效的界面语言。"}
		}
		if p.Ignore == nil {
			p.Ignore = m.prefs.Ignore
		}
		if err := validateRules(p.Ignore); err != nil {
			return err
		}
		rulesChanged := !slices.Equal(m.prefs.Ignore, p.Ignore)
		if rulesChanged && slices.ContainsFunc(m.entries, func(f *folder) bool { return f.moving }) {
			return &folderError{code: "folder.busy", message: "正在处理文件，请稍后再修改扫描规则。"}
		}
		if err := m.save(m.entries, p); err != nil {
			return &folderError{code: "folder.save", message: "无法保存偏好设置。"}
		}
		watchChanged := m.prefs.Watch != p.Watch
		m.prefs = p
		for _, f := range m.entries {
			if watchChanged {
				m.watch(f)
			}
			if rulesChanged && f.stopScan != nil {
				f.stopScan()
			}
			if rulesChanged || (watchChanged && p.Watch) {
				m.queue(f)
			}
		}
		return nil
	case "scan", "remove":
		for i, f := range m.entries {
			if action.Path == f.dir {
				if action.Action == "remove" {
					return m.remove(i)
				}
				m.queue(f)
				return nil
			}
		}
		return &folderError{code: "folder.removed", message: "文件夹已移除，请刷新。"}
	case "scanAll":
		for _, f := range m.entries {
			m.queue(f)
		}
		return nil
	}
	return &folderError{code: "folder.invalid", message: "无效的目录操作。"}
}
