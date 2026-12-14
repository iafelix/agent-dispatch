package runs

import (
	"testing"
	"time"
)

func TestEveryOperationReportsDatabaseFailure(t *testing.T) {
	r, _ := newRuns(t)
	if err := r.db.Close(); err != nil {
		t.Fatal(err)
	}
	ops := map[string]func() error{
		"Start":           func() error { _, err := r.Start("t", "design", "copilot", ""); return err },
		"Finish":          func() error { return r.Finish(1, StatusSucceeded, 0, Usage{}) },
		"MarkInterrupted": func() error { _, err := r.MarkInterrupted(); return err },
		"TaskTotals":      func() error { _, err := r.TaskTotals("t"); return err },
		"NanoAIUSince":    func() error { _, err := r.NanoAIUSince(time.Now()); return err },
		"Pause":           func() error { return r.Pause() },
		"Resume":          func() error { return r.Resume() },
		"Paused":          func() error { _, err := r.Paused(); return err },
	}
	for name, op := range ops {
		if err := op(); err == nil {
			t.Errorf("%s: expected an error from a closed database", name)
		}
	}
}
