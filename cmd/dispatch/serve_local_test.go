package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iafelix/agent-dispatch/internal/flow"
	"github.com/iafelix/agent-dispatch/internal/store"
)

func TestServeStopsWhenItsLocalWorkerCannotContinue(t *testing.T) {
	old := runLocalWorker
	runLocalWorker = func(*flow.Service, context.Context, io.Writer) error { return errors.New("worker failed") }
	t.Cleanup(func() { runLocalWorker = old })
	dir := t.TempDir()
	var output bytes.Buffer
	err := serve(context.Background(), []string{"--no-self-update", "--addr", "127.0.0.1:0", "--db", filepath.Join(dir, "d.db"), "--token-file", filepath.Join(dir, "token")}, &output)
	if err == nil || !strings.Contains(err.Error(), "worker failed") {
		t.Fatalf("worker failure = %v", err)
	}
}

func TestServeRefusesToStartIfLocalExecutionRecoveryFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "d.db")
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := s.SaveRepository(store.Repository{Name: "example", Path: dir, Base: "main", Verify: []string{"true"}, LocalRuns: true})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.CreateRequest(store.TaskInput{RepoID: repo.ID, Title: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE task_requests SET status='running' WHERE task_id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`CREATE TRIGGER fail_recovery BEFORE UPDATE ON task_requests BEGIN SELECT RAISE(ABORT,'recovery failed'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	err = serve(context.Background(), []string{"--no-self-update", "--addr", "127.0.0.1:0", "--db", path, "--token-file", filepath.Join(dir, "token")}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "recovery failed") {
		t.Fatalf("recovery failure = %v", err)
	}
}
