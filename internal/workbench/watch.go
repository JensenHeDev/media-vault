package workbench

import (
	"context"
	"os"
	"slices"
	"time"
)

func (m *manager) watch(f *folder) {
	if f.stopWatch != nil {
		f.stopWatch()
		f.stopWatch = nil
	}
	if !m.prefs.Watch {
		return
	}
	ctx, stop := context.WithCancel(m.ctx)
	f.stopWatch = stop
	m.wg.Add(1)
	// Subscribe before the first scan so that files arriving during import
	// cannot fall between the inventory walk and the start of monitoring.
	w := subscribe(f.dir)
	var identity os.FileInfo
	if w != nil {
		identity, _ = os.Stat(f.dir)
	}
	go func() {
		defer m.wg.Done()
		defer func() {
			if w != nil {
				w.close()
			}
		}()
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		var due, first time.Time
		retry := time.Now().Add(4 * time.Second)
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-tick.C:
				if w != nil {
					changed, lost := w.poll()
					// A notification on the subtree can miss a rename of
					// the watched root itself or a disconnected device.
					if !now.Before(retry) {
						info, err := os.Lstat(f.dir)
						lost = lost || err != nil || identity == nil || !os.SameFile(identity, info)
						retry = now.Add(4 * time.Second)
					}
					if lost {
						w.close()
						w = nil
						retry = now.Add(4 * time.Second)
					}
					if changed || lost {
						if first.IsZero() {
							first = now
						}
						due = now.Add(time.Second)
						if lost || now.Sub(first) >= 8*time.Second {
							due = now
						}
					}
				} else if !now.Before(retry) {
					w = subscribe(f.dir)
					// Retry offline volumes, and use a slower rescan fallback
					// where recursive change notifications are unavailable.
					retry = now.Add(4 * time.Second)
					if w != nil {
						identity, _ = os.Stat(f.dir)
						due = now
					} else if checkDirectory(f.dir) == nil {
						due = now
						retry = now.Add(time.Minute)
					}
				}
				if due.IsZero() || now.Before(due) {
					continue
				}
				m.mu.Lock()
				if ctx.Err() == nil && slices.Contains(m.entries, f) {
					m.queue(f)
				}
				m.mu.Unlock()
				due, first = time.Time{}, time.Time{}
			}
		}
	}()
}
