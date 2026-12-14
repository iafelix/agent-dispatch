package outbox

import (
	"path/filepath"
	"testing"

	"github.com/iafelix/agent-dispatch/internal/store"
)

func newOutbox(t *testing.T) (*Outbox, *store.Store) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return New(s.DB), s
}

func TestEnqueueIsIdempotent(t *testing.T) {
	o, s := newOutbox(t)
	tx, _ := s.DB.Begin()
	first, err := o.Enqueue(tx, "pr:task1", "create_pr", `{"title":"x"}`)
	if err != nil || !first {
		t.Fatalf("first = %v, err = %v", first, err)
	}
	second, err := o.Enqueue(tx, "pr:task1", "create_pr", `{"title":"y"}`)
	if err != nil || second {
		t.Fatalf("second = %v, err = %v", second, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	items, err := o.Pending()
	if err != nil || len(items) != 1 || items[0].Payload != `{"title":"x"}` {
		t.Fatalf("items = %+v, err = %v", items, err)
	}
}

func TestRolledBackEnqueueLeavesNothing(t *testing.T) {
	o, s := newOutbox(t)
	tx, _ := s.DB.Begin()
	if _, err := o.Enqueue(tx, "k", "comment", `{}`); err != nil {
		t.Fatal(err)
	}
	tx.Rollback()
	if items, _ := o.Pending(); len(items) != 0 {
		t.Fatalf("items = %+v", items)
	}
}

func TestMarkDoneRemovesFromPending(t *testing.T) {
	o, s := newOutbox(t)
	tx, _ := s.DB.Begin()
	o.Enqueue(tx, "k", "comment", `{}`)
	tx.Commit()
	if err := o.MarkDone("k"); err != nil {
		t.Fatal(err)
	}
	if items, _ := o.Pending(); len(items) != 0 {
		t.Fatalf("items = %+v", items)
	}
}

func TestOperationsReportDatabaseFailure(t *testing.T) {
	o, s := newOutbox(t)
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := o.Enqueue(tx, "k", "comment", `{}`); err == nil {
		t.Error("enqueue on a finished transaction must fail")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := o.Pending(); err == nil {
		t.Error("pending on a closed database must fail")
	}
	if err := o.MarkDone("k"); err == nil {
		t.Error("mark done on a closed database must fail")
	}
}
