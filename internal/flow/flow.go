// Package flow drives one task through intake, design, code and review for the
// decision point, asking a human to approve each gate. It never pushes or merges.
package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/iafelix/agent-dispatch/internal/engine"
	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/runs"
	"github.com/iafelix/agent-dispatch/internal/scheduler"
	"github.com/iafelix/agent-dispatch/internal/worktree"
)

// Errors returned by Run.
var (
	ErrRejected  = errors.New("flow: the gate was not approved")
	ErrBadDesign = errors.New("flow: the design output is invalid")
)

const (
	maxDesignAttempts = 2
	maxSummaryChars   = 2000
	verifyOutputChars = 4000
	approver          = "local user"
)

var repoIDPattern = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// codeAllowTools lets the code stage edit files and run the Go toolchain, nothing else.
var codeAllowTools = []string{"write", "shell(go:*)", "shell(gofmt:*)", "shell(git status:*)", "shell(git diff:*)"}

// Approver asks a human to approve a gate and returns the answer.
type Approver func(stage, summary string) (bool, error)

// Deps are the pieces Run needs.
type Deps struct {
	DB    *sql.DB
	Pipe  *pipeline.Pipeline
	Runs  *runs.Runs
	Sched *scheduler.Scheduler
	WT    *worktree.Manager
	// Verify is the command Go runs in the worktree after the code stage, such as go test ./...
	Verify []string
}

// Request describes the task.
type Request struct {
	RepoPath      string
	Title         string
	Description   string
	Model         string
	Base          string
	DesignTimeout time.Duration
	CodeTimeout   time.Duration
}

// Design is the design stage output Go validates.
type Design struct {
	Decisions []string `json:"decisions"`
	Files     []string `json:"files"`
	TestPlan  []string `json:"test_plan"`
}

// Report is what the run produced.
type Report struct {
	TaskID       string
	Branch       string
	Worktree     string
	Files        []string
	VerifyOK     bool
	VerifyOutput string
	Duration     time.Duration
	Totals       runs.Totals
}

// Run executes the task and stops at review with the worktree kept for the user.
func Run(ctx context.Context, d Deps, req Request, approve Approver, w io.Writer) (Report, error) {
	start := time.Now()
	repoID, err := registerRepo(ctx, d.DB, req.RepoPath)
	if err != nil {
		return Report{}, err
	}
	taskID, err := d.Pipe.CreateTask(repoID, req.Title)
	if err != nil {
		return Report{}, err
	}
	rep := Report{TaskID: taskID}
	say(w, "task %s created for %s\n", taskID, repoID)

	if err := d.Pipe.Advance(taskID, pipeline.StateNew, pipeline.StateSized); err != nil {
		return rep, err
	}
	if err := gate(d, approve, taskID, pipeline.StageIntake, mustJSON(map[string]string{"title": req.Title, "description": req.Description})); err != nil {
		return rep, err
	}
	if err := d.Pipe.Advance(taskID, pipeline.StateSized, pipeline.StatePlanned); err != nil {
		return rep, err
	}

	design, err := runDesign(ctx, d, req, taskID, w)
	if err != nil {
		return rep, err
	}
	if err := gate(d, approve, taskID, pipeline.StageDesign, mustJSON(design)); err != nil {
		return rep, err
	}
	if err := d.Pipe.Advance(taskID, pipeline.StatePlanned, pipeline.StateDesigned); err != nil {
		return rep, err
	}

	rep.Branch = "task/" + taskID
	if rep.Worktree, err = d.WT.Create(ctx, req.RepoPath, taskID, rep.Branch, req.Base); err != nil {
		return rep, err
	}
	say(w, "worktree %s on branch %s\n", rep.Worktree, rep.Branch)
	if err := d.Pipe.Advance(taskID, pipeline.StateDesigned, pipeline.StateRunning); err != nil {
		return rep, err
	}

	if err := runCode(ctx, d, req, taskID, design, &rep, w); err != nil {
		return rep, err
	}
	if err := d.Pipe.Advance(taskID, pipeline.StateRunning, pipeline.StateReviewing); err != nil {
		return rep, err
	}

	summary := mustJSON(map[string]any{"files_changed": rep.Files, "verify_ok": rep.VerifyOK})
	if err := gate(d, approve, taskID, pipeline.StageReview, summary); err != nil {
		return rep, err
	}
	rep.Duration = time.Since(start)
	rep.Totals, err = d.Runs.TaskTotals(taskID)
	return rep, err
}

// gate stores a stage version, asks the human, and pins the approval to that version.
func gate(d Deps, approve Approver, taskID string, stage pipeline.Stage, output string) error {
	version, err := d.Pipe.AddVersion(taskID, stage, output)
	if err != nil {
		return err
	}
	ok, err := approve(string(stage), output)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: %s", ErrRejected, stage)
	}
	return d.Pipe.Approve(taskID, stage, version, approver)
}

func runDesign(ctx context.Context, d Deps, req Request, taskID string, w io.Writer) (Design, error) {
	prompt := designPrompt(req)
	var lastErr error
	for attempt := 1; attempt <= maxDesignAttempts; attempt++ {
		say(w, "design attempt %d\n", attempt)
		out, err := d.Sched.Do(ctx, scheduler.Job{
			TaskID: taskID, Stage: "design", Model: req.Model, Prompt: prompt, Dir: req.RepoPath, Timeout: req.DesignTimeout,
		})
		if err != nil {
			return Design{}, err
		}
		if out.Status != runs.StatusSucceeded {
			return Design{}, fmt.Errorf("flow: design run %s", out.Status)
		}
		design, perr := ParseDesign(out.Answer)
		if perr == nil {
			return design, nil
		}
		lastErr = perr
		prompt = designPrompt(req) + "\n\nYour previous answer was rejected: " + perr.Error() + ". Reply with the JSON object only."
	}
	return Design{}, fmt.Errorf("%w: %v", ErrBadDesign, lastErr)
}

func runCode(ctx context.Context, d Deps, req Request, taskID string, design Design, rep *Report, w io.Writer) error {
	say(w, "code stage running in %s\n", rep.Worktree)
	out, err := d.Sched.Do(ctx, scheduler.Job{
		TaskID: taskID, Stage: "code", Model: req.Model, Prompt: codePrompt(req, design), Dir: rep.Worktree,
		Timeout: req.CodeTimeout, AllowTools: codeAllowTools,
	})
	if err != nil {
		return err
	}
	if out.Status != runs.StatusSucceeded {
		_ = d.Pipe.Advance(taskID, pipeline.StateRunning, pipeline.StateFailed)
		return fmt.Errorf("flow: code run %s", out.Status)
	}
	if rep.Files, err = d.WT.Changed(ctx, rep.Worktree); err != nil {
		return err
	}
	rep.VerifyOK, rep.VerifyOutput = verify(ctx, d.Verify, rep.Worktree, req.CodeTimeout)
	say(w, "verification ok=%v, %d files changed\n", rep.VerifyOK, len(rep.Files))
	_, err = d.Pipe.AddVersion(taskID, pipeline.StageCode, mustJSON(map[string]any{
		"summary": clip(out.Answer, maxSummaryChars), "files_changed": rep.Files, "verify_ok": rep.VerifyOK,
	}))
	return err
}

func verify(ctx context.Context, cmd []string, dir string, timeout time.Duration) (bool, string) {
	if len(cmd) == 0 {
		return false, "no verification command configured"
	}
	res, err := engine.Run(ctx, engine.Spec{
		Command: cmd[0], Args: cmd[1:], Dir: dir, AllowEnv: engine.DefaultAllowEnv, Timeout: timeout,
		Limits: engine.Limits{CPUSeconds: int(timeout.Seconds()) * 2},
	})
	if err != nil {
		return false, err.Error()
	}
	return res.ExitCode == 0 && !res.TimedOut, clip(res.Stdout+res.Stderr, verifyOutputChars)
}

// ParseDesign extracts and validates the design JSON from an agent answer.
func ParseDesign(answer string) (Design, error) {
	start, end := strings.Index(answer, "{"), strings.LastIndex(answer, "}")
	if start < 0 || end < start {
		return Design{}, errors.New("no JSON object found")
	}
	var d Design
	if err := json.Unmarshal([]byte(answer[start:end+1]), &d); err != nil {
		return Design{}, err
	}
	if len(d.Files) == 0 || len(d.TestPlan) == 0 {
		return Design{}, errors.New("files and test_plan must not be empty")
	}
	for _, f := range d.Files {
		if filepath.IsAbs(f) || strings.Contains(filepath.ToSlash(filepath.Clean(f)), "../") || filepath.Clean(f) == ".." {
			return Design{}, fmt.Errorf("file %q must be a relative path inside the repository", f)
		}
	}
	return d, nil
}

func registerRepo(ctx context.Context, db *sql.DB, path string) (string, error) {
	if out, err := exec.CommandContext(ctx, "git", "-C", path, "rev-parse", "--show-toplevel").CombinedOutput(); err != nil {
		return "", fmt.Errorf("flow: %s is not a git repository: %s", path, strings.TrimSpace(string(out)))
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	id := repoIDPattern.ReplaceAllString(filepath.Base(abs), "-")
	_, err = db.ExecContext(ctx, `INSERT INTO repos(id, name) VALUES (?, ?) ON CONFLICT(id) DO NOTHING`, id, id)
	return id, err
}

func designPrompt(req Request) string {
	return "STAGE: design\n\nYou are the architect. Do not edit any file. Read the repository and design this task.\n\n" +
		"Task: " + req.Title + "\n" + req.Description + "\n\n" +
		"Reply with one JSON object and nothing else, with these keys: " +
		`"decisions" (list of short strings), "files" (relative paths you will change or add), "test_plan" (list of checks).`
}

func codePrompt(req Request, d Design) string {
	return "STAGE: code\n\nImplement this task in the current directory, following the approved design. Write the tests first, " +
		"keep the change small, run gofmt and go test, and do not commit, push or touch anything outside this directory.\n\n" +
		"Task: " + req.Title + "\n" + req.Description + "\n\nApproved design:\n" + mustJSON(d)
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func say(w io.Writer, format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }
