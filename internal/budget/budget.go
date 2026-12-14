// Package budget decides whether a new agent run may start.
package budget

import (
	"errors"
	"fmt"
	"time"

	"github.com/iafelix/agent-dispatch/internal/runs"
)

// ErrPaused is returned while the global pause is on.
var ErrPaused = errors.New("budget: runs are paused")

// ExceededError names the limit that blocked a run.
type ExceededError struct {
	Limit string
	Used  int64
	Max   int64
}

func (e *ExceededError) Error() string {
	return fmt.Sprintf("budget: %s limit reached (%d of %d)", e.Limit, e.Used, e.Max)
}

// Limits are the caps. A zero value means no cap.
type Limits struct {
	MaxRunsPerTask    int
	MaxTokensPerTask  int64
	MaxNanoAIUPerTask int64
	MaxNanoAIUPerDay  int64
	// MaxCreditsPerRun is passed to the engine as a hard per-session cap.
	MaxCreditsPerRun int
}

// Guard checks limits against recorded usage.
type Guard struct {
	runs   *runs.Runs
	limits Limits
}

// New returns a Guard.
func New(r *runs.Runs, l Limits) *Guard { return &Guard{runs: r, limits: l} }

// Check returns an error when a new run for the task must not start.
func (g *Guard) Check(taskID string, now time.Time) error {
	paused, err := g.runs.Paused()
	if err != nil {
		return err
	}
	if paused {
		return ErrPaused
	}
	tot, err := g.runs.TaskTotals(taskID)
	if err != nil {
		return err
	}
	l := g.limits
	if l.MaxRunsPerTask > 0 && tot.Runs >= l.MaxRunsPerTask {
		return &ExceededError{"task runs", int64(tot.Runs), int64(l.MaxRunsPerTask)}
	}
	if l.MaxTokensPerTask > 0 && tot.Tokens >= l.MaxTokensPerTask {
		return &ExceededError{"task tokens", tot.Tokens, l.MaxTokensPerTask}
	}
	if l.MaxNanoAIUPerTask > 0 && tot.NanoAIU >= l.MaxNanoAIUPerTask {
		return &ExceededError{"task credits", tot.NanoAIU, l.MaxNanoAIUPerTask}
	}
	if l.MaxNanoAIUPerDay > 0 {
		day, err := g.runs.NanoAIUSince(startOfDay(now))
		if err != nil {
			return err
		}
		if day >= l.MaxNanoAIUPerDay {
			return &ExceededError{"daily credits", day, l.MaxNanoAIUPerDay}
		}
	}
	return nil
}

// Pause is the global pause and emergency stop: no new run starts until Resume.
func (g *Guard) Pause() error { return g.runs.Pause() }

// Resume lifts the global pause.
func (g *Guard) Resume() error { return g.runs.Resume() }

// RunCreditCap is the per-run credit cap to pass to the engine, or 0 for none.
func (g *Guard) RunCreditCap() int { return g.limits.MaxCreditsPerRun }

func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}
