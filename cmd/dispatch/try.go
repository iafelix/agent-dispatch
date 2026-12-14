package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/iafelix/agent-dispatch/internal/budget"
	"github.com/iafelix/agent-dispatch/internal/flow"
	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/runs"
	"github.com/iafelix/agent-dispatch/internal/scheduler"
	"github.com/iafelix/agent-dispatch/internal/store"
	"github.com/iafelix/agent-dispatch/internal/worktree"
)

const (
	defaultDesignTimeout = 10 * time.Minute
	defaultCodeTimeout   = 30 * time.Minute
	defaultMaxRuns       = 10
	nanoPerAIU           = 1e9
	summaryPreview       = 600
)

// in is where approvals are read from; tests replace it.
var in io.Reader = os.Stdin

// try is the stub driver for the decision point: one task through every gate, by hand.
func try(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("try", flag.ContinueOnError)
	dbPath := fs.String("db", defaultDB, "database path")
	repo := fs.String("repo", ".", "path of the git repository to work on")
	title := fs.String("title", "", "task title (required)")
	desc := fs.String("description", "", "task description")
	model := fs.String("model", "", "model to use; empty lets the CLI choose")
	base := fs.String("base", "main", "branch to cut the task branch from")
	cmd := fs.String("copilot", "copilot", "Copilot CLI command")
	wtRoot := fs.String("worktrees", "data/worktrees", "directory for task worktrees")
	verifyCmd := fs.String("verify", "go test ./...", "command run in the worktree after the code stage")
	maxCredits := fs.Int("max-credits", 0, "hard AI credit cap per run (0 means none; the CLI minimum is 30)")
	designTimeout := fs.Duration("design-timeout", defaultDesignTimeout, "wall-clock limit for the design stage")
	codeTimeout := fs.Duration("code-timeout", defaultCodeTimeout, "wall-clock limit for the code stage")
	auto := fs.Bool("auto-approve", false, "approve every gate without asking, for measurement runs only")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *title == "" {
		return errors.New("try needs --title")
	}
	s, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()

	pipe := pipeline.New(s.DB)
	r := runs.New(s.DB)
	limits := budget.Limits{MaxRunsPerTask: defaultMaxRuns, MaxCreditsPerRun: *maxCredits}
	deps := flow.Deps{
		DB: s.DB, Pipe: pipe, Runs: r,
		Sched:  scheduler.New(scheduler.Config{Command: *cmd, Workers: 1}, r, budget.New(r, limits), pipe),
		WT:     worktree.New(*wtRoot),
		Verify: strings.Fields(*verifyCmd),
	}
	if _, _, err := deps.Sched.Recover(); err != nil {
		return err
	}
	req := flow.Request{
		RepoPath: *repo, Title: *title, Description: *desc, Model: *model, Base: *base,
		DesignTimeout: *designTimeout, CodeTimeout: *codeTimeout,
	}
	if *auto {
		_, _ = fmt.Fprintln(out, "auto-approved: every gate is approved without asking (measurement run)")
	}
	approve := askApprover(bufio.NewReader(in), out)
	if *auto {
		approve = func(string, string) (bool, error) { return true, nil }
	}
	rep, err := flow.Run(context.Background(), deps, req, approve, out)
	if err != nil {
		return err
	}
	printReport(out, rep)
	return nil
}

func askApprover(input *bufio.Reader, out io.Writer) flow.Approver {
	return func(stage, summary string) (bool, error) {
		preview := summary
		if len(preview) > summaryPreview {
			preview = preview[:summaryPreview] + "…"
		}
		_, _ = fmt.Fprintf(out, "\n--- %s ---\n%s\nApprove %s? [y/N] ", stage, preview, stage)
		line, err := input.ReadString('\n')
		if err != nil && line == "" {
			return false, err
		}
		answer := strings.ToLower(strings.TrimSpace(line))
		return answer == "y" || answer == "yes", nil
	}
}

func printReport(out io.Writer, rep flow.Report) {
	verdict := "passed"
	if !rep.VerifyOK {
		verdict = "FAILED"
	}
	_, _ = fmt.Fprintf(out, "\ntask: %s\nbranch: %s\nworktree: %s\nfiles changed: %s\nverification: %s\n",
		rep.TaskID, rep.Branch, rep.Worktree, strings.Join(rep.Files, ", "), verdict)
	_, _ = fmt.Fprintf(out, "duration: %s\nruns: %d\ntokens: %d\ncredits (AIU): %.3f\n",
		rep.Duration.Round(time.Second), rep.Totals.Runs, rep.Totals.Tokens, float64(rep.Totals.NanoAIU)/nanoPerAIU)
	_, _ = fmt.Fprintln(out, "Nothing was pushed or merged. Review the worktree, then decide.")
}
