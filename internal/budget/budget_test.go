package budget

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/runs"
	"github.com/iafelix/agent-dispatch/internal/store"
)

func setup(t *testing.T, l Limits) (*Guard, *runs.Runs, string) {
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
	r := runs.New(s.DB)
	return New(r, l), r, task
}

func spend(t *testing.T, r *runs.Runs, task string, u runs.Usage) {
	t.Helper()
	id, err := r.Start(task, "code", "copilot", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Finish(id, runs.StatusSucceeded, 0, u); err != nil {
		t.Fatal(err)
	}
}

func exceeded(t *testing.T, err error, limit string) {
	t.Helper()
	var ex *ExceededError
	if !errors.As(err, &ex) || ex.Limit != limit {
		t.Fatalf("err = %v, want limit %q", err, limit)
	}
}

func TestZeroLimitsAllowEverything(t *testing.T) {
	g, r, task := setup(t, Limits{})
	spend(t, r, task, runs.Usage{Input: 1 << 40, NanoAIU: 1 << 40})
	if err := g.Check(task, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestTaskTokenLimit(t *testing.T) {
	g, r, task := setup(t, Limits{MaxTokensPerTask: 100})
	spend(t, r, task, runs.Usage{Input: 60, Output: 30})
	if err := g.Check(task, time.Now()); err != nil {
		t.Fatalf("under the cap: %v", err)
	}
	spend(t, r, task, runs.Usage{Input: 10})
	exceeded(t, g.Check(task, time.Now()), "task tokens")
}

func TestTaskRunCountLimit(t *testing.T) {
	g, r, task := setup(t, Limits{MaxRunsPerTask: 2})
	spend(t, r, task, runs.Usage{})
	spend(t, r, task, runs.Usage{})
	exceeded(t, g.Check(task, time.Now()), "task runs")
}

func TestTaskCreditLimit(t *testing.T) {
	g, r, task := setup(t, Limits{MaxNanoAIUPerTask: 1000})
	spend(t, r, task, runs.Usage{NanoAIU: 1000})
	exceeded(t, g.Check(task, time.Now()), "task credits")
}

func TestDailyCreditLimitResetsEachDay(t *testing.T) {
	g, r, task := setup(t, Limits{MaxNanoAIUPerDay: 500})
	spend(t, r, task, runs.Usage{NanoAIU: 600})
	exceeded(t, g.Check(task, time.Now()), "daily credits")
	if err := g.Check(task, time.Now().Add(48*time.Hour)); err != nil {
		t.Fatalf("next day: %v", err)
	}
}

func TestPauseBlocksEverythingUntilResumed(t *testing.T) {
	g, _, task := setup(t, Limits{})
	if err := g.Pause(); err != nil {
		t.Fatal(err)
	}
	if err := g.Check(task, time.Now()); !errors.Is(err, ErrPaused) {
		t.Fatalf("err = %v", err)
	}
	if err := g.Resume(); err != nil {
		t.Fatal(err)
	}
	if err := g.Check(task, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestRunCreditCap(t *testing.T) {
	g, _, _ := setup(t, Limits{MaxCreditsPerRun: 80})
	if got := g.RunCreditCap(); got != 80 {
		t.Fatalf("cap = %d", got)
	}
	g2, _, _ := setup(t, Limits{})
	if got := g2.RunCreditCap(); got != 0 {
		t.Fatalf("unset cap = %d", got)
	}
}

func TestExceededErrorNamesTheLimitAndValues(t *testing.T) {
	err := &ExceededError{Limit: "task tokens", Used: 120, Max: 100}
	if got := err.Error(); got != "budget: task tokens limit reached (120 of 100)" {
		t.Fatalf("message = %q", got)
	}
}

func TestCheckReportsStoreFailure(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	g := New(runs.New(st.DB), Limits{MaxTokensPerTask: 1, MaxNanoAIUPerDay: 1})
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := g.Check("t", time.Now()); err == nil {
		t.Fatal("expected an error from a closed database")
	}
}

func TestCheckReportsFailuresReadingTotalsAndTheDay(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	g := New(runs.New(st.DB), Limits{MaxNanoAIUPerDay: 1})

	// Totals fail when the runs table is gone.
	if _, err := st.DB.Exec(`ALTER TABLE runs RENAME TO runs_old`); err != nil {
		t.Fatal(err)
	}
	if err := g.Check("t", time.Now()); err == nil {
		t.Fatal("expected a totals failure")
	}

	// The daily sum fails when the view lacks the started_at column.
	if _, err := st.DB.Exec(`CREATE VIEW runs AS SELECT task_id, input_tokens, output_tokens, nano_aiu, estimated FROM runs_old`); err != nil {
		t.Fatal(err)
	}
	if err := g.Check("t", time.Now()); err == nil || !strings.Contains(err.Error(), "started_at") {
		t.Fatalf("expected a daily sum failure, got %v", err)
	}
}
