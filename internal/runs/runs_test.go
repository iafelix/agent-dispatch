package runs

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/store"
)

func newRuns(t *testing.T) (*Runs, string) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := s.DB.Exec(`INSERT INTO repos(id, name) VALUES('r1','example-org/example-repo')`); err != nil {
		t.Fatal(err)
	}
	task, err := pipeline.New(s.DB).CreateTask("r1", "Add example feature")
	if err != nil {
		t.Fatal(err)
	}
	return New(s.DB), task
}

func TestReportedModelsIncludeFailedCodeAttempts(t *testing.T) {
	r, task := newRuns(t)
	for _, model := range []string{"first-author", "second-author", "first-author"} {
		id, err := r.Start(task, "code", "copilot", "requested-model")
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Finish(id, StatusFailed, 1, Usage{}, model); err != nil {
			t.Fatal(err)
		}
	}
	models, err := r.Models(task, "code")
	if err != nil || len(models) != 2 || models[0] != "first-author" || models[1] != "second-author" {
		t.Fatalf("author history: %v %v", models, err)
	}
	for _, body := range []string{"null", "[]", "{"} {
		if _, err := r.db.Exec(`UPDATE runs SET reported_models=?`, body); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Models(task, "code"); err == nil {
			t.Fatalf("unverifiable author history accepted: %s", body)
		}
	}
	if _, err := r.db.Exec(`ALTER TABLE runs RENAME COLUMN reported_models TO previous_models; ALTER TABLE runs ADD COLUMN reported_models TEXT`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Models(task, "code"); err == nil {
		t.Fatal("NULL model history accepted")
	}
	if err := r.db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Models(task, "code"); err == nil {
		t.Fatal("closed history store accepted")
	}
}

func TestStartAndFinishRecordUsage(t *testing.T) {
	r, task := newRuns(t)
	id, err := r.Start(task, "design", "copilot", "example-model")
	if err != nil {
		t.Fatal(err)
	}
	u := Usage{Input: 100, Output: 20, CacheRead: 5, CacheWrite: 7, Reasoning: 3, NanoAIU: 1000, PremiumRequests: 1}
	if err := r.Finish(id, StatusSucceeded, 0, u); err != nil {
		t.Fatal(err)
	}
	tot, err := r.TaskTotals(task)
	if err != nil {
		t.Fatal(err)
	}
	if tot.Runs != 1 || tot.Tokens != 120 || tot.NanoAIU != 1000 {
		t.Fatalf("totals = %+v", tot)
	}
}

func TestFinishOnlyWorksOnceAndOnlyOnRunning(t *testing.T) {
	r, task := newRuns(t)
	id, _ := r.Start(task, "design", "copilot", "")
	if err := r.Finish(id, StatusFailed, 1, Usage{}); err != nil {
		t.Fatal(err)
	}
	if err := r.Finish(id, StatusSucceeded, 0, Usage{}); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("second finish err = %v", err)
	}
}

func TestFinishRejectsUnknownStatus(t *testing.T) {
	r, task := newRuns(t)
	id, _ := r.Start(task, "design", "copilot", "")
	if err := r.Finish(id, Status("bogus"), 0, Usage{}); err == nil {
		t.Fatal("expected error")
	}
	if err := r.Finish(id, StatusRunning, 0, Usage{}); err == nil {
		t.Fatal("finishing as running must be rejected")
	}
}

func TestStartRejectsUnknownTask(t *testing.T) {
	r, _ := newRuns(t)
	if _, err := r.Start("ghost", "design", "copilot", ""); err == nil {
		t.Fatal("expected error")
	}
}

func TestMarkInterruptedOnlyTouchesRunningRuns(t *testing.T) {
	r, task := newRuns(t)
	done, _ := r.Start(task, "design", "copilot", "")
	if err := r.Finish(done, StatusSucceeded, 0, Usage{}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Start(task, "code", "copilot", ""); err != nil {
		t.Fatal(err)
	}
	n, err := r.MarkInterrupted()
	if err != nil || n != 1 {
		t.Fatalf("n = %d, err = %v", n, err)
	}
	if n, _ := r.MarkInterrupted(); n != 0 {
		t.Fatalf("second pass marked %d", n)
	}
}

func TestNanoAIUSinceSumsOnlyRecentRuns(t *testing.T) {
	r, task := newRuns(t)
	id, _ := r.Start(task, "design", "copilot", "")
	if err := r.Finish(id, StatusSucceeded, 0, Usage{NanoAIU: 500}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(`UPDATE runs SET started_at = '2020-01-01T00:00:00.000Z'`); err != nil {
		t.Fatal(err)
	}
	id2, _ := r.Start(task, "code", "copilot", "")
	if err := r.Finish(id2, StatusSucceeded, 0, Usage{NanoAIU: 700}); err != nil {
		t.Fatal(err)
	}
	got, err := r.NanoAIUSince(time.Now().Add(-time.Hour))
	if err != nil || got != 700 {
		t.Fatalf("got %d, err = %v", got, err)
	}
}

func TestEstimatedFlagIsStored(t *testing.T) {
	r, task := newRuns(t)
	id, _ := r.Start(task, "design", "other", "")
	if err := r.Finish(id, StatusSucceeded, 0, Usage{Input: 10, Estimated: true}); err != nil {
		t.Fatal(err)
	}
	var est int
	if err := r.db.QueryRow(`SELECT estimated FROM runs WHERE id = ?`, id).Scan(&est); err != nil || est != 1 {
		t.Fatalf("estimated = %d, err = %v", est, err)
	}
}

func TestPauseFlag(t *testing.T) {
	r, _ := newRuns(t)
	if p, _ := r.Paused(); p {
		t.Fatal("must start unpaused")
	}
	if err := r.Pause(); err != nil {
		t.Fatal(err)
	}
	if p, _ := r.Paused(); !p {
		t.Fatal("expected paused")
	}
	if err := r.Resume(); err != nil {
		t.Fatal(err)
	}
	if p, _ := r.Paused(); p {
		t.Fatal("expected unpaused")
	}
}
