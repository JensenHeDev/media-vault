//go:build windows && (amd64 || arm64)

package workbench

import (
	"math"
	"testing"
	"time"

	"media-vault/catalog"
)

func TestScanClockPhases(t *testing.T) {
	start := time.Now()
	f := folder{status: folderStatus{State: "queued", Count: 999}}
	if f.snapshot(start).Timing != nil {
		t.Fatal("queued scan should not have elapsed time")
	}
	f.clock = scanClock{started: start, firstBatch: start.Add(50 * time.Millisecond)}
	f.status.State = catalog.Discovering
	f.status.Discovered = 100
	live := f.snapshot(start.Add(time.Second / 4)).Timing
	if live == nil || live.FirstBatchMS != 50 || live.ElapsedMS != 250 || live.DiscoveryRate != 400 || live.Rate != 400 || live.FinishedMS != 0 {
		t.Fatal("wrong discovery sample", live)
	}
	f.clock.listed = start.Add(time.Second / 2)
	f.status.State = catalog.Enriching
	f.status.Total, f.status.Completed = 80, 10
	live = f.snapshot(start.Add(2 * time.Second)).Timing
	if live.DiscoveryMS != 500 || live.DiscoveryRate != 200 || live.Rate != 15 {
		t.Fatal("pending files counted as completed", live)
	}
	f.status.State, f.status.Count = "ready", 101
	f.status.Skipped = &catalog.ScanReport{Retained: 3}
	f.clock.finished = start.Add(4 * time.Second)
	final := f.snapshot(start.Add(time.Hour)).Timing
	if final.ElapsedMS != 4000 || final.Rate != 24.5 || final.DiscoveryRate != 200 || final.FinishedMS != f.clock.finished.UnixMilli() {
		t.Fatal("finished scan kept running or retained items included", final)
	}
	if f.snapshot(start.Add(2*time.Hour)).Timing.ElapsedMS != final.ElapsedMS {
		t.Fatal("poll mutated timing")
	}
	f.status.State = "queued"
	if f.snapshot(start).Timing != nil {
		t.Fatal("old data leaked into queued scan")
	}
	if itemsPerSecond(1, 0) != 0 || itemsPerSecond(0, time.Second) != 0 {
		t.Fatal("invalid rate")
	}
}

func TestDesktopScanTiming(t *testing.T) {
	app, err := OpenDesktop(t.TempDir(), nil, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	launch := time.Now().Add(-time.Second)
	app.SetLaunchTime(launch)
	f := fixture{Handler: app.Handler(host)}
	f.call(t, 200, "POST", "/api/folders", `{"action":"preferences","preferences":{}}`)
	root := t.TempDir()
	mediaFolder(t, root)
	slots := app.manager.slots
	for range cap(slots) {
		slots <- struct{}{}
	}
	f.manage(t, 200, "add", root)
	a := f.waitFolders(t, "enriching")
	first := a.Folders[0].Timing
	if a.LaunchMS != launch.UnixMilli() || first == nil || first.FirstBatchMS <= 0 || first.FirstBatchMS > first.DiscoveryMS || first.ElapsedMS < first.DiscoveryMS || first.Rate != 0 {
		t.Fatal("missing live metrics", first)
	}
	time.Sleep(25 * time.Millisecond)
	b := f.waitFolders(t, "enriching")
	if b.Folders[0].Timing.ElapsedMS <= first.ElapsedMS || a.Version != b.Version || b.Folders[0].Timing.DiscoveryMS != first.DiscoveryMS {
		t.Fatal("metrics should advance without additional commits")
	}
	for range cap(slots) {
		<-slots
	}
	finished := f.waitFolders(t, "ready").Folders[0].Timing
	if finished == nil || finished.FinishedMS == 0 || finished.ElapsedMS <= first.ElapsedMS || math.Abs(finished.Rate*finished.ElapsedMS-1000) > 0.001 {
		t.Fatal("invalid finished metrics", finished)
	}
	if next := f.waitFolders(t, "ready").Folders[0].Timing; *next != *finished {
		t.Fatal("idle polling changed final metrics")
	}
	f.manage(t, 200, "scan", root)
	cached := f.waitFolders(t, "ready").Folders[0]
	if cached.Timing.StartedMS <= finished.StartedMS || cached.Total != 0 || cached.Timing.Rate <= 0 || cached.Timing.DiscoveryMS <= 0 {
		t.Fatal("unchanged rescan did not replace metrics")
	}
	f.manage(t, 200, "add", t.TempDir())
	empty := f.waitFolders(t, "ready", "ready").Folders[1].Timing
	if empty == nil || empty.ElapsedMS <= 0 || empty.FirstBatchMS != 0 || empty.Rate != 0 {
		t.Fatal("invalid empty scan metrics")
	}
}
