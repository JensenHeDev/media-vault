package catalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"media-vault/asset"
	"media-vault/scanner"
)

const (
	Discovering = "scanning"
	Enriching   = "enriching"

	// Publish after one Windows stat batch. Keep the queue capacity and
	// subsequent transaction size independent of the initial latency target.
	firstDiscoveryBatch = 32
	discoveryBatch      = 96
)

// Progress is delivered serially after commit, outside any storage lock.
// Discovered counts this pass. Count includes still-browsable previous rows.
type Progress struct {
	revision                            int64
	added                               []string
	Phase                               string
	Count, Discovered, Completed, Total int
	Changed, TreeChanged                bool
	Paths                               []string
}

type StreamOptions struct {
	Scan    scanner.Options
	Workers int
	// A shared semaphore bounds active work across multiple desktop roots.
	Slots    chan struct{}
	Progress func(Progress) error
}

type stream struct {
	*Store
	root     string
	options  StreamOptions
	revision int64
	progress Progress
	report   asset.Snapshot
}

func (s *stream) publish(changed, tree bool, paths []string) error {
	if s.options.Progress == nil {
		return nil
	}
	p := s.progress
	p.revision = s.revision
	p.Changed, p.TreeChanged, p.Paths = changed, tree, paths
	return s.options.Progress(p)
}

// Never let a late worker replace a newer scan, including from another
// connection. Annotations do not advance revision, and are read at commit.
func (s *stream) commit(ctx context.Context, write func() error) error {
	err := s.transaction(ctx, true, func() error {
		_, rev, err := s.state()
		if err != nil {
			return err
		}
		if rev != s.revision {
			return errors.New("stale streaming scan")
		}
		if err := write(); err != nil {
			return err
		}
		return s.db.Exec("UPDATE library SET revision=revision+1")
	})
	if err == nil {
		s.revision++
	}
	return err
}

// Stream runs on the caller's background task. Only discovery can prune
// missing paths, and only after a complete, successful walk.
func Stream(ctx context.Context, path, root string, opts StreamOptions) (int, *ScanReport, error) {
	if err := ctx.Err(); err != nil {
		return 0, nil, err
	}
	if err := scanner.ValidateIgnore(opts.Scan.Ignore); err != nil {
		return 0, nil, err
	}
	db, err := Create(path, root)
	if err != nil {
		return 0, nil, err
	}
	defer db.Close()
	if err := db.indexSorts(ctx); err != nil {
		return 0, nil, err
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return 0, nil, err
	}
	defer tree.Close()
	before, err := tree.Stat(".")
	if err != nil {
		return 0, nil, err
	}
	base, err := db.discoveryIndex(ctx, opts.Scan.Verify)
	if err != nil {
		return 0, nil, err
	}
	s := stream{Store: db, root: root, options: opts, revision: base.revision}
	known, pending := base.known, base.pending
	videos, retryVideo := base.videos, base.retryVideo
	s.progress = Progress{Phase: Discovering, Count: len(known)}
	if err := s.publish(false, false, nil); err != nil {
		return 0, nil, err
	}

	listPosters := len(videos) >= discoveryBatch
	var jobs []job
	var result scanner.Result
	var walkErr error
	entries := make(chan scanner.Entry, discoveryBatch)
	walkCtx, stop := context.WithCancel(ctx)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		defer close(entries)
		result, walkErr = scanner.Discover(walkCtx, root, known, opts.Scan, func(e scanner.Entry) error {
			select {
			case entries <- e:
				return nil
			case <-walkCtx.Done():
				return walkCtx.Err()
			}
		})
	}()
	err = consume(ctx, entries, firstDiscoveryBatch, discoveryBatch, func(batch []scanner.Entry) error {
		var stage []scanner.Entry
		var restored []string
		s.progress.added = nil
		for _, e := range batch {
			previous, exists := known[e.Path]
			if !exists {
				s.progress.added = append(s.progress.added, e.Path)
			}
			if e.SHA256 == "" {
				stage = append(stage, e)
			} else {
				if pending[e.Path] {
					restored = append(restored, e.Path)
				}
				if !scanner.IsVideo(e.Path) {
					continue
				}
				if a := videos[e.SHA256]; a != nil && !retryVideo[e.Path] {
					// Leave the first publication independent of cache size.
					if listPosters && s.progress.Discovered > 0 {
						db.markPosters(ctx, videos)
						if err := ctx.Err(); err != nil {
							return err
						}
						listPosters = false
					}
					if a.posterListed || db.hasThumbnail(a.item) {
						continue
					}
				}
			}
			jobs = append(jobs, job{e, previous.SHA256})
		}
		changed := len(stage)+len(restored) > 0
		if changed {
			err := s.commit(ctx, func() error {
				for _, e := range stage {
					if err := s.stage(e); err != nil {
						return err
					}
				}
				for _, name := range restored {
					if err := s.unstage(name); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
		s.progress.Count += len(s.progress.added)
		s.progress.Discovered += len(batch)
		return s.publish(changed, len(s.progress.added) > 0, nil)
	})
	stop()
	<-finished
	s.progress.added = nil
	if err != nil {
		return 0, nil, err
	}
	if walkErr != nil {
		return 0, nil, walkErr
	}
	after, err := os.Lstat(root)
	if err != nil {
		return 0, nil, err
	}
	if !os.SameFile(before, after) {
		return 0, nil, errors.New("media root changed during discovery")
	}
	s.report.Warnings = result.Warnings
	var drop []string
	for _, name := range result.Retained {
		if pending[name] {
			drop = append(drop, name)
		}
		if known[name].SHA256 != "" {
			s.report.Retained = append(s.report.Retained, name)
		} else {
			s.progress.Count--
		}
	}
	err = s.commit(ctx, func() error {
		for _, name := range result.Removed {
			if err := ctx.Err(); err != nil {
				return err
			}
			if pending[name] {
				if err := s.unstage(name); err != nil {
					return err
				}
			}
			if known[name].SHA256 != "" {
				if err := s.remove(name); err != nil {
					return err
				}
			}
		}
		for _, name := range drop {
			if err := s.unstage(name); err != nil {
				return err
			}
		}
		return s.saveReport(s.report)
	})
	if err != nil {
		return 0, nil, err
	}
	s.progress.Count -= len(result.Removed)
	s.progress.Phase, s.progress.Total = Enriching, len(jobs)
	changed := len(drop)+len(result.Removed) > 0
	if err := s.publish(changed, changed, nil); err != nil {
		return 0, nil, err
	}
	if len(jobs) > 0 {
		slices.SortFunc(jobs, func(a, b job) int {
			if a.MTimeNS > b.MTimeNS {
				return -1
			}
			if a.MTimeNS < b.MTimeNS {
				return 1
			}
			return strings.Compare(a.Path, b.Path)
		})
		if err := s.enrich(ctx, tree, jobs, videos); err != nil {
			return 0, nil, err
		}
	}
	return s.progress.Count, Report(s.report), ctx.Err()
}

// Windows ReadDir already has file type and size. Bound enumeration by
// the number of reusable videos, even if this cache contains many orphans.
// Misses (including read errors and differently cased names) still use Lstat.
func (s *Store) markPosters(ctx context.Context, videos map[string]*cachedVideo) {
	dir, err := os.Open(s.ThumbnailDir())
	if err != nil {
		return
	}
	defer dir.Close()
	for left := len(videos); left > 0 && ctx.Err() == nil; {
		files, err := dir.ReadDir(min(128, left))
		for _, f := range files {
			digest, ok := strings.CutSuffix(f.Name(), ".webp")
			if !ok {
				continue
			}
			if v := videos[digest]; v != nil && validThumbnail(f.Info()) {
				v.posterListed = true
			}
		}
		left -= len(files)
		if err != nil || len(files) == 0 {
			return
		}
	}
}

func (s *Store) hasThumbnail(a asset.Asset) bool {
	return validThumbnail(os.Lstat(filepath.Join(s.ThumbnailDir(), a.Thumbnail)))
}

func validThumbnail(info os.FileInfo, err error) bool {
	return err == nil && info.Mode().IsRegular() && info.Size() >= 20
}

// The clock flushes a partial batch even while the next directory read or
// external video probe is stalled. Only this consumer touches the writer.
func consume[T any](ctx context.Context, in <-chan T, first, limit int, flush func([]T) error) error {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	batch := make([]T, 0, limit)
	target := first
	for {
		end := false
		select {
		case <-ctx.Done():
			return ctx.Err()
		case item, ok := <-in:
			if ok {
				batch = append(batch, item)
				if len(batch) < target {
					continue
				}
			} else {
				end = true
			}
		case <-tick.C:
		}
		if len(batch) > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := flush(batch); err != nil {
				return err
			}
			target = limit
			clear(batch)
			batch = batch[:0]
		}
		if end {
			return ctx.Err()
		}
	}
}
