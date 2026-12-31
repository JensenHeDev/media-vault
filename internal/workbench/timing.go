package workbench

import "time"

// All scan intervals use the monotonic readings in time.Time. The wall
// clock is used only to identify a run and align the desktop with WebView2.
type scanClock struct {
	started, firstBatch, listed, finished time.Time
}

type scanTiming struct {
	StartedMS     int64   `json:"started_ms"`
	FinishedMS    int64   `json:"finished_ms,omitempty"`
	ElapsedMS     float64 `json:"elapsed_ms"`
	FirstBatchMS  float64 `json:"first_batch_ms,omitempty"`
	DiscoveryMS   float64 `json:"discovery_ms,omitempty"`
	DiscoveryRate float64 `json:"discovery_rate"`
	Rate          float64 `json:"rate"`
}

func milliseconds(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func itemsPerSecond(n int, d time.Duration) float64 {
	if d <= 0 || n <= 0 {
		return 0
	}
	return float64(n) / d.Seconds()
}

// Snapshot under manager.mu. A poll never changes the underlying run or
// the library revision, even while progress is stalled on a large file.
func (f *folder) snapshot(now time.Time) folderStatus {
	v := f.status
	c := f.clock
	// Finished metrics describe the scan, even if a later move changes Count.
	if v.Timing != nil || c.started.IsZero() || v.State == "queued" {
		return v
	}
	t := scanTiming{StartedMS: c.started.UnixMilli()}
	if !c.finished.IsZero() {
		now = c.finished
		t.FinishedMS = now.UnixMilli()
	}
	elapsed := now.Sub(c.started)
	t.ElapsedMS = milliseconds(elapsed)
	if !c.firstBatch.IsZero() {
		t.FirstBatchMS = milliseconds(c.firstBatch.Sub(c.started))
	}
	discovery := elapsed
	if !c.listed.IsZero() {
		discovery = c.listed.Sub(c.started)
		t.DiscoveryMS = milliseconds(discovery)
	}
	t.DiscoveryRate = itemsPerSecond(v.Discovered, discovery)
	// During enrichment only cached and completed items count as processed.
	// Successful totals exclude retained rows from inaccessible directories.
	done := v.Discovered - v.Total + v.Completed
	if v.State == "ready" {
		done = v.Count
		if v.Skipped != nil {
			done -= v.Skipped.Retained
		}
	}
	t.Rate = itemsPerSecond(done, elapsed)
	v.Timing = &t
	return v
}

// SetLaunchTime is invoked before the desktop starts serving requests.
func (a *App) SetLaunchTime(start time.Time) { a.launchMS = start.UnixMilli() }
