package workbench

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"media-vault/catalog"
	"media-vault/scanner"
)

const trashDir = ".media-vault-trash"

func validTrashID(id string) bool {
	_, err := hex.DecodeString(id)
	return len(id) == 32 && err == nil && id == strings.ToLower(id)
}

func validTrashPath(rel string) bool {
	name, err := filepath.Localize(rel)
	if err != nil || name == "." || strings.ContainsAny(rel, "\\:\x00") || !scanner.IsMedia(rel) {
		return false
	}
	for part := range strings.SplitSeq(rel, "/") {
		// Some Windows versions accept DOS device names with extensions.
		base, _, _ := strings.Cut(part, ".")
		base = strings.ToUpper(strings.TrimRight(base, " "))
		switch base {
		case "NUL", "CON", "PRN", "AUX", "CONIN$", "CONOUT$":
			return false
		}
		if (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && strings.Contains("123456789¹²³", base[3:]) && len([]rune(base)) == 4 {
			return false
		}
		if strings.TrimRight(part, ". ") != part || strings.EqualFold(part, trashDir) || strings.ContainsAny(part, "<>\"|?*") {
			return false
		}
	}
	return true
}

type trashItem struct {
	ID        string `json:"id"`
	Folder    string `json:"folder"`
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	DeletedMS int64  `json:"deleted_ms"`
	Pending   bool   `json:"pending,omitempty"`
	Operation string `json:"operation,omitempty"`
	Kind      string `json:"kind,omitempty"`
}

func trashSummary(f *folder, t catalog.TrashEntry) trashItem {
	kind := "image"
	if scanner.IsVideo(t.Path) {
		kind = "video"
	}
	return trashItem{ID: t.ID, Folder: f.dir, Path: f.prefix + t.Path, Size: t.Size, DeletedMS: t.DeletedMS, Kind: kind}
}

func (a *App) trashList(w http.ResponseWriter, r *http.Request) {
	m := a.manager
	items := []trashItem{}
	m.mu.RLock()
	for _, f := range m.entries {
		if f.store == nil {
			continue
		}
		rows, err := f.store.Trash(r.Context(), false)
		if err != nil {
			m.mu.RUnlock()
			fail(w, err)
			return
		}
		for _, t := range rows {
			items = append(items, trashSummary(f, t))
		}
		if f.repair {
			pending, err := f.store.Trash(r.Context(), true)
			if err != nil {
				m.mu.RUnlock()
				fail(w, err)
				return
			}
			for _, t := range pending {
				row := trashSummary(f, t)
				row.Pending = true
				row.Operation = t.State
				items = append(items, row)
			}
		}
	}
	m.mu.RUnlock()
	slices.SortFunc(items, func(a, b trashItem) int {
		return cmp.Compare(b.DeletedMS, a.DeletedMS)
	})
	respond(w, items)
}

type deleteRequest struct {
	Path   string `json:"path"`
	Digest string `json:"sha256"`
	Size   *int64 `json:"size"`
	MTime  string `json:"mtime_ns"`
}
type restoreRequest struct {
	Folder string `json:"folder"`
	ID     string `json:"id"`
}

var (
	errVerifiedMissing = errors.New("verified parent but no file")
	errKeep            = errors.New("no verified copy to keep")
	errMoveBusy        = errors.New("scan or move in progress")
	errMoveIgnored     = errors.New("ignored by current preferences")
	errMoveVolume      = errors.New("unsupported media volume")
	errMovePending     = errors.New("index recovery required")
	errRestoreParent   = errors.New("original parent missing")
)

func (a *App) moveAsset(w http.ResponseWriter, r *http.Request) {
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" {
		http.Error(w, "Expected JSON", http.StatusUnsupportedMediaType)
		return
	}
	var del deleteRequest
	var restore restoreRequest
	restoring := r.URL.Path == "/api/restore"
	var body any = &del
	if restoring {
		body = &restore
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(body) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "请求格式无效。", 400)
		return
	}
	mtime, e := strconv.ParseInt(del.MTime, 10, 64)
	_, digestErr := hex.DecodeString(del.Digest)
	if restoring && (!validTrashID(restore.ID) || restore.Folder == "") ||
		!restoring && (del.Path == "" || del.Size == nil || *del.Size < 0 || e != nil || digestErr != nil || len(del.Digest) != 64) {
		http.Error(w, "素材版本不完整，请重新打开。", 400)
		return
	}
	result, err := a.move(r.Context(), del, mtime, restore)
	switch {
	case err == nil:
		respond(w, result)
	case errors.Is(err, errMoveVolume):
		http.Error(w, "为确保可恢复，删除和恢复仅支持本机 NTFS 磁盘。", 422)
	case errors.Is(err, errMoveBusy):
		http.Error(w, "该目录正在扫描或处理文件，请稍后重试。", 423)
	case errors.Is(err, errRestoreParent):
		http.Error(w, "原文件夹已不存在，请先在原位置重建该文件夹，再点恢复。", 409)
	case errors.Is(err, errMoveIgnored):
		http.Error(w, "原路径已被忽略，请先调整扫描规则。", 422)
	case errors.Is(err, errMovePending):
		http.Error(w, "索引同步中断，请重新扫描该目录并查看「最近删除」。", 503)
	case errors.Is(err, catalog.ErrNotFound):
		http.Error(w, "素材或目录已移除，请刷新后重试。", 404)
	case errors.Is(err, os.ErrExist), errors.Is(err, catalog.ErrRestoreConflict):
		http.Error(w, "目标已有同名文件，未覆盖。请先移走冲突文件并重扫目录。", 409)
	case errors.Is(err, catalog.ErrReplaced):
		http.Error(w, "文件版本已改变，请重扫目录并重新确认。", 409)
	default:
		http.Error(w, "操作失败。请检查文件和目录是否存在、可写且未被占用，不能使用链接。", 500)
	}
}

func (a *App) move(ctx context.Context, del deleteRequest, mtime int64, restore restoreRequest) (trashItem, error) {
	m := a.manager
	m.mu.Lock()
	var f *folder
	for _, candidate := range m.entries {
		if restore.Folder == candidate.dir || strings.HasPrefix(del.Path, candidate.prefix) {
			f = candidate
			break
		}
	}
	if f == nil || f.store == nil || m.ctx.Err() != nil {
		m.mu.Unlock()
		return trashItem{}, catalog.ErrNotFound
	}
	if f.repair {
		m.mu.Unlock()
		return trashItem{}, errMovePending
	}
	if f.queued || f.stopScan != nil || f.moving {
		m.mu.Unlock()
		return trashItem{}, errMoveBusy
	}
	f.moving = true
	m.wg.Add(1)
	rules := m.prefs.Ignore
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		f.moving = false
		if (f.queued || f.repair) && m.ctx.Err() == nil {
			m.queue(f)
		}
		m.mu.Unlock()
		m.wg.Done()
	}()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(m.ctx, cancel)
	defer stop()
	return a.changeFile(ctx, f, del, mtime, restore, false, rules)
}

func (a *App) changeFile(ctx context.Context, f *folder, del deleteRequest, mtime int64, restore restoreRequest, permanent bool, rules []string) (trashItem, error) {
	m := a.manager
	t, err := f.moveTarget(ctx, del, mtime, restore)
	if err != nil {
		return trashItem{}, err
	}
	if !(permanent && restore.ID != "") && scanner.Ignored(t.Path, rules) {
		return trashItem{}, errMoveIgnored
	}
	var p pinnedMove
	defer p.close()
	restoring := restore.ID != ""
	if permanent {
		t.State = "erase"
		if restoring {
			t.State = "purge"
		}
	}
	if err := p.pin(ctx, f.dir, &t, restoring, !permanent); err != nil {
		return trashItem{}, err
	}
	// Hashing holds no manager or DB lock. From the intent through commit
	// block new reads/edits and publish one coherent inventory revision.
	m.mu.Lock()
	defer m.mu.Unlock()
	if f.repair {
		return trashItem{}, errMovePending
	}
	prepare, resolve, perform := f.store.PrepareMove, f.store.ResolveMove, p.rename
	if permanent {
		prepare, resolve, perform = f.store.PreparePurge, f.store.ResolvePurge, p.erase
	}
	if err := prepare(ctx, t); err != nil {
		return trashItem{}, err
	}
	moved := false
	count, err := resolve(context.Background(), t, true, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := perform()
		moved = err == nil || p.disposed
		return err
	})
	if err != nil {
		if !moved {
			if _, rollback := resolve(context.Background(), t, false, nil); rollback == nil {
				return trashItem{}, err
			}
		}
		f.repair = true
		return trashItem{}, errMovePending
	}
	if t.State == "purge" {
		return trashSummary(f, t), nil
	}
	f.status.Count = count
	m.advance(true, nil)
	a.previews.drop(t.SHA256)
	if f.status.Skipped != nil || f.status.State != "ready" {
		f.queued = true
	}
	return trashSummary(f, t), nil
}

// A crash can leave an intent on either side of the rename. Never move a
// file during recovery. Only reconcile the index after verifying the exact
// file identity and contents on disk. An unrelated replacement cannot win.
func (m *manager) recoverMoves(ctx context.Context, f *folder) error {
	pending, err := f.store.Trash(ctx, true)
	if err != nil {
		return err
	}
	for _, t := range pending {
		var p pinnedMove
		if t.State == "erase" || t.State == "purge" {
			err := p.pin(ctx, f.dir, &t, t.State == "purge", false)
			gone := errors.Is(err, errVerifiedMissing)
			if err != nil && !gone {
				p.close()
				return err
			}
			m.mu.Lock()
			count, err := f.store.ResolvePurge(ctx, t, gone, nil)
			if err == nil && gone && t.State == "erase" {
				f.status.Count = count
				m.advance(true, nil)
			}
			m.mu.Unlock()
			p.close()
			if err != nil {
				return err
			}
			continue
		}
		inTrash := p.pin(ctx, f.dir, &t, true, false) == nil
		if !inTrash {
			p.close()
			p = pinnedMove{}
			if err := p.pin(ctx, f.dir, &t, false, false); err != nil {
				p.close()
				return err
			}
		}
		m.mu.Lock()
		if ctx.Err() != nil {
			m.mu.Unlock()
			p.close()
			return ctx.Err()
		}
		moved := inTrash == (t.State == "deleting")
		count, err := f.store.ResolveMove(ctx, t, moved, nil)
		if err == nil && moved {
			f.status.Count = count
			m.advance(true, nil)
		}
		m.mu.Unlock()
		p.close()
		if err != nil {
			return err
		}
	}
	m.mu.Lock()
	f.repair = false
	m.mu.Unlock()
	return nil
}

func (f *folder) moveTarget(ctx context.Context, del deleteRequest, mtime int64, restore restoreRequest) (catalog.TrashEntry, error) {
	if restore.ID != "" {
		t, err := f.store.StoredItem(ctx, restore.ID)
		if err != nil {
			return catalog.TrashEntry{}, err
		}
		t.State = "restoring"
		return t, nil
	}
	rel := strings.TrimPrefix(del.Path, f.prefix)
	if !validTrashPath(rel) {
		return catalog.TrashEntry{}, catalog.ErrNotFound
	}
	v, err := f.store.Media(rel)
	if err != nil {
		return catalog.TrashEntry{}, err
	}
	if v.SHA256 != del.Digest || v.Size != *del.Size || v.MTimeNS != mtime {
		return catalog.TrashEntry{}, catalog.ErrReplaced
	}
	var id [16]byte
	rand.Read(id[:])
	return catalog.TrashEntry{Entry: v.Entry, ID: hex.EncodeToString(id[:]), DeletedMS: time.Now().UnixMilli(), State: "deleting"}, nil
}
