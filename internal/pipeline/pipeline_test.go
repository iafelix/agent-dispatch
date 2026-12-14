package pipeline

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func TestVersionRowsCarryActorAndEditsBelongToUser(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	if _, err := p.AddVersionBy(id, StageCode, " ", `{"summary":"change"}`); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("blank actor error = %v", err)
	}
	v, err := p.AddVersionBy(id, StageCode, " "+ActorCoder+" ", `{"summary":"change"}`)
	if err != nil {
		t.Fatal(err)
	}
	row, err := p.GetVersion(id, StageCode, v)
	if err != nil || row.Actor != ActorCoder {
		t.Fatalf("row = %+v, err = %v", row, err)
	}
	edited, err := p.Edit(id, StageCode, v, "local user", `{"summary":"edited"}`)
	if err != nil {
		t.Fatal(err)
	}
	row, err = p.GetVersion(id, StageCode, edited)
	if err != nil || row.Actor != ActorUser {
		t.Fatalf("edited row = %+v, err = %v", row, err)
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

func TestRejectRecordsTheReasonAndBlocksTheTask(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	v, _ := p.AddVersion(id, StageIntake, `{}`)
	if err := p.Reject(id, StageIntake, v, "me", "out of scope"); err != nil {
		t.Fatal(err)
	}
	rows, _ := p.Versions(id)
	if rows[0].RejectedBy != "me" || rows[0].Reason != "out of scope" || rows[0].RejectedAt == "" {
		t.Fatalf("row = %+v", rows[0])
	}
	if st, _ := p.State(id); st != StateBlocked {
		t.Fatalf("state = %s", st)
	}
	if pend, _ := p.Pending(); len(pend) != 0 {
		t.Fatalf("a rejected version must leave the inbox: %+v", pend)
	}
	if err := p.Approve(id, StageIntake, v, "me"); !errors.Is(err, ErrResolved) {
		t.Fatalf("approving a rejected version: %v", err)
	}
}

func TestRejectOnlyTheLatestFreshVersion(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	v1, _ := p.AddVersion(id, StageIntake, `{}`)
	p.AddVersion(id, StageIntake, `{"x":1}`)
	if err := p.Reject(id, StageIntake, v1, "me", "no"); !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v", err)
	}
	if err := p.Reject(id, StageIntake, 99, "me", "no"); !errors.Is(err, ErrConflict) {
		t.Fatalf("unknown version: %v", err)
	}
}

func TestRejectNeedsAReason(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	v, _ := p.AddVersion(id, StageIntake, `{}`)
	if err := p.Reject(id, StageIntake, v, "me", "  "); err == nil {
		t.Fatal("expected error for an empty reason")
	}
}

func TestRequestChangesStoresTheCommentAndLeavesTheInbox(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	v, _ := p.AddVersion(id, StageDesign, `{}`)
	if err := p.RequestChanges(id, StageDesign, v, "me", "split it in two"); err != nil {
		t.Fatal(err)
	}
	rows, _ := p.Versions(id)
	if rows[0].ChangesComment != "split it in two" || rows[0].ChangesBy != "me" {
		t.Fatalf("row = %+v", rows[0])
	}
	if pend, _ := p.Pending(); len(pend) != 0 {
		t.Fatalf("a version sent back must leave the inbox: %+v", pend)
	}
	if st, _ := p.State(id); st != StateNew {
		t.Fatalf("requesting changes must not change the task state, got %s", st)
	}
	if err := p.Approve(id, StageDesign, v, "me"); !errors.Is(err, ErrResolved) {
		t.Fatalf("approving a version sent back: %v", err)
	}
}

func TestRequestChangesIsCappedAtThreeRevisions(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	for i := 0; i < MaxRevisions; i++ {
		v, _ := p.AddVersion(id, StageDesign, `{}`)
		if err := p.RequestChanges(id, StageDesign, v, "me", "again"); err != nil {
			t.Fatalf("round %d: %v", i, err)
		}
	}
	v, _ := p.AddVersion(id, StageDesign, `{}`)
	if err := p.RequestChanges(id, StageDesign, v, "me", "again"); !errors.Is(err, ErrRevisionCap) {
		t.Fatalf("err = %v", err)
	}
	if err := p.Approve(id, StageDesign, v, "me"); err != nil {
		t.Fatalf("the user can still approve or edit by hand: %v", err)
	}
}

func TestEditCreatesANewVersionAttributedToTheEditor(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	v1, _ := p.AddVersion(id, StageIntake, `{"a":1}`)
	ap, _ := p.AddVersion(id, StageDesign, `{}`)
	_ = ap
	v2, err := p.Edit(id, StageIntake, v1, "me", `{"a":2}`)
	if err != nil || v2 != v1+1 {
		t.Fatalf("v2 = %d, err = %v", v2, err)
	}
	rows, _ := p.Versions(id)
	var edited VersionRow
	for _, r := range rows {
		if r.Stage == StageIntake && r.Version == v2 {
			edited = r
		}
	}
	if edited.EditedBy != "me" || edited.Output != `{"a":2}` {
		t.Fatalf("edited = %+v", edited)
	}
	for _, r := range rows {
		if r.Stage == StageDesign && !r.Stale {
			t.Fatal("editing must mark later stages stale")
		}
	}
}

func TestEditRejectsAnOldVersionAndBadJSON(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	v1, _ := p.AddVersion(id, StageIntake, `{}`)
	p.AddVersion(id, StageIntake, `{"x":1}`)
	if _, err := p.Edit(id, StageIntake, v1, "me", `{}`); !errors.Is(err, ErrConflict) {
		t.Fatalf("old version: %v", err)
	}
	v3, _ := p.AddVersion(id, StageIntake, `{}`)
	if _, err := p.Edit(id, StageIntake, v3, "me", `nope`); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func kinds(evs []Event) string {
	var out []string
	for _, e := range evs {
		out = append(out, e.Kind)
	}
	return strings.Join(out, ",")
}

func TestEventsAreRecordedByTriggersInOrder(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	p.Advance(id, StateNew, StateSized)
	v, _ := p.AddVersion(id, StageIntake, `{}`)
	p.Approve(id, StageIntake, v, "me")
	if _, err := p.db.Exec(`INSERT INTO runs(task_id, stage, engine) VALUES (?, 'design', 'copilot')`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := p.db.Exec(`UPDATE runs SET status = 'succeeded'`); err != nil {
		t.Fatal(err)
	}
	evs, err := p.EventsSince(0, 100)
	if err != nil {
		t.Fatal(err)
	}
	want := "task.created,task.state,version.created,version.updated,run.started,run.updated"
	if kinds(evs) != want {
		t.Fatalf("events = %s", kinds(evs))
	}
	if evs[1].Ref != "sized" || evs[2].Ref != "intake/1" || evs[0].TaskID != id {
		t.Fatalf("events = %+v", evs)
	}
	for i := 1; i < len(evs); i++ {
		if evs[i].ID <= evs[i-1].ID {
			t.Fatal("event ids must increase")
		}
	}
}

func TestEventsSinceResumesAndLimits(t *testing.T) {
	p := newPipeline(t)
	mustTask(t, p)
	mustTask(t, p)
	mustTask(t, p)
	first, _ := p.EventsSince(0, 2)
	if len(first) != 2 {
		t.Fatalf("limit not applied: %d", len(first))
	}
	rest, _ := p.EventsSince(first[1].ID, 100)
	if len(rest) != 1 {
		t.Fatalf("resume returned %d", len(rest))
	}
	if last, _ := p.LastEventID(); last != rest[0].ID {
		t.Fatalf("last = %d", last)
	}
}

func TestNoEventForAnUnchangedState(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	p.db.Exec(`UPDATE tasks SET state = 'new' WHERE id = ?`, id)
	evs, _ := p.EventsSince(0, 100)
	if kinds(evs) != "task.created" {
		t.Fatalf("events = %s", kinds(evs))
	}
}

func TestEventsNeverCarryStageOutput(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	p.AddVersion(id, StageIntake, `{"secret":"do-not-leak"}`)
	evs, _ := p.EventsSince(0, 100)
	for _, e := range evs {
		if strings.Contains(e.Kind+e.TaskID+e.Ref, "do-not-leak") {
			t.Fatalf("event leaks output: %+v", e)
		}
	}
}

func TestPurgeEventsRemovesOldRows(t *testing.T) {
	p := newPipeline(t)
	mustTask(t, p)
	p.db.Exec(`UPDATE events SET at = '2020-01-01T00:00:00.000Z'`)
	mustTask(t, p)
	n, err := p.PurgeEvents(time.Hour)
	if err != nil || n != 1 {
		t.Fatalf("purged %d, err = %v", n, err)
	}
	if evs, _ := p.EventsSince(0, 100); len(evs) != 1 {
		t.Fatalf("remaining = %d", len(evs))
	}
}

func TestGetVersionReturnsOneVersionOrNotFound(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	p.AddVersion(id, StageIntake, `{"a":1}`)
	v2, _ := p.AddVersion(id, StageIntake, `{"a":2}`)
	got, err := p.GetVersion(id, StageIntake, v2)
	if err != nil || got.Version != v2 || got.Output != `{"a":2}` {
		t.Fatalf("got = %+v, err = %v", got, err)
	}
	if _, err := p.GetVersion(id, StageIntake, 99); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown version: %v", err)
	}
	if _, err := p.GetVersion("ghost", StageIntake, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown task: %v", err)
	}
}

func TestSetWorktreeRecordsTheBranchAndPath(t *testing.T) {
	p := newPipeline(t)
	id := mustTask(t, p)
	if _, _, err := p.Worktree(id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a task without a worktree: %v", err)
	}
	if err := p.SetWorktree(id, "task/abc", "/data/worktrees/abc"); err != nil {
		t.Fatal(err)
	}
	branch, path, err := p.Worktree(id)
	if err != nil || branch != "task/abc" || path != "/data/worktrees/abc" {
		t.Fatalf("branch = %q, path = %q, err = %v", branch, path, err)
	}
	tasks, _ := p.ListTasks()
	if tasks[0].Branch != "task/abc" {
		t.Fatalf("the branch must be listed: %+v", tasks[0])
	}
	if b, err := json.Marshal(tasks[0]); err != nil || strings.Contains(string(b), "/data/worktrees") {
		t.Fatalf("the path must never be serialized: %s, %v", b, err)
	}
}

func TestSetWorktreeAndWorktreeRejectAnUnknownTask(t *testing.T) {
	p := newPipeline(t)
	if err := p.SetWorktree("ghost", "b", "/p"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("set: %v", err)
	}
	if _, _, err := p.Worktree("ghost"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get: %v", err)
	}
}
