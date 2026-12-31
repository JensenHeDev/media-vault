//go:build windows && (amd64 || arm64)

package catalog

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestTrashTransactions(t *testing.T) {
	ctx := t.Context()
	s, _, _ := fresh(t)
	a := sample(3)
	a.Metadata.Workflow = []byte("{\n  \"seed\": 18446744073709551615, \"name\": \"<test>\"\n}")
	replace(t, s, a)
	base, err := s.Previous(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stars := 5
	before, err := s.Annotate(ctx, a.Path, []string{"收藏", "green"}, &stars)
	if err != nil {
		t.Fatal(err)
	}
	entry := TrashEntry{Entry: a.Entry, ID: "move", State: "deleting", Identity: "same"}
	if err := s.PrepareMove(ctx, entry); err != nil {
		t.Fatal(err)
	}
	injected := errors.New("rename denied")
	_, err = s.ResolveMove(ctx, entry, true, func() error { return injected })
	if !errors.Is(err, injected) {
		t.Fatal(err)
	}
	if rec, err := s.Inspect(a.Path); err != nil || !reflect.DeepEqual(before, rec) {
		t.Fatal("failed move lost original")
	}
	if rev, err := s.Revision(); err != nil || rev != base.revision {
		t.Fatal("published failed move")
	}
	if count, err := s.ResolveMove(ctx, entry, true, nil); err != nil || count != 0 {
		t.Fatal("commit", err)
	}
	if err := s.Replace(ctx, base, base.Snapshot); err == nil {
		t.Fatal("stale scan revived deleted item")
	}
	if rows, err := s.Trash(ctx, false); err != nil || len(rows) != 1 || rows[0].State != "stored" {
		t.Fatal("missing snapshot")
	}
	entry.State = "restoring"
	if err := s.PrepareMove(ctx, entry); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveMove(ctx, entry, true, func() error { return injected }); !errors.Is(err, injected) {
		t.Fatal(err)
	}
	if _, err := s.Inspect(a.Path); !errors.Is(err, ErrNotFound) {
		t.Fatal("published failed restore")
	}
	if _, err := s.ResolveMove(ctx, entry, false, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.PrepareMove(ctx, entry); err != nil {
		t.Fatal(err)
	}
	if count, err := s.ResolveMove(ctx, entry, true, nil); err != nil || count != 1 {
		t.Fatal("restore", err)
	}
	if rec, err := s.Inspect(a.Path); err != nil || !reflect.DeepEqual(before, rec) {
		t.Fatal("metadata bytes, tags or rating changed", err)
	}
	if rows, err := s.Search(ctx, Filter{Query: "graphtext green", Limit: 1}); err != nil || len(rows) != 1 {
		t.Fatal("FTS not restored")
	}
}

func TestTrashRejectsPendingAndStale(t *testing.T) {
	s, _, _ := fresh(t)
	a := sample(0)
	replace(t, s, a)
	entry := TrashEntry{Entry: a.Entry, ID: "move", State: "deleting"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.PrepareMove(ctx, entry); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	entry.MTimeNS++
	if err := s.PrepareMove(t.Context(), entry); !errors.Is(err, ErrReplaced) {
		t.Fatal("accepted stale version")
	}
	entry.MTimeNS--
	if err := s.stage(a.Entry); err != nil {
		t.Fatal(err)
	}
	if err := s.PrepareMove(t.Context(), entry); !errors.Is(err, ErrReplaced) {
		t.Fatal("accepted masked asset")
	}
	if rows, err := s.Trash(t.Context(), true); err != nil || len(rows) != 0 {
		t.Fatal("leaked intent")
	}
}
