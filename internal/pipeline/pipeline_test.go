package pipeline

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/iafelix/agent-dispatch/internal/store"
)

func newPipeline(t *testing.T) *Pipeline {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := s.DB.Exec(`INSERT INTO repos(id, name) VALUES('r1','example-org/example-repo')`); err != nil {
		t.Fatal(err)
	}
	return New(s.DB)
}

func mustTask(t *testing.T, p *Pipeline) string {
	t.Helper()
	id, err := p.CreateTask("r1", "Add example feature")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestNewTaskStartsNew(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	st, err := p.State(id)
	if err != nil || st != StateNew {
		t.Fatalf("state = %q, err = %v", st, err)
	}
}

func TestCreateTaskUnknownRepo(t *testing.T) {
	p := newPipeline(t)
	if _, err := p.CreateTask("nope", "x"); err == nil {
		t.Fatal("expected error for unregistered repo")
	}
}

func TestAdvanceRejectsIllegalTransition(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	if err := p.Advance(id, StateNew, StateMerged); !errors.Is(err, ErrIllegalTransition) {
		t.Fatalf("err = %v", err)
	}
}

func TestAdvanceIsCompareAndSet(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	if err := p.Advance(id, StateNew, StateSized); err != nil {
		t.Fatal(err)
	}
	if err := p.Advance(id, StateNew, StateSized); !errors.Is(err, ErrConflict) {
		t.Fatalf("second advance err = %v", err)
	}
}

func TestAdvanceNeedsApprovalOnGatedTransition(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	if err := p.Advance(id, StateNew, StateSized); err != nil {
		t.Fatal(err)
	}
	if err := p.Advance(id, StateSized, StatePlanned); !errors.Is(err, ErrNotApproved) {
		t.Fatalf("err = %v", err)
	}
	v, err := p.AddVersion(id, StageIntake, `{"goals":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Approve(id, StageIntake, v, "me"); err != nil {
		t.Fatal(err)
	}
	if err := p.Advance(id, StateSized, StatePlanned); err != nil {
		t.Fatalf("advance after approval: %v", err)
	}
}

func TestApproveOnlyLatestVersion(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	v1, _ := p.AddVersion(id, StageIntake, `{}`)
	if _, err := p.AddVersion(id, StageIntake, `{"edited":true}`); err != nil {
		t.Fatal(err)
	}
	if err := p.Approve(id, StageIntake, v1, "me"); !errors.Is(err, ErrConflict) {
		t.Fatalf("approving an old version: %v", err)
	}
}

func TestNewVersionMarksLaterStagesStale(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	vi, _ := p.AddVersion(id, StageIntake, `{}`)
	if err := p.Approve(id, StageIntake, vi, "me"); err != nil {
		t.Fatal(err)
	}
	vd, _ := p.AddVersion(id, StageDesign, `{}`)
	if _, err := p.AddVersion(id, StageIntake, `{"edited":true}`); err != nil {
		t.Fatal(err)
	}
	if err := p.Approve(id, StageDesign, vd, "me"); !errors.Is(err, ErrStale) {
		t.Fatalf("approving a stale design: %v", err)
	}
}

func TestApproveUnknownVersion(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	if err := p.Approve(id, StageIntake, 1, "me"); !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v", err)
	}
}

func TestAddVersionRejectsUnknownStage(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	if _, err := p.AddVersion(id, Stage("bogus"), `{}`); err == nil {
		t.Fatal("expected error")
	}
}

func TestAddVersionRejectsInvalidJSON(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	if _, err := p.AddVersion(id, StageIntake, `not json`); err == nil {
		t.Fatal("expected error for malformed output")
	}
}

func TestCountByState(t *testing.T) {
	p := newPipeline(t)
	mustTask(t, p)
	id := mustTask(t, p)
	if err := p.Advance(id, StateNew, StateSized); err != nil {
		t.Fatal(err)
	}
	got, err := p.CountByState()
	if err != nil {
		t.Fatal(err)
	}
	if got[StateNew] != 1 || got[StateSized] != 1 {
		t.Fatalf("counts = %v", got)
	}
}

func TestMarkInterruptedOnStartup(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	for _, from := range [][2]State{{StateNew, StateSized}, {StateSized, StatePlanned}} {
		if from[0] == StateSized {
			v, _ := p.AddVersion(id, StageIntake, `{}`)
			p.Approve(id, StageIntake, v, "me")
		}
		if err := p.Advance(id, from[0], from[1]); err != nil {
			t.Fatal(err)
		}
	}
	v, _ := p.AddVersion(id, StageDesign, `{}`)
	p.Approve(id, StageDesign, v, "me")
	if err := p.Advance(id, StatePlanned, StateDesigned); err != nil {
		t.Fatal(err)
	}
	if err := p.Advance(id, StateDesigned, StateRunning); err != nil {
		t.Fatal(err)
	}
	n, err := p.MarkInterrupted()
	if err != nil || n != 1 {
		t.Fatalf("n = %d, err = %v", n, err)
	}
	if st, _ := p.State(id); st != StateInterrupted {
		t.Fatalf("state = %q", st)
	}
}

func TestSideStatesAndTerminalStates(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	if err := p.Advance(id, StateNew, StateBlocked); err != nil {
		t.Fatalf("new -> blocked: %v", err)
	}
	if err := p.Advance(id, StateBlocked, StateSized); err != nil {
		t.Fatalf("blocked -> sized: %v", err)
	}
	if allowed(StateMerged, StateFailed) || allowed(StateCleaned, StateBlocked) {
		t.Fatal("merged and cleaned tasks must not move to a side state")
	}
	if allowed(StateNew, StateRunning) {
		t.Fatal("new -> running must be illegal")
	}
}

func TestListTasksNewestFirst(t *testing.T) {
	p := newPipeline(t)
	first := mustTask(t, p)
	second := mustTask(t, p)
	got, err := p.ListTasks()
	if err != nil || len(got) != 2 || got[0].ID != second || got[1].ID != first {
		t.Fatalf("tasks = %+v, err = %v", got, err)
	}
	if got[0].RepoID != "r1" || got[0].State != StateNew || got[0].Title == "" {
		t.Fatalf("row = %+v", got[0])
	}
}

func TestVersionsListsEveryVersionOfATask(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	p.AddVersion(id, StageIntake, `{"a":1}`)
	v2, _ := p.AddVersion(id, StageIntake, `{"a":2}`)
	p.AddVersion(id, StageDesign, `{}`)
	got, err := p.Versions(id)
	if err != nil || len(got) != 3 {
		t.Fatalf("versions = %+v, err = %v", got, err)
	}
	if got[1].Version != v2 || got[1].Output != `{"a":2}` {
		t.Fatalf("second row = %+v", got[1])
	}
}

func TestPendingListsOnlyLatestUnapprovedFreshVersionsOldestFirst(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	p.AddVersion(id, StageIntake, `{"v":1}`)
	latest, _ := p.AddVersion(id, StageIntake, `{"v":2}`)
	got, err := p.Pending()
	if err != nil || len(got) != 1 || got[0].Version != latest {
		t.Fatalf("pending = %+v, err = %v", got, err)
	}
	if err := p.Approve(id, StageIntake, latest, "me"); err != nil {
		t.Fatal(err)
	}
	dv, _ := p.AddVersion(id, StageDesign, `{}`)
	p.AddVersion(id, StageIntake, `{"v":3}`) // marks the design stale
	got, _ = p.Pending()
	for _, r := range got {
		if r.Stage == StageDesign && r.Version == dv {
			t.Fatal("a stale version must not be pending")
		}
	}
}

func TestVersionRowsCarryApproval(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	v, _ := p.AddVersion(id, StageIntake, `{}`)
	p.Approve(id, StageIntake, v, "alice")
	rows, _ := p.Versions(id)
	if rows[0].ApprovedBy != "alice" || rows[0].ApprovedAt == "" || rows[0].Stale {
		t.Fatalf("row = %+v", rows[0])
	}
}
