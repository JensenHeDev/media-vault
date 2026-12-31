package catalog

import (
	"context"
	"encoding/json"

	"media-vault/asset"
	"media-vault/internal/sqlite"
	"media-vault/scanner"
)

// ScanReport bounds the data kept by the desktop and sent on every poll.
// The scan snapshot itself carries the complete list of relative paths.
type ScanReport struct {
	DeniedDirs  int               `json:"denied_dirs"`
	DeniedFiles int               `json:"denied_files"`
	BusyDirs    int               `json:"busy_dirs"`
	BusyFiles   int               `json:"busy_files"`
	Retained    int               `json:"retained"`
	Warnings    []scanner.Warning `json:"warnings"`
}

func Report(s asset.Snapshot) *ScanReport {
	if len(s.Warnings) == 0 {
		return nil
	}
	r := &ScanReport{Retained: len(s.Retained)}
	for _, w := range s.Warnings {
		switch {
		case w.Reason == scanner.FileBusy && w.Directory:
			r.BusyDirs++
		case w.Reason == scanner.FileBusy:
			r.BusyFiles++
		case w.Directory:
			r.DeniedDirs++
		default:
			r.DeniedFiles++
		}
		if len(r.Warnings) < 8 {
			r.Warnings = append(r.Warnings, w)
		}
	}
	return r
}

// Persist only a small report in the same transaction as its inventory.
// An optional table keeps existing v1 indexes readable without migration.
func (s *Store) saveReport(snapshot asset.Snapshot) error {
	if err := s.db.Exec("CREATE TABLE IF NOT EXISTS scan_report (id INTEGER PRIMARY KEY CHECK(id=1), report TEXT NOT NULL)"); err != nil {
		return err
	}
	r := Report(snapshot)
	if r == nil {
		return s.db.Exec("DELETE FROM scan_report")
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return s.db.Exec("INSERT OR REPLACE INTO scan_report VALUES(1,?)", string(data))
}

// InventoryStatus avoids reading all model and tag facets during startup.
func (s *Store) InventoryStatus(ctx context.Context) (int, *ScanReport, error) {
	var count int
	var report *ScanReport
	err := s.transaction(ctx, false, func() error {
		var hasReport bool
		err := s.db.Query("SELECT (SELECT count(*) FROM inventory), EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='scan_report')", func(row sqlite.Row) error {
			count, hasReport = int(row.Int64(0)), row.Int64(1) != 0
			return nil
		})
		if err != nil || !hasReport {
			return err
		}
		return s.db.Query("SELECT report FROM scan_report WHERE id=1", func(row sqlite.Row) error {
			return json.Unmarshal([]byte(row.Text(0)), &report)
		})
	})
	return count, report, err
}
