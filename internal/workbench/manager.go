package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"media-vault/asset"
	"media-vault/catalog"
	"media-vault/scanner"
)

type Preferences struct {
	Language string   `json:"language"`
	Startup  bool     `json:"startup"`
	Watch    bool     `json:"watch"`
	Ignore   []string `json:"ignore"`
}

func validLanguage(lang string) bool {
	return lang == "system" || lang == "zh-CN" || lang == "en"
}

type config struct {
	Preferences
	Folders []string `json:"folders"`
}

type folderStatus struct {
	Timing     *scanTiming         `json:"timing,omitempty"`
	Discovered int                 `json:"discovered"`
	Completed  int                 `json:"completed"`
	Total      int                 `json:"total"`
	Path       string              `json:"path"`
	Count      int                 `json:"count"`
	State      string              `json:"state"`
	Problem    string              `json:"problem,omitempty"`
	Skipped    *catalog.ScanReport `json:"skipped,omitempty"`
}

type folder struct {
	source
	clock               scanClock
	status              folderStatus
	db                  string
	stopWatch, stopScan context.CancelFunc
	queued, unfinished  bool
	moving, repair      bool
}

type manager struct {
	mu                   sync.RWMutex
	home                 string
	prefs                Preferences
	entries              []*folder
	version, treeVersion int64
	changes              []changeBatch
	discovery, slots     chan struct{}
	annotations          atomic.Int64
	background           func() error
	ctx                  context.Context
	cancel               context.CancelFunc
	wg                   sync.WaitGroup
	work                 chan struct{}
	pick                 func() ([]string, error)
	picking              bool
	quit                 func()
}

func OpenDesktop(home string, pick func() ([]string, error), quit func()) (*App, error) {
	if err := os.MkdirAll(home, 0700); err != nil {
		return nil, err
	}
	home, err := filepath.EvalSymlinks(home)
	if err != nil || !filepath.IsAbs(home) {
		return nil, errors.New("无法打开应用数据目录")
	}
	cfg := config{Preferences: Preferences{Startup: true, Watch: true, Ignore: defaultIgnore()}}
	data, err := os.ReadFile(filepath.Join(home, "folders.json"))
	if err == nil {
		// Existing profiles predate language selection and used Chinese.
		cfg.Language = "zh-CN"
		if err := json.Unmarshal(data, &cfg); err != nil {
			return nil, errors.New("目录配置损坏，请检查 folders.json")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if !validLanguage(cfg.Language) {
		cfg.Language = "system"
	}
	if cfg.Ignore == nil {
		cfg.Ignore = defaultIgnore()
	}
	if err := validateRules(cfg.Ignore); err != nil {
		return nil, err
	}
	m := &manager{home: home, prefs: cfg.Preferences, work: make(chan struct{}, 1), pick: pick, quit: quit,
		discovery: make(chan struct{}, 2), slots: make(chan struct{}, 2)}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	for _, path := range cfg.Folders {
		if !m.allowed(path) {
			m.close()
			return nil, errors.New("目录配置中存在无效或重叠路径")
		}
		f := m.newFolder(path)
		m.entries = append(m.entries, f)
	}
	m.mu.Lock()
	for _, f := range m.entries {
		m.watch(f)
		if m.prefs.Startup || f.store == nil || f.unfinished || f.repair {
			m.queue(f)
		}
	}
	m.wg.Add(1)
	go m.worker()
	m.mu.Unlock()
	app := newApp()
	app.manager = m
	return app, nil
}

func (m *manager) close() error {
	m.mu.Lock()
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	var err error
	for _, f := range m.entries {
		if f.store != nil {
			err = errors.Join(err, f.store.Close())
		}
	}
	m.entries = nil
	return err
}

func (m *manager) newFolder(path string) *folder {
	f := &folder{source: source{dir: path, prefix: prefix(path)}, db: filepath.Join(m.home, asset.RootID(path)+".db")}
	f.status = folderStatus{Path: path, State: "ready"}
	store, err := catalog.OpenIndex(f.db, path)
	if err == nil {
		f.store = store
		f.unfinished, _ = store.HasPending(m.ctx)
		intents, readErr := store.Trash(m.ctx, true)
		f.repair = readErr != nil || len(intents) > 0
		if count, report, err := store.InventoryStatus(m.ctx); err == nil {
			f.status.Count, f.status.Skipped = count, report
		}
	}
	if problem := rootProblem(path); problem != "" {
		f.status.State, f.status.Problem = "offline", problem
	}
	return f
}

// Metadata may be readable even when listing the root is denied.
func rootProblem(path string) string {
	err := checkDirectory(path)
	if err == nil {
		var dir *os.File
		dir, err = os.Open(path)
		if err == nil {
			defer dir.Close()
			_, err = dir.ReadDir(1)
			if err == nil || errors.Is(err, io.EOF) {
				return ""
			}
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		return "root_missing"
	}
	if errors.Is(err, os.ErrPermission) {
		return "root_denied"
	}
	return "root_unavailable"
}

func validPath(path string) bool {
	return filepath.IsAbs(path) && !strings.HasPrefix(filepath.ToSlash(path), "//") &&
		!strings.ContainsAny(path[len(filepath.VolumeName(path)):], ":\x00") && filepath.Clean(path) == path
}

// Reject links at every level, including when a saved root comes back online.
func checkDirectory(path string) error {
	if !validPath(path) {
		return os.ErrInvalid
	}
	base := filepath.VolumeName(path) + string(filepath.Separator)
	for part := range strings.SplitSeq(strings.TrimPrefix(path, base), string(filepath.Separator)) {
		base = filepath.Join(base, part)
		info, err := os.Lstat(base)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return os.ErrInvalid
		}
	}
	return nil
}

func overlap(a, b string) bool {
	a, b = strings.ToLower(prefix(a)), strings.ToLower(prefix(b))
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

func (m *manager) allowed(path string) bool {
	if !validPath(path) || overlap(path, m.home) {
		return false
	}
	for _, f := range m.entries {
		if overlap(path, f.dir) {
			return false
		}
	}
	return true
}

// Persist to a sibling temporary file first. Publish in-memory changes only
// after the replacement succeeds.
func (m *manager) save(entries []*folder, prefs Preferences) error {
	cfg := config{Preferences: prefs, Folders: []string{}}
	for _, f := range entries {
		cfg.Folders = append(cfg.Folders, f.dir)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(m.home, "folders-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if closeErr := file.Close(); err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	return os.Rename(file.Name(), filepath.Join(m.home, "folders.json"))
}

func (m *manager) add(path string) error {
	path = filepath.Clean(strings.Trim(strings.TrimSpace(path), "\""))
	if checkDirectory(path) != nil {
		return &folderError{code: "folder.access", message: "请选择可访问的本机文件夹，不能使用快捷方式或目录链接。"}
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil || !m.allowed(path) {
		return &folderError{code: "folder.overlap", message: "文件夹已添加，或与已有目录、应用数据目录重叠。"}
	}
	f := m.newFolder(path)
	list := append(slices.Clone(m.entries), f)
	if err := m.save(list, m.prefs); err != nil {
		if f.store != nil {
			f.store.Close()
		}
		return &folderError{code: "folder.write", message: "无法保存目录设置，请检查写入权限。"}
	}
	m.entries = list
	m.advance(true, nil)
	m.watch(f)
	m.queue(f)
	return nil
}

func (m *manager) remove(i int) error {
	f := m.entries[i]
	if f.moving {
		return &folderError{code: "folder.removeBusy", message: "正在处理文件，请稍后再移除目录。"}
	}
	list := slices.Delete(slices.Clone(m.entries), i, i+1)
	if err := m.save(list, m.prefs); err != nil {
		return &folderError{code: "folder.persist", message: "无法保存目录设置。"}
	}
	m.entries = list
	m.advance(true, nil)
	if f.stopWatch != nil {
		f.stopWatch()
	}
	if f.stopScan != nil {
		f.stopScan()
	}
	if f.store != nil {
		f.store.Close()
	}
	return nil
}

// Coalesce notifications arriving during the same pass. A large video's
// extraction must never hold up initial discovery in another library.
func (m *manager) queue(f *folder) {
	f.queued = true
	if f.stopScan != nil || f.moving {
		return
	}
	f.status.State = "queued"
	f.status.Timing = nil
	select {
	case m.work <- struct{}{}:
	default:
	}
}

func (m *manager) worker() {
	defer m.wg.Done()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-m.work:
		}
		m.mu.Lock()
		for _, f := range m.entries {
			if !f.queued || f.stopScan != nil || f.moving {
				continue
			}
			ctx, cancel := context.WithCancel(m.ctx)
			f.stopScan, f.queued = cancel, false
			rules := m.prefs.Ignore
			m.wg.Go(func() {
				defer cancel()
				m.scan(ctx, f, rules)
			})
		}
		m.mu.Unlock()
	}
}

func (m *manager) scan(ctx context.Context, f *folder, rules []string) {
	var count int
	var report *catalog.ScanReport
	var err error
	discovering := false
	release := func() {
		if discovering {
			<-m.discovery
			discovering = false
		}
	}
	select {
	case m.discovery <- struct{}{}:
		discovering = true
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err == nil {
		m.mu.Lock()
		f.clock = scanClock{started: time.Now()}
		f.status.Timing = nil
		f.status.State, f.status.Problem, f.status.Skipped = catalog.Discovering, "", nil
		f.status.Discovered, f.status.Completed, f.status.Total = 0, 0, 0
		m.mu.Unlock()
		err = checkDirectory(f.dir)
	}
	// A transient failure opening an existing index at startup must not let
	// discovery prune a file before its move journal has been checked.
	if err == nil && f.store == nil {
		if _, statErr := os.Lstat(f.db); !errors.Is(statErr, os.ErrNotExist) {
			m.mu.Lock()
			if err = ctx.Err(); err == nil {
				f.store, err = catalog.OpenIndex(f.db, f.dir)
				if err == nil {
					f.repair = true
					m.advance(true, nil)
				}
			}
			m.mu.Unlock()
		}
	}
	if err == nil && f.repair {
		err = m.recoverMoves(ctx, f)
	}
	if err == nil {
		count, report, err = catalog.Stream(ctx, f.db, f.dir, catalog.StreamOptions{
			Scan: scanner.Options{Ignore: rules}, Slots: m.slots,
			Progress: func(p catalog.Progress) error {
				committed := time.Now()
				if p.Phase == catalog.Enriching {
					release()
				}
				m.mu.Lock()
				defer m.mu.Unlock()
				if err := ctx.Err(); err != nil {
					return err
				}
				if f.clock.firstBatch.IsZero() && p.Discovered > 0 {
					f.clock.firstBatch = committed
				}
				if f.clock.listed.IsZero() && p.Phase == catalog.Enriching {
					f.clock.listed = committed
				}
				if f.store == nil {
					store, err := catalog.OpenIndex(f.db, f.dir)
					if err != nil {
						return err
					}
					f.store = store
					p.Changed, p.TreeChanged = true, true
				}
				f.store.ApplyProgress(p)
				f.status.State, f.status.Count = p.Phase, p.Count
				f.status.Discovered, f.status.Completed, f.status.Total = p.Discovered, p.Completed, p.Total
				if p.Changed {
					for i := range p.Paths {
						p.Paths[i] = f.prefix + p.Paths[i]
					}
					m.advance(p.TreeChanged, p.Paths)
				}
				return nil
			},
		})
	}
	finished := time.Now()
	release()
	var problem string
	if err != nil && ctx.Err() == nil {
		problem = rootProblem(f.dir)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil || !slices.Contains(m.entries, f) {
		return
	}
	f.stopScan = nil
	f.clock.finished = finished
	f.status.Problem = problem
	if err == nil {
		f.status.Count, f.status.State, f.status.Skipped = count, "ready", report
		f.status.Timing = f.snapshot(finished).Timing
	} else if problem != "" {
		f.status.State = "offline"
	} else {
		f.status.State = "error"
		if f.repair {
			f.status.Problem = "move_pending"
		} else if errors.Is(err, os.ErrPermission) {
			f.status.Problem = "index_denied"
		}
	}
	if f.queued {
		m.queue(f)
	}
}
