package catalog

import (
	"context"
	"errors"
	"os"
	"runtime"
	"sync"
	"sync/atomic"

	"media-vault/asset"
	"media-vault/scanner"
)

type job struct {
	scanner.Entry
	previous string
}

type cachedVideo struct {
	mu   sync.Mutex
	item asset.Asset
	// Discovery only. Enrichment always rechecks before copying analysis.
	posterListed bool
}

type analysis struct {
	job  job
	item asset.Asset
	err  error
}

func (s *stream) enrich(ctx context.Context, tree *os.Root, jobs []job, videos map[string]*cachedVideo) error {
	workers := s.options.Workers
	if workers <= 0 {
		workers = min(2, runtime.GOMAXPROCS(0))
	}
	workers = min(workers, 4, len(jobs))
	slots := s.options.Slots
	if slots != nil && cap(slots) == 0 {
		return errors.New("empty worker pool")
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	out := make(chan analysis, workers)
	var next atomic.Int64
	var wg sync.WaitGroup
	// Different videos can decode concurrently. Only copies of the same
	// digest wait on one another, outside all SQLite transactions.
	var videoMu sync.Mutex
	analyze := func(j job, buf []byte) (asset.Asset, error) {
		previous := j.previous
		if s.options.Scan.Verify {
			previous = ""
		}
		a, err := asset.Enrich(ctx, tree, j.Entry, previous, buf)
		if err != nil || a.Kind != asset.Video {
			return a, err
		}
		videoMu.Lock()
		v := videos[a.SHA256]
		if v == nil {
			v = &cachedVideo{}
			videos[a.SHA256] = v
		}
		videoMu.Unlock()
		v.mu.Lock()
		defer v.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return a, err
		}
		if v.item.Thumbnail != "" && s.hasThumbnail(v.item) {
			cached := v.item
			cached.Entry = a.Entry
			return cached, nil
		}
		if err := s.video(ctx, s.root, &a); err != nil {
			return a, err
		}
		if a.Thumbnail != "" && len(a.Warnings) == 0 {
			v.item = a
		}
		return a, nil
	}
	for range workers {
		wg.Go(func() {
			buf := make([]byte, 256<<10)
			for ctx.Err() == nil {
				i := int(next.Add(1) - 1)
				if i >= len(jobs) {
					return
				}
				if slots != nil {
					select {
					case slots <- struct{}{}:
					case <-ctx.Done():
						return
					}
				}
				a, err := analyze(jobs[i], buf)
				if slots != nil {
					<-slots
				}
				select {
				case out <- analysis{jobs[i], a, err}:
				case <-ctx.Done():
					return
				}
				if err != nil {
					if _, ok := scanner.AccessWarning(jobs[i].Path, false, err); !ok {
						return
					}
				}
			}
		})
	}
	go func() { wg.Wait(); close(out) }()
	const enrichmentBatch = 16
	err := consume(ctx, out, enrichmentBatch, enrichmentBatch, func(batch []analysis) error {
		paths := make([]string, 0, len(batch))
		lost := 0
		warned := false
		err := s.commit(ctx, func() error {
			for _, r := range batch {
				if err := ctx.Err(); err != nil {
					return err
				}
				j, a := r.job, r.item
				paths = append(paths, j.Path)
				if j.SHA256 == "" {
					if err := s.unstage(j.Path); err != nil {
						return err
					}
				}
				if r.err != nil {
					w, ok := scanner.AccessWarning(j.Path, false, r.err)
					if !ok {
						return r.err
					}
					s.report.Warnings = append(s.report.Warnings, w)
					warned = true
					if j.previous != "" {
						s.report.Retained = append(s.report.Retained, j.Path)
					} else {
						lost++
					}
					continue
				}
				if a.Kind == asset.Image && j.previous == a.SHA256 && !s.options.Scan.Verify {
					if err := s.db.Exec("UPDATE assets SET size=?,mtime_ns=? WHERE path=?", a.Size, a.MTimeNS, a.Path); err != nil {
						return err
					}
					continue
				}
				if j.previous != "" && j.previous != a.SHA256 {
					if err := s.remove(j.Path); err != nil {
						return err
					}
				}
				if err := s.put(a); err != nil {
					return err
				}
			}
			if warned {
				return s.saveReport(s.report)
			}
			return nil
		})
		if err != nil {
			return err
		}
		s.progress.Completed += len(batch)
		s.progress.Count -= lost
		if warned {
			paths = nil
		}
		return s.publish(true, lost > 0, paths)
	})
	stop()
	wg.Wait()
	return err
}
