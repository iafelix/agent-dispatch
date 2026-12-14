package scheduler

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iafelix/agent-dispatch/internal/budget"
	"github.com/iafelix/agent-dispatch/internal/engine"
	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/runs"
	"github.com/iafelix/agent-dispatch/internal/store"
)

const usageJSON = `{"totalPremiumRequestCost":1,"totalNanoAiu":1000,"modelMetrics":{"example-model":{"usage":{"inputTokens":100,"outputTokens":20,"cacheReadTokens":0,"cacheWriteTokens":90,"reasoningTokens":3}}}}`

// fakeCopilot writes an executable that records its arguments, writes the usage
// file it was asked for, and runs extra shell before exiting.
func fakeCopilot(t *testing.T, extra string) (cmd, argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args")
	script := `#!/bin/sh
echo "$@" > ` + argsFile + `
while [ $# -gt 0 ]; do
  if [ "$1" = "--usage-output-file" ]; then printf '%s' '` + usageJSON + `' > "$2"; fi
  shift
done
echo '{"type":"assistant.message","data":{"content":"the answer","phase":"final_answer"}}'
echo '{"type":"result","sessionId":"s1","exitCode":0}'
` + extra + "\n"
	cmd = filepath.Join(dir, "copilot")
	if err := os.WriteFile(cmd, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return cmd, argsFile
}

type fixture struct {
	db   *sql.DB
	s    *Scheduler
	runs *runs.Runs
	pipe *pipeline.Pipeline
	task string
}

func newFixture(t *testing.T, cfg Config, limits budget.Limits) *fixture {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.DB.Exec(`INSERT INTO repos(id, name) VALUES('r1','example-org/example-repo')`); err != nil {
		t.Fatal(err)
	}
	p := pipeline.New(st.DB)
	task, err := p.CreateTask("r1", "Add example feature")
	if err != nil {
		t.Fatal(err)
	}
	r := runs.New(st.DB)
	return &fixture{db: st.DB, s: New(cfg, r, budget.New(r, limits), p), runs: r, pipe: p, task: task}
}

func (f *fixture) job() Job {
	return Job{TaskID: f.task, Stage: "design", Model: "example-model", Prompt: "do it", Dir: ".", Timeout: 10 * time.Second}
}

func TestDoRecordsASuccessfulRunWithReportedUsage(t *testing.T) {
	cmd, _ := fakeCopilot(t, "")
	f := newFixture(t, Config{Command: cmd, Workers: 1}, budget.Limits{})
	out, err := f.s.Do(context.Background(), f.job())
	if err != nil {
		t.Fatal(err)
	}
	if out.Answer != "the answer" {
		t.Fatalf("answer = %q", out.Answer)
	}
	if out.Status != runs.StatusSucceeded || out.Usage.Estimated || out.Usage.Input != 100 || out.Usage.Output != 20 || out.Usage.NanoAIU != 1000 {
		t.Fatalf("outcome = %+v", out)
	}
	tot, _ := f.runs.TaskTotals(f.task)
	if tot.Runs != 1 || tot.Tokens != 120 {
		t.Fatalf("totals = %+v", tot)
	}
}

func TestDoRefusesWhenOverBudgetWithoutRecordingARun(t *testing.T) {
	cmd, _ := fakeCopilot(t, "")
	f := newFixture(t, Config{Command: cmd, Workers: 1}, budget.Limits{MaxRunsPerTask: 1})
	if _, err := f.s.Do(context.Background(), f.job()); err != nil {
		t.Fatal(err)
	}
	var ex *budget.ExceededError
	if _, err := f.s.Do(context.Background(), f.job()); !errors.As(err, &ex) {
		t.Fatalf("err = %v", err)
	}
	if tot, _ := f.runs.TaskTotals(f.task); tot.Runs != 1 {
		t.Fatalf("runs = %d, want 1", tot.Runs)
	}
}

func TestDoRefusesWhilePaused(t *testing.T) {
	cmd, _ := fakeCopilot(t, "")
	f := newFixture(t, Config{Command: cmd, Workers: 1}, budget.Limits{})
	if err := f.s.guard.Pause(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Do(context.Background(), f.job()); !errors.Is(err, budget.ErrPaused) {
		t.Fatalf("err = %v", err)
	}
}

func TestDoPassesTheRunCreditCapToTheEngine(t *testing.T) {
	cmd, argsFile := fakeCopilot(t, "")
	f := newFixture(t, Config{Command: cmd, Workers: 1}, budget.Limits{MaxCreditsPerRun: 80})
	if _, err := f.s.Do(context.Background(), f.job()); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(argsFile)
	if !strings.Contains(string(args), "--max-ai-credits 80") {
		t.Fatalf("args = %s", args)
	}
}

func TestDoMarksNonZeroExitAsFailed(t *testing.T) {
	cmd, _ := fakeCopilot(t, "exit 2")
	f := newFixture(t, Config{Command: cmd, Workers: 1}, budget.Limits{})
	out, err := f.s.Do(context.Background(), f.job())
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != runs.StatusFailed || out.ExitCode != 2 {
		t.Fatalf("outcome = %+v", out)
	}
}

func TestDoEstimatesUsageWhenTheEngineReportsNone(t *testing.T) {
	dir := t.TempDir()
	cmd := filepath.Join(dir, "silent")
	if err := os.WriteFile(cmd, []byte("#!/bin/sh\necho 'twelve chars'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, Config{Command: cmd, Workers: 1}, budget.Limits{})
	job := f.job()
	job.Prompt = strings.Repeat("a", 400)
	out, err := f.s.Do(context.Background(), job)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Usage.Estimated || out.Usage.Input != 100 || out.Usage.Output == 0 {
		t.Fatalf("usage = %+v", out.Usage)
	}
}

func TestDoMarksATimeoutAndStillRecordsIt(t *testing.T) {
	dir := t.TempDir()
	cmd := filepath.Join(dir, "slow")
	if err := os.WriteFile(cmd, []byte("#!/bin/sh\nsleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, Config{Command: cmd, Workers: 1}, budget.Limits{})
	job := f.job()
	job.Timeout = 200 * time.Millisecond
	out, err := f.s.Do(context.Background(), job)
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != runs.StatusTimedOut {
		t.Fatalf("status = %s", out.Status)
	}
}

func TestDoFailsFastWhenTheCommandIsMissing(t *testing.T) {
	f := newFixture(t, Config{Command: "/nonexistent/copilot", Workers: 1}, budget.Limits{})
	if _, err := f.s.Do(context.Background(), f.job()); err == nil {
		t.Fatal("expected error")
	}
	var status string
	if err := f.db.QueryRow(`SELECT status FROM runs`).Scan(&status); err != nil || status != "failed" {
		t.Fatalf("status = %q, err = %v", status, err)
	}
}

func TestWorkersLimitConcurrentRuns(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	cmd, _ := fakeCopilot(t, "echo start >> "+log+"; sleep 0.3; echo end >> "+log)
	f := newFixture(t, Config{Command: cmd, Workers: 1}, budget.Limits{})
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := f.s.Do(context.Background(), f.job()); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	data, _ := os.ReadFile(log)
	if got := strings.Fields(string(data)); strings.Join(got, ",") != "start,end,start,end" {
		t.Fatalf("runs overlapped: %v", got)
	}
}

func TestDoStopsWaitingForASlotWhenTheContextEnds(t *testing.T) {
	cmd, _ := fakeCopilot(t, "sleep 1")
	f := newFixture(t, Config{Command: cmd, Workers: 1}, budget.Limits{})
	go func() { _, _ = f.s.Do(context.Background(), f.job()) }()
	time.Sleep(200 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := f.s.Do(ctx, f.job()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

func TestRecoverMarksInterruptedRunsAndTasks(t *testing.T) {
	cmd, _ := fakeCopilot(t, "")
	f := newFixture(t, Config{Command: cmd, Workers: 1}, budget.Limits{})
	if _, err := f.runs.Start(f.task, "design", "copilot", ""); err != nil {
		t.Fatal(err)
	}
	if err := f.pipe.Advance(f.task, pipeline.StateNew, pipeline.StateSized); err != nil {
		t.Fatal(err)
	}
	v, _ := f.pipe.AddVersion(f.task, pipeline.StageIntake, `{}`)
	if err := f.pipe.Approve(f.task, pipeline.StageIntake, v, "me"); err != nil {
		t.Fatal(err)
	}
	if err := f.pipe.Advance(f.task, pipeline.StateSized, pipeline.StatePlanned); err != nil {
		t.Fatal(err)
	}
	dv, _ := f.pipe.AddVersion(f.task, pipeline.StageDesign, `{}`)
	if err := f.pipe.Approve(f.task, pipeline.StageDesign, dv, "me"); err != nil {
		t.Fatal(err)
	}
	if err := f.pipe.Advance(f.task, pipeline.StatePlanned, pipeline.StateDesigned); err != nil {
		t.Fatal(err)
	}
	if err := f.pipe.Advance(f.task, pipeline.StateDesigned, pipeline.StateRunning); err != nil {
		t.Fatal(err)
	}
	r, tasks, err := f.s.Recover()
	if err != nil || r != 1 || tasks != 1 {
		t.Fatalf("recovered runs = %d, tasks = %d, err = %v", r, tasks, err)
	}
}

func TestNewDefaultsToOneWorker(t *testing.T) {
	f := newFixture(t, Config{Command: "x"}, budget.Limits{})
	if cap(f.s.slots) != 1 {
		t.Fatalf("slots = %d", cap(f.s.slots))
	}
}

func TestParallelJobsCannotBothPassACap(t *testing.T) {
	cmd, _ := fakeCopilot(t, "sleep 0.2")
	f := newFixture(t, Config{Command: cmd, Workers: 2}, budget.Limits{MaxRunsPerTask: 1})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = f.s.Do(context.Background(), f.job())
		}()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("exactly one job must run: %v, %v", errs[0], errs[1])
	}
}

func TestDoGivesTheAgentOnlyTheAllowlistedEnvironment(t *testing.T) {
	t.Setenv("GH_TOKEN", "secret")
	t.Setenv("UNLISTED_VAR", "leak")
	envFile := filepath.Join(t.TempDir(), "env")
	cmd, _ := fakeCopilot(t, `echo "[$GH_TOKEN][$UNLISTED_VAR][$HOME]" > `+envFile)
	f := newFixture(t, Config{Command: cmd, Workers: 1}, budget.Limits{})
	if _, err := f.s.Do(context.Background(), f.job()); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(envFile)
	if strings.Contains(string(got), "secret") || strings.Contains(string(got), "leak") {
		t.Fatalf("environment leaked: %s", got)
	}
	if strings.TrimSpace(string(got)) == "[][][]" {
		t.Fatal("HOME must be passed so the CLI can find its login")
	}
}

func TestDoAppliesResourceLimits(t *testing.T) {
	dir := t.TempDir()
	cmd := filepath.Join(dir, "busy")
	if err := os.WriteFile(cmd, []byte("#!/bin/sh\nwhile :; do :; done\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, Config{Command: cmd, Workers: 1, Limits: engine.Limits{CPUSeconds: 1}}, budget.Limits{})
	job := f.job()
	job.Timeout = 30 * time.Second
	out, err := f.s.Do(context.Background(), job)
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != runs.StatusFailed {
		t.Fatalf("status = %s", out.Status)
	}
}

func TestDoPassesPermissionRulesToTheEngine(t *testing.T) {
	cmd, argsFile := fakeCopilot(t, "")
	f := newFixture(t, Config{Command: cmd, Workers: 1}, budget.Limits{})
	job := f.job()
	job.AllowTools = []string{"shell(go:*)"}
	if _, err := f.s.Do(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(argsFile)
	for _, want := range []string{"--allow-tool=shell(go:*)", "--deny-tool=shell(git push:*)"} {
		if !strings.Contains(string(args), want) {
			t.Fatalf("missing %s in %s", want, args)
		}
	}
}

func TestDoMarksACancelledRun(t *testing.T) {
	cmd, _ := fakeCopilot(t, "sleep 30")
	f := newFixture(t, Config{Command: cmd, Workers: 1}, budget.Limits{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(300 * time.Millisecond); cancel() }()
	job := f.job()
	job.Timeout = time.Minute
	out, err := f.s.Do(ctx, job)
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != runs.StatusCancelled {
		t.Fatalf("status = %s", out.Status)
	}
}

func TestAnExplicitAllowlistReplacesTheDefault(t *testing.T) {
	t.Setenv("ONLY_THIS", "visible")
	t.Setenv("NOT_LISTED", "hidden")
	envFile := filepath.Join(t.TempDir(), "env")
	cmd, _ := fakeCopilot(t, `echo "[$ONLY_THIS][$NOT_LISTED][$HOME]" > `+envFile)
	f := newFixture(t, Config{Command: cmd, Workers: 1, AllowEnv: []string{"ONLY_THIS", "PATH"}}, budget.Limits{})
	if _, err := f.s.Do(context.Background(), f.job()); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(envFile)
	if strings.TrimSpace(string(got)) != "[visible][][]" {
		t.Fatalf("env = %s", got)
	}
}

func TestRecoverReportsDatabaseFailure(t *testing.T) {
	cmd, _ := fakeCopilot(t, "")
	f := newFixture(t, Config{Command: cmd, Workers: 1}, budget.Limits{})
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.Recover(); err == nil {
		t.Fatal("expected an error from a closed database")
	}
}

func TestDoReportsABudgetStoreFailure(t *testing.T) {
	cmd, _ := fakeCopilot(t, "")
	f := newFixture(t, Config{Command: cmd, Workers: 1}, budget.Limits{})
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Do(context.Background(), f.job()); err == nil {
		t.Fatal("expected an error from a closed database")
	}
}

func TestDoFailsTheRunWhenNoTemporaryDirectoryCanBeMade(t *testing.T) {
	cmd, _ := fakeCopilot(t, "")
	f := newFixture(t, Config{Command: cmd, Workers: 1}, budget.Limits{})
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "does-not-exist"))
	if _, err := f.s.Do(context.Background(), f.job()); err == nil {
		t.Fatal("expected error")
	}
	var status string
	if err := f.db.QueryRow(`SELECT status FROM runs`).Scan(&status); err != nil || status != "failed" {
		t.Fatalf("status = %q, err = %v", status, err)
	}
}
