package pipeline

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// A database failure must surface as an error from every operation, never a panic or a silent success.
func TestEveryOperationReportsDatabaseFailure(t *testing.T) {
	p := newPipeline(t)
	if err := p.db.Close(); err != nil {
		t.Fatal(err)
	}
	ops := map[string]func() error{
		"CreateTask":      func() error { _, err := p.CreateTask("r1", "x"); return err },
		"State":           func() error { _, err := p.State("t"); return err },
		"Advance":         func() error { return p.Advance("t", StateNew, StateSized) },
		"AddVersion":      func() error { _, err := p.AddVersion("t", StageIntake, `{}`); return err },
		"Approve":         func() error { return p.Approve("t", StageIntake, 1, "me") },
		"Reject":          func() error { return p.Reject("t", StageIntake, 1, "me", "why") },
		"RequestChanges":  func() error { return p.RequestChanges("t", StageIntake, 1, "me", "fix") },
		"Edit":            func() error { _, err := p.Edit("t", StageIntake, 1, "me", `{}`); return err },
		"CountByState":    func() error { _, err := p.CountByState(); return err },
		"MarkInterrupted": func() error { _, err := p.MarkInterrupted(); return err },
		"ListTasks":       func() error { _, err := p.ListTasks(); return err },
		"Versions":        func() error { _, err := p.Versions("t"); return err },
		"Pending":         func() error { _, err := p.Pending(); return err },
		"SetWorktree":     func() error { return p.SetWorktree("t", "b", "/p") },
		"Worktree":        func() error { _, _, err := p.Worktree("t"); return err },
		"GetVersion":      func() error { _, err := p.GetVersion("t", StageIntake, 1); return err },
		"EventsSince":     func() error { _, err := p.EventsSince(0, 1); return err },
		"LastEventID":     func() error { _, err := p.LastEventID(); return err },
		"PurgeEvents":     func() error { _, err := p.PurgeEvents(time.Hour); return err },
	}
	for name, op := range ops {
		if err := op(); err == nil {
			t.Errorf("%s: expected an error from a closed database", name)
		}
	}
}

func TestActionsOnResolvedVersionsAreRefused(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	rejected, _ := p.AddVersion(id, StageIntake, `{}`)
	if err := p.Reject(id, StageIntake, rejected, "me", "no"); err != nil {
		t.Fatal(err)
	}
	if err := p.RequestChanges(id, StageIntake, rejected, "me", "fix"); !errors.Is(err, ErrResolved) {
		t.Errorf("request changes on a rejected version: %v", err)
	}
	if _, err := p.Edit(id, StageIntake, rejected, "me", `{}`); !errors.Is(err, ErrResolved) {
		t.Errorf("edit a rejected version: %v", err)
	}
	if err := p.Reject(id, StageIntake, rejected, "me", "again"); !errors.Is(err, ErrResolved) {
		t.Errorf("reject twice: %v", err)
	}

	sentBack, _ := p.AddVersion(id, StageDesign, `{}`)
	if err := p.RequestChanges(id, StageDesign, sentBack, "me", "fix"); err != nil {
		t.Fatal(err)
	}
	if err := p.Reject(id, StageDesign, sentBack, "me", "no"); !errors.Is(err, ErrResolved) {
		t.Errorf("reject a version sent back: %v", err)
	}
	if err := p.RequestChanges(id, StageDesign, sentBack, "me", "again"); !errors.Is(err, ErrResolved) {
		t.Errorf("request changes twice: %v", err)
	}
}

func TestActionsOnStaleVersionsAreRefused(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	vi, _ := p.AddVersion(id, StageIntake, `{}`)
	if err := p.Approve(id, StageIntake, vi, "me"); err != nil {
		t.Fatal(err)
	}
	vd, _ := p.AddVersion(id, StageDesign, `{}`)
	p.AddVersion(id, StageIntake, `{"edited":true}`)
	if err := p.Reject(id, StageDesign, vd, "me", "no"); !errors.Is(err, ErrStale) {
		t.Errorf("reject stale: %v", err)
	}
	if err := p.RequestChanges(id, StageDesign, vd, "me", "fix"); !errors.Is(err, ErrStale) {
		t.Errorf("request changes stale: %v", err)
	}
	if _, err := p.Edit(id, StageDesign, vd, "me", `{}`); !errors.Is(err, ErrStale) {
		t.Errorf("edit stale: %v", err)
	}
}

func TestRequestChangesNeedsAComment(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	v, _ := p.AddVersion(id, StageIntake, `{}`)
	if err := p.RequestChanges(id, StageIntake, v, "me", " "); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("err = %v", err)
	}
	if _, err := p.AddVersion(id, Stage("bogus"), `{}`); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("unknown stage: %v", err)
	}
}

func TestRejectDoesNotBlockAFinishedTask(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	if _, err := p.db.Exec(`UPDATE tasks SET state = 'merged' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	v, _ := p.AddVersion(id, StageReview, `{}`)
	if err := p.Reject(id, StageReview, v, "me", "late"); err != nil {
		t.Fatal(err)
	}
	if st, _ := p.State(id); st != StateMerged {
		t.Fatalf("a merged task must stay merged, got %s", st)
	}
}

// inject makes the database refuse a statement, so the error branches between the
// steps of a transaction run after the earlier steps have succeeded.
func inject(t *testing.T, p *Pipeline, event, table string) {
	t.Helper()
	q := "CREATE TRIGGER refuse BEFORE " + event + " ON " + table + " BEGIN SELECT RAISE(ABORT, 'injected'); END"
	if _, err := p.db.Exec(q); err != nil {
		t.Fatal(err)
	}
}

func hideTable(t *testing.T, p *Pipeline, table string) {
	t.Helper()
	if _, err := p.db.Exec("ALTER TABLE " + table + " RENAME TO " + table + "_hidden"); err != nil {
		t.Fatal(err)
	}
}

func TestAdvanceReportsFailuresMidTransaction(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	p.Advance(id, StateNew, StateSized)
	hideTable(t, p, "stage_versions") // the approval lookup of a gated move fails
	if err := p.Advance(id, StateSized, StatePlanned); err == nil {
		t.Error("expected a failure reading approvals")
	}

	q := newPipeline(t)
	id = mustTask(t, q)
	inject(t, q, "UPDATE", "tasks")
	if err := q.Advance(id, StateNew, StateSized); err == nil || !strings.Contains(err.Error(), "injected") {
		t.Errorf("expected the state update to fail: %v", err)
	}
}

func TestAddVersionReportsFailuresMidTransaction(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	inject(t, p, "INSERT", "stage_versions")
	if _, err := p.AddVersion(id, StageIntake, `{}`); err == nil {
		t.Error("expected the insert to fail")
	}

	q := newPipeline(t)
	id = mustTask(t, q)
	q.AddVersion(id, StageDesign, `{}`)
	inject(t, q, "UPDATE", "stage_versions") // marking the later stage stale fails
	if _, err := q.AddVersion(id, StageIntake, `{}`); err == nil {
		t.Error("expected marking later stages stale to fail")
	}
}

func TestApproveRejectAndRequestChangesReportFailuresMidTransaction(t *testing.T) {
	for name, act := range map[string]func(*Pipeline, string, int) error{
		"approve": func(p *Pipeline, id string, v int) error { return p.Approve(id, StageIntake, v, "me") },
		"reject":  func(p *Pipeline, id string, v int) error { return p.Reject(id, StageIntake, v, "me", "no") },
		"changes": func(p *Pipeline, id string, v int) error { return p.RequestChanges(id, StageIntake, v, "me", "fix") },
	} {
		p := newPipeline(t)
		id := mustTask(t, p)
		v, _ := p.AddVersion(id, StageIntake, `{}`)
		inject(t, p, "UPDATE", "stage_versions")
		if err := act(p, id, v); err == nil || !strings.Contains(err.Error(), "injected") {
			t.Errorf("%s: expected the update to fail: %v", name, err)
		}
	}
}

func TestRejectReportsAFailureBlockingTheTask(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	v, _ := p.AddVersion(id, StageIntake, `{}`)
	inject(t, p, "UPDATE", "tasks")
	if err := p.Reject(id, StageIntake, v, "me", "no"); err == nil {
		t.Fatal("expected the task update to fail")
	}
	if rows, _ := p.Versions(id); rows[0].RejectedAt != "" {
		t.Fatal("the rejection must roll back with the failed task update")
	}
}

func TestVersionCheckReportsAFailedLookup(t *testing.T) {
	for name, act := range map[string]func(*Pipeline, string) error{
		"approve": func(p *Pipeline, id string) error { return p.Approve(id, StageIntake, 1, "me") },
		"reject":  func(p *Pipeline, id string) error { return p.Reject(id, StageIntake, 1, "me", "no") },
		"edit":    func(p *Pipeline, id string) error { _, err := p.Edit(id, StageIntake, 1, "me", `{}`); return err },
	} {
		p := newPipeline(t)
		id := mustTask(t, p)
		hideTable(t, p, "stage_versions")
		if err := act(p, id); err == nil || errors.Is(err, ErrConflict) {
			t.Errorf("%s: a missing table is a failure, not a conflict: %v", name, err)
		}
	}
}

func TestEditReportsAFailureStoringTheNewVersion(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	v, _ := p.AddVersion(id, StageIntake, `{}`)
	inject(t, p, "INSERT", "stage_versions")
	if _, err := p.Edit(id, StageIntake, v, "me", `{}`); err == nil {
		t.Fatal("expected the insert to fail")
	}
}
