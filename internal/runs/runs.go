// Package runs records every agent run with its usage, so budgets and recovery have one source.
package runs

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/iafelix/agent-dispatch/internal/store"
)

// Status is the state of a run.
type Status string

// Run statuses.
const (
	StatusRunning     Status = "running"
	StatusSucceeded   Status = "succeeded"
	StatusFailed      Status = "failed"
	StatusTimedOut    Status = "timed_out"
	StatusCancelled   Status = "cancelled"
	StatusInterrupted Status = "interrupted"
)

// ErrNotRunning is returned when a run was already finished or never existed.
var ErrNotRunning = errors.New("runs: run is not running")

const (
	pausedKey  = "paused"
	timeLayout = "2006-01-02T15:04:05.000Z"
)

// Usage is what a run consumed. Estimated is true when it was not reported by the engine.
type Usage struct {
	Input, Output, CacheRead, CacheWrite, Reasoning int64
	NanoAIU, PremiumRequests                        int64
	Estimated                                       bool
}

// Totals sums a task's finished and running runs.
type Totals struct {
	Runs      int   `json:"runs"`
	Tokens    int64 `json:"tokens"`
	NanoAIU   int64 `json:"nano_aiu"`
	Estimated bool  `json:"estimated"`
}

// Runs stores run records.
type Runs struct{ db *sql.DB }

// New returns Runs over db.
func New(db *sql.DB) *Runs { return &Runs{db: db} }

// Start records a run as running and returns its id. It commits before the
// caller starts the subprocess, so no database lock is held while it runs.
func (r *Runs) Start(taskID, stage, engine, model string) (int64, error) {
	var id int64
	err := r.db.QueryRow(
		`INSERT INTO runs(task_id, stage, engine, model) VALUES (?, ?, ?, ?) RETURNING id`,
		taskID, stage, engine, model).Scan(&id)
	return id, err
}

// Finish records the outcome of a running run. It succeeds once per run.
func (r *Runs) Finish(id int64, status Status, exitCode int, u Usage, models ...string) error {
	switch status {
	case StatusSucceeded, StatusFailed, StatusTimedOut, StatusCancelled, StatusInterrupted:
	case StatusRunning:
		return errors.New("runs: finishing a run as running")
	default:
		return fmt.Errorf("runs: %q is not a final status", status)
	}
	estimated := 0
	if u.Estimated {
		estimated = 1
	}
	reported, _ := json.Marshal(models)
	res, err := r.db.Exec(
		`UPDATE runs SET status = ?, exit_code = ?, input_tokens = ?, output_tokens = ?, cache_read_tokens = ?,
		 cache_write_tokens = ?, reasoning_tokens = ?, nano_aiu = ?, premium_requests = ?, estimated = ?,
		 reported_models = ?, finished_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
		 WHERE id = ? AND status = 'running'`,
		status, exitCode, u.Input, u.Output, u.CacheRead, u.CacheWrite, u.Reasoning, u.NanoAIU, u.PremiumRequests,
		estimated, string(reported), id)
	if err != nil {
		return err
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotRunning
	}
	return nil
}

// Models includes failed attempts because a retry keeps their worktree edits.
func (r *Runs) Models(taskID, stage string) ([]string, error) {
	history, err := store.Collect(r.db, func(row *sql.Rows) ([]string, error) {
		var body string
		if err := row.Scan(&body); err != nil {
			return nil, err
		}
		var models []string
		if err := json.Unmarshal([]byte(body), &models); err != nil {
			return nil, err
		}
		if len(models) == 0 {
			return nil, errors.New("model identity is missing from an earlier run; create a new task for independent review")
		}
		return models, nil
	}, `SELECT reported_models FROM runs WHERE task_id=? AND stage=? ORDER BY id`, taskID, stage)
	if err != nil {
		return nil, err
	}
	var models []string
	for _, entry := range history {
		models = append(models, entry...)
	}
	slices.Sort(models)
	return slices.Compact(models), nil
}

// MarkInterrupted flags runs left running by a previous process. Their
// worktrees are kept so the user can resume or restart.
func (r *Runs) MarkInterrupted() (int64, error) {
	res, err := r.db.Exec(
		`UPDATE runs SET status = 'interrupted', finished_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now') WHERE status = 'running'`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// TaskTotals sums the runs of one task.
func (r *Runs) TaskTotals(taskID string) (Totals, error) {
	var t Totals
	err := r.db.QueryRow(
		`SELECT COUNT(*), COALESCE(SUM(input_tokens + output_tokens), 0), COALESCE(SUM(nano_aiu), 0), COALESCE(MAX(estimated),0)
		 FROM runs WHERE task_id = ?`, taskID).Scan(&t.Runs, &t.Tokens, &t.NanoAIU, &t.Estimated)
	return t, err
}

// NanoAIUSince sums the credits of runs started at or after since.
func (r *Runs) NanoAIUSince(since time.Time) (int64, error) {
	var n int64
	err := r.db.QueryRow(
		`SELECT COALESCE(SUM(nano_aiu), 0) FROM runs WHERE started_at >= ?`,
		since.UTC().Format(timeLayout)).Scan(&n)
	return n, err
}

// Pause blocks new runs until Resume is called.
func (r *Runs) Pause() error { return r.setPaused("1") }

// Resume lifts the global pause.
func (r *Runs) Resume() error { return r.setPaused("0") }

func (r *Runs) setPaused(v string) error {
	_, err := r.db.Exec(
		`INSERT INTO settings(key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		pausedKey, v)
	return err
}

// Paused reports whether new runs are blocked.
func (r *Runs) Paused() (bool, error) {
	var v string
	err := r.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, pausedKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return v == "1", err
}
