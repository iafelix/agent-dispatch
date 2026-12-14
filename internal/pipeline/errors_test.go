package pipeline

import (
	"errors"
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
