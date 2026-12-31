package workbench

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"

	"media-vault/catalog"
	"media-vault/dedupe"
	"media-vault/scanner"
)

type cleanupTarget struct {
	File   *deleteRequest  `json:"file,omitempty"`
	Stored *restoreRequest `json:"stored,omitempty"`
	Keep   *deleteRequest  `json:"keep,omitempty"`
	Whole  string          `json:"whole,omitempty"`
}

type cleanupRequest struct {
	Action       string          `json:"action"`
	Mode         string          `json:"mode,omitempty"`
	Threshold    int             `json:"threshold,omitempty"`
	Items        []cleanupTarget `json:"items"`
	ConfirmWhole bool            `json:"confirm_whole,omitempty"`
}

type cleanupResult struct {
	Index   int        `json:"index"`
	Row     *trashItem `json:"row,omitempty"`
	Error   string     `json:"error,omitempty"`
	Code    string     `json:"code,omitempty"`
	Pending bool       `json:"pending,omitempty"`
}

func validVersion(v *deleteRequest) bool {
	if v == nil || v.Path == "" || v.Size == nil || *v.Size < 0 || len(v.Digest) != 64 {
		return false
	}
	_, err := strconv.ParseInt(v.MTime, 10, 64)
	_, digestErr := hex.DecodeString(v.Digest)
	return err == nil && digestErr == nil
}

// Validate the whole envelope before doing work. No wildcard, directory,
// or "delete whatever is currently in the trash" operation exists.
func (q cleanupRequest) valid() bool {
	live := q.Action == "trash" || q.Action == "erase"
	if !live && q.Action != "restore" && q.Action != "purge" {
		return false
	}
	if len(q.Items) == 0 || len(q.Items) > 20000 || q.Threshold < 0 || q.Threshold > 64 {
		return false
	}
	if q.Mode != "" && (!live || (q.Mode != "exact" && q.Mode != "similar")) {
		return false
	}
	whole := false
	seen := make(map[string]bool)
	for _, t := range q.Items {
		var key string
		if live {
			if t.Whole != "" {
				if q.Mode == "" || t.Keep != nil {
					return false
				}
				whole = true
			}
			if !validVersion(t.File) || t.Stored != nil || (t.Keep != nil || t.Whole != "") != (q.Mode != "") {
				return false
			}
			if t.Keep != nil && (!validVersion(t.Keep) || (q.Mode == "exact" && t.Keep.Digest != t.File.Digest)) {
				return false
			}
			key = t.File.Path
		} else {
			if t.Whole != "" || t.File != nil || t.Keep != nil || t.Stored == nil || t.Stored.Folder == "" || !validTrashID(t.Stored.ID) {
				return false
			}
			key = t.Stored.Folder + "/" + t.Stored.ID
		}
		if seen[key] {
			return false
		}
		seen[key] = true
	}
	if whole != q.ConfirmWhole {
		return false
	}
	for _, t := range q.Items {
		if t.Keep != nil && seen[t.Keep.Path] {
			return false
		}
	}
	return true
}

// For manually selected similar images the witness must belong to the
// current component, not just any different file. Protect gallery ranges
// that include all copies of an exact digest, even outside review mode.
func (a *App) planCopies(ctx context.Context, q cleanupRequest) (map[string]bool, error) {
	blocked := make(map[string]bool)
	if q.Items[0].File == nil || (q.Mode == "exact" && !q.ConfirmWhole) {
		return blocked, nil
	}
	count := map[string]int{}
	selected := map[string]bool{}
	repeated := false
	for _, t := range q.Items {
		count[t.File.Digest]++
		selected[t.File.Path] = true
		repeated = repeated || count[t.File.Digest] > 1
	}
	if q.Mode != "similar" && !repeated && !q.ConfirmWhole {
		return blocked, nil
	}
	files, err := a.fingerprints(ctx)
	if err != nil {
		return nil, err
	}
	var report dedupe.Report
	if q.Mode == "similar" {
		report, err = dedupe.Group(files, q.Threshold)
		if err != nil {
			return nil, err
		}
	}
	if q.ConfirmWhole {
		// An empty keeper is never permission to erase an arbitrary subset.
		// Bind each opt-in to the complete current group and each version.
		sets := map[string][]string{}
		if q.Mode == "exact" {
			byDigest := map[string][]string{}
			for _, v := range files {
				byDigest[v.SHA256] = append(byDigest[v.SHA256], v.Path)
			}
			for _, paths := range byDigest {
				if len(paths) > 1 {
					slices.Sort(paths)
					sets[paths[0]] = paths
				}
			}
		} else {
			for _, g := range report.Similar {
				sets[g.Paths[0]] = g.Paths
			}
		}
		members := map[string]*deleteRequest{}
		whole := map[string]string{}
		for _, t := range q.Items {
			if t.Whole != "" {
				members[t.File.Path] = t.File
				whole[t.File.Path] = t.Whole
			}
		}
		for _, v := range files {
			if t := members[v.Path]; t != nil && (v.SHA256 != t.Digest || v.Size != *t.Size || strconv.FormatInt(v.MTimeNS, 10) != t.MTime) {
				return nil, catalog.ErrReplaced
			}
		}
		validated := 0
		for id, paths := range sets {
			if whole[id] != id {
				continue
			}
			for _, p := range paths {
				if whole[p] != id {
					return nil, catalog.ErrReplaced
				}
				validated++
			}
		}
		if validated != len(whole) {
			return nil, catalog.ErrReplaced
		}
		if q.Mode == "exact" {
			return blocked, nil
		}
	}
	if q.Mode == "similar" {
		groups := map[string]int{}
		for i, group := range report.Similar {
			for _, p := range group.Paths {
				groups[p] = i + 1
			}
		}
		for _, t := range q.Items {
			if t.Whole != "" {
				continue
			}
			idx := groups[t.File.Path]
			blocked[t.File.Path] = idx == 0 || groups[t.Keep.Path] != idx
		}
		return blocked, nil
	}
	witness := map[string]*deleteRequest{}
	for _, v := range files {
		if count[v.SHA256] > 1 && !selected[v.Path] && witness[v.SHA256] == nil {
			witness[v.SHA256] = &deleteRequest{v.Path, v.SHA256, &v.Size, strconv.FormatInt(v.MTimeNS, 10)}
		}
	}
	for i, t := range q.Items {
		if count[t.File.Digest] > 1 {
			q.Items[i].Keep = witness[t.File.Digest]
			blocked[t.File.Path] = q.Items[i].Keep == nil
		}
	}
	return blocked, nil
}

// Hold each touched root until the stream completes, so watcher events
// caused by early successes cannot interrupt the rest of the batch.
type cleanupBatch struct {
	m      *manager
	held   map[*folder]bool
	rules  []string
	keeper *deleteRequest
	pin    pinnedMove
}

func (b *cleanupBatch) hold(path, root string) (*folder, error) {
	b.m.mu.Lock()
	defer b.m.mu.Unlock()
	for _, f := range b.m.entries {
		if root != f.dir && !strings.HasPrefix(path, f.prefix) {
			continue
		}
		if f.store == nil {
			break
		}
		if f.repair {
			return nil, errMovePending
		}
		if !b.held[f] {
			if f.queued || f.stopScan != nil || f.moving {
				return nil, errMoveBusy
			}
			f.moving, b.held[f] = true, true
			b.rules = b.m.prefs.Ignore
		}
		return f, nil
	}
	return nil, catalog.ErrNotFound
}

func (b *cleanupBatch) release() {
	b.pin.close()
	m := b.m
	m.mu.Lock()
	defer m.mu.Unlock()
	for f := range b.held {
		f.moving = false
		if (f.queued || f.repair) && m.ctx.Err() == nil {
			m.queue(f)
		}
	}
	m.wg.Done()
}

// Adjacent copies share one verified keeper. Keep its handle open against
// writes and renames until the last target in the group is committed.
func (b *cleanupBatch) witness(ctx context.Context, v *deleteRequest) error {
	if k := b.keeper; k != nil && v != nil && k.Path == v.Path && k.Digest == v.Digest &&
		k.MTime == v.MTime && *k.Size == *v.Size {
		return nil
	}
	b.pin.close()
	b.pin, b.keeper = pinnedMove{}, nil
	if v == nil {
		return nil
	}
	f, err := b.hold(v.Path, "")
	if err != nil {
		return errKeep
	}
	mt, _ := strconv.ParseInt(v.MTime, 10, 64)
	t, err := f.moveTarget(ctx, *v, mt, restoreRequest{})
	if err != nil || scanner.Ignored(t.Path, b.rules) {
		return errKeep
	}
	if err := b.pin.pin(ctx, f.dir, &t, false, false); err != nil {
		b.pin.close()
		b.pin = pinnedMove{}
		return errKeep
	}
	b.keeper = v
	return nil
}

func (a *App) cleanup(w http.ResponseWriter, r *http.Request) {
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" {
		http.Error(w, "Expected JSON", http.StatusUnsupportedMediaType)
		return
	}
	var q cleanupRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20))
	dec.DisallowUnknownFields()
	if dec.Decode(&q) != nil || dec.Decode(new(any)) != io.EOF || !q.valid() {
		w.Header().Set("X-Media-Error", "cleanup.invalid")
		http.Error(w, "清理范围无效，请重新选择并核对保留项或整组标记。单次上限 20,000 项、16 MB。", 400)
		return
	}
	m := a.manager
	m.mu.Lock()
	if m.ctx.Err() != nil {
		m.mu.Unlock()
		w.Header().Set("X-Media-Error", "folder.closing")
		http.Error(w, "应用正在关闭。", 503)
		return
	}
	m.wg.Add(1)
	m.mu.Unlock()
	b := cleanupBatch{m: m, held: map[*folder]bool{}}
	defer b.release()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(m.ctx, cancel)
	defer stop()
	if q.ConfirmWhole {
		for _, t := range q.Items {
			if t.Whole != "" {
				if _, err := b.hold(t.File.Path, ""); err != nil {
					code, message := cleanupFailure(err)
					w.Header().Set("X-Media-Error", "cleanup."+code)
					http.Error(w, message, 409)
					return
				}
			}
		}
	}
	blocked, err := a.planCopies(ctx, q)
	if err != nil {
		w.Header().Set("X-Media-Error", "cleanup.groups")
		http.Error(w, "无法核对重复分组，请刷新后重试。", 409)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	enc := json.NewEncoder(w)
	for i, t := range q.Items {
		if ctx.Err() != nil {
			return
		}
		var result cleanupResult
		result.Index = i
		row, err := a.cleanupOne(ctx, &b, q.Action, t, blocked)
		if err == nil {
			result.Row = &row
		} else {
			result.Code, result.Error = cleanupFailure(err)
			result.Pending = errors.Is(err, errMovePending)
		}
		if enc.Encode(result) != nil {
			return
		}
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
	}
}

func (a *App) cleanupOne(ctx context.Context, b *cleanupBatch, action string, t cleanupTarget, blocked map[string]bool) (trashItem, error) {
	var del deleteRequest
	var stored restoreRequest
	var mt int64
	if t.File != nil {
		del = *t.File
		if blocked[del.Path] {
			return trashItem{}, errKeep
		}
		mt, _ = strconv.ParseInt(del.MTime, 10, 64)
	} else {
		stored = *t.Stored
	}
	f, err := b.hold(del.Path, stored.Folder)
	if err != nil {
		return trashItem{}, err
	}
	if err := b.witness(ctx, t.Keep); err != nil {
		return trashItem{}, err
	}
	return a.changeFile(ctx, f, del, mt, stored, action == "erase" || action == "purge", b.rules)
}

func cleanupFailure(err error) (string, string) {
	switch {
	case errors.Is(err, errKeep):
		return "keeper", "无法确认保留副本。请保留至少一份可访问的文件，再刷新分组。"
	case errors.Is(err, errMovePending):
		return "pending", "状态待核对。请重扫目录，不要重复删除。"
	case errors.Is(err, errVerifiedMissing), errors.Is(err, catalog.ErrNotFound):
		return "missing", "文件或记录不存在，请刷新目录。"
	case errors.Is(err, errMoveBusy):
		return "busy", "目录正在扫描或处理文件，请稍后重试。"
	case errors.Is(err, errMoveVolume):
		return "volume", "仅支持本机 NTFS 磁盘。"
	case errors.Is(err, errMoveIgnored):
		return "ignored", "路径已被忽略，请检查扫描规则。"
	case errors.Is(err, errRestoreParent):
		return "parent", "原文件夹不存在，请先重建文件夹。"
	case errors.Is(err, os.ErrExist), errors.Is(err, catalog.ErrRestoreConflict):
		return "conflict", "原位置已有同名文件，未覆盖。"
	case errors.Is(err, catalog.ErrReplaced):
		return "changed", "文件已变化，请重扫并重新选择。"
	default:
		return "write", "无法核验或写入。请检查文件占用、权限、只读状态和链接。"
	}
}
