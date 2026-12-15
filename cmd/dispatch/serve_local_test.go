package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iafelix/agent-dispatch/internal/api"
	"github.com/iafelix/agent-dispatch/internal/flow"
	"github.com/iafelix/agent-dispatch/internal/store"
)

func TestServeClosesEventStreamsDuringShutdown(t *testing.T) {
	for _, workerFailure := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancel", true: "worker failure"}[workerFailure], func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			oldListen, oldWorker := listenTCP, runLocalWorker
			listenTCP = func(string, string) (net.Listener, error) { return ln, nil }
			failWorker := make(chan struct{})
			runLocalWorker = func(_ *flow.Service, ctx context.Context, _ io.Writer) error {
				select {
				case <-ctx.Done():
					return nil
				case <-failWorker:
					return errors.New("worker failed")
				}
			}
			t.Cleanup(func() { listenTCP, runLocalWorker = oldListen, oldWorker })
			dir := t.TempDir()
			tokenPath := filepath.Join(dir, "token")
			token, err := api.LoadOrCreateToken(tokenPath)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- serve(ctx, []string{"--no-self-update", "--db", filepath.Join(dir, "d.db"), "--addr", ln.Addr().String(), "--token-file", tokenPath}, io.Discard)
			}()
			client := &http.Client{Timeout: 10 * time.Second}
			req, err := http.NewRequest("GET", "http://"+ln.Addr().String()+"/api/events", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			first, err := bufio.NewReader(resp.Body).ReadString('\n')
			if err != nil || resp.StatusCode != http.StatusOK || first != ": connected\n" {
				t.Fatalf("event stream: status=%d, first=%q, err=%v", resp.StatusCode, first, err)
			}
			start := time.Now()
			if workerFailure {
				close(failWorker)
			} else {
				cancel()
			}
			select {
			case err := <-done:
				if workerFailure {
					if err == nil || !strings.Contains(err.Error(), "worker failed") {
						t.Fatalf("worker error lost: %v", err)
					}
				} else if err != nil {
					t.Fatalf("cancel returned an error: %v", err)
				}
				if errors.Is(err, context.DeadlineExceeded) || time.Since(start) >= shutdownGraceDelay/2 {
					t.Fatalf("shutdown waited for its deadline: elapsed=%v, err=%v", time.Since(start), err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("server did not stop with an open event stream")
			}
			if _, err := io.ReadAll(resp.Body); err != nil {
				t.Fatalf("event stream did not close cleanly: %v", err)
			}
		})
	}
}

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
