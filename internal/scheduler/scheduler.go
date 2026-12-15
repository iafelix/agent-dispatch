// Package scheduler ties the budget guard, run records and engine runner together.
package scheduler

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/iafelix/agent-dispatch/internal/budget"
	"github.com/iafelix/agent-dispatch/internal/engine"
	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/runs"
)

// charsPerToken is a rough rule of thumb, used only when an engine reports no usage.
const charsPerToken = 4

// Config sets the engine command and the number of parallel runs.
type Config struct {
	Command string
	Workers int
	// KeepEnv names credential variables the CLI needs, such as its own login token.
	KeepEnv []string
	// AllowEnv is the allowlist passed to the agent. Nil means engine.DefaultAllowEnv plus KeepEnv.
	AllowEnv []string
	// Limits caps each run's CPU time and the size of files it writes.
	Limits engine.Limits
}

// Job is one agent run for one task stage.
type Job struct {
	TaskID  string
	Stage   string
	Model   string
	Prompt  string
	Dir     string
	Timeout time.Duration
	// AllowTools, DenyTools and AllowURLs are this stage's permission rules, on top of the engine's default denials.
	AllowTools []string
	DenyTools  []string
	AllowURLs  []string
	NoTools    bool
}

// Outcome is what the caller gets back from a run that started.
type Outcome struct {
	RunID     int64
	Status    runs.Status
	ExitCode  int
	Usage     runs.Usage
	Stdout    string
	Answer    string
	SessionID string
	Models    []string
}

// Scheduler runs jobs under the budget guard with a bounded number in parallel.
type Scheduler struct {
	cfg   Config
	runs  *runs.Runs
	guard *budget.Guard
	pipe  *pipeline.Pipeline
	slots chan struct{}
	// gate makes the budget check and the run start one step, so parallel jobs cannot both pass a cap.
	gate sync.Mutex
}

// New returns a Scheduler. Fewer than one worker means one.
func New(cfg Config, r *runs.Runs, g *budget.Guard, p *pipeline.Pipeline) *Scheduler {
	if cfg.Workers < 1 {
		cfg.Workers = 1
	}
	return &Scheduler{cfg: cfg, runs: r, guard: g, pipe: p, slots: make(chan struct{}, cfg.Workers)}
}

// Do waits for a free slot, checks the budget, runs the agent and records the result.
// It returns an error when the job could not run: the budget refused it, the
// context ended while waiting, or the command could not start.
func (s *Scheduler) Do(ctx context.Context, job Job) (Outcome, error) {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return Outcome{}, ctx.Err()
	}
	id, err := s.begin(job)
	if err != nil {
		return Outcome{}, err
	}
	return s.execute(ctx, id, job)
}

func (s *Scheduler) begin(job Job) (int64, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	if err := s.guard.Check(job.TaskID, time.Now()); err != nil {
		return 0, err
	}
	return s.runs.Start(job.TaskID, job.Stage, "copilot", job.Model)
}

func (s *Scheduler) execute(ctx context.Context, id int64, job Job) (Outcome, error) {
	dir, err := os.MkdirTemp("", "dispatch-usage-")
	if err != nil {
		return s.fail(id, err)
	}
	defer os.RemoveAll(dir)
	usageFile := filepath.Join(dir, "usage.json")

	res, err := engine.Run(ctx, engine.Spec{
		Command: s.cfg.Command,
		Args: engine.CopilotArgs(engine.CopilotOptions{
			Prompt: job.Prompt, Model: job.Model, MaxCredits: s.guard.RunCreditCap(), UsageFile: usageFile,
			AllowTools: job.AllowTools, DenyTools: job.DenyTools, AllowURLs: job.AllowURLs, NoTools: job.NoTools,
		}),
		Dir:      job.Dir,
		KeepEnv:  s.cfg.KeepEnv,
		AllowEnv: s.allowEnv(),
		Limits:   s.cfg.Limits,
		Timeout:  job.Timeout,
	})
	if err != nil {
		return s.fail(id, err)
	}

	usage, models := usageOf(usageFile, job, res)
	out := Outcome{RunID: id, ExitCode: res.ExitCode, Stdout: res.Stdout, Status: statusOf(res), Usage: usage, Models: models}
	if a, err := engine.ParseCopilotAnswer(res.Stdout); err == nil {
		out.Answer = a
	}
	if r, err := engine.ParseCopilotResult(res.Stdout); err == nil {
		out.SessionID = r.SessionID
	}
	if err := s.runs.Finish(id, out.Status, out.ExitCode, out.Usage, out.Models...); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Scheduler) allowEnv() []string {
	if s.cfg.AllowEnv != nil {
		return s.cfg.AllowEnv
	}
	return append(append([]string{}, engine.DefaultAllowEnv...), s.cfg.KeepEnv...)
}

// fail closes a run that never produced a result, then reports the cause.
func (s *Scheduler) fail(id int64, cause error) (Outcome, error) {
	err := s.runs.Finish(id, runs.StatusFailed, -1, runs.Usage{})
	return Outcome{RunID: id, Status: runs.StatusFailed, ExitCode: -1}, errors.Join(cause, err)
}

// Recover runs once at startup. It flags runs and tasks a previous process left
// running, so the user can resume or restart them. Worktrees are kept.
func (s *Scheduler) Recover() (runCount, taskCount int64, err error) {
	if runCount, err = s.runs.MarkInterrupted(); err != nil {
		return 0, 0, err
	}
	taskCount, err = s.pipe.MarkInterrupted()
	return runCount, taskCount, err
}

func statusOf(res engine.Result) runs.Status {
	switch {
	case res.TimedOut:
		return runs.StatusTimedOut
	case res.Cancelled:
		return runs.StatusCancelled
	case res.ExitCode != 0:
		return runs.StatusFailed
	default:
		return runs.StatusSucceeded
	}
}

// usageOf prefers what the engine reported and falls back to a labeled estimate.
func usageOf(usageFile string, job Job, res engine.Result) (runs.Usage, []string) {
	u, err := engine.ParseCopilotUsage(usageFile)
	if err != nil {
		return runs.Usage{
			Input:     int64(len(job.Prompt) / charsPerToken),
			Output:    int64(len(res.Stdout) / charsPerToken),
			Estimated: true,
		}, nil
	}
	out := runs.Usage{NanoAIU: u.NanoAIU, PremiumRequests: int64(math.Ceil(u.PremiumRequests))}
	models := make([]string, 0, len(u.Models))
	for name, m := range u.Models {
		models = append(models, name)
		out.Input += int64(m.InputTokens)
		out.Output += int64(m.OutputTokens)
		out.CacheRead += int64(m.CacheReadTokens)
		out.CacheWrite += int64(m.CacheWriteTokens)
		out.Reasoning += int64(m.ReasoningTokens)
	}
	sort.Strings(models)
	return out, models
}
