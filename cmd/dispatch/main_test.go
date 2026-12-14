package main

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/store"
)

func TestStatusPrintsCounts(t *testing.T) {
	var out bytes.Buffer
	db := filepath.Join(t.TempDir(), "d.db")
	if err := run([]string{"status", "--db", db}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "tasks: 0") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestBackupCommand(t *testing.T) {
	var out bytes.Buffer
	dir := t.TempDir()
	db := filepath.Join(dir, "d.db")
	dest := filepath.Join(dir, "b.db")
	if err := run([]string{"backup", "--db", db, dest}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), dest) {
		t.Fatalf("output = %q", out.String())
	}
}

func TestUnknownCommand(t *testing.T) {
	if err := run([]string{"bogus"}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error")
	}
	if err := run(nil, &bytes.Buffer{}); err == nil {
		t.Fatal("expected usage error")
	}
}

func TestBackupNeedsDestination(t *testing.T) {
	if err := run([]string{"backup", "--db", filepath.Join(t.TempDir(), "d.db")}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestStatusListsStates(t *testing.T) {
	db := filepath.Join(t.TempDir(), "d.db")
	s, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO repos(id, name) VALUES('r1','example-org/example-repo')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pipeline.New(s.DB).CreateTask("r1", "Add example feature"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	var out bytes.Buffer
	if err := run([]string{"status", "--db", db}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "tasks: 1") || !strings.Contains(out.String(), "new: 1") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestBadDatabasePath(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "missing", "d.db")
	if err := run([]string{"status", "--db", bad}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error")
	}
	if err := run([]string{"backup", "--db", bad, "x.db"}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error")
	}
}

func fakeAgentScript(t *testing.T) string {
	t.Helper()
	script := `#!/bin/sh
prompt="$2"
case "$prompt" in
*"STAGE: design"*) answer='{\"decisions\":[\"d\"],\"files\":[\"feature.txt\"],\"test_plan\":[\"t\"]}';;
*) echo done > feature.txt; answer='implemented';;
esac
printf '{"type":"assistant.message","data":{"content":"%s","phase":"final_answer"}}\n' "$answer"
echo '{"type":"result","sessionId":"s1","exitCode":0}'
`
	path := filepath.Join(t.TempDir(), "copilot")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func newGitRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	repo := filepath.Join(t.TempDir(), "example-repo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return repo
}

func TestTryRunsATaskEndToEndWithAutoApprove(t *testing.T) {
	repo := newGitRepo(t)
	dir := t.TempDir()
	var out bytes.Buffer
	err := run([]string{
		"try", "--db", filepath.Join(dir, "d.db"), "--repo", repo, "--title", "Add the feature file",
		"--copilot", fakeAgentScript(t), "--worktrees", filepath.Join(dir, "wt"),
		"--verify", "test -f feature.txt", "--auto-approve",
	}, &out)
	if err != nil {
		t.Fatalf("err = %v\n%s", err, out.String())
	}
	for _, want := range []string{"auto-approved", "feature.txt", "verification: passed", "runs: 2"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output is missing %q:\n%s", want, out.String())
		}
	}
}

func TestTryAsksTheUserAndStopsOnNo(t *testing.T) {
	repo := newGitRepo(t)
	dir := t.TempDir()
	in = strings.NewReader("y\nn\n")
	t.Cleanup(func() { in = os.Stdin })
	var out bytes.Buffer
	err := run([]string{
		"try", "--db", filepath.Join(dir, "d.db"), "--repo", repo, "--title", "Add the feature file",
		"--copilot", fakeAgentScript(t), "--worktrees", filepath.Join(dir, "wt"), "--verify", "true",
	}, &out)
	if err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Fatalf("err = %v", err)
	}
}

func TestTryNeedsATitle(t *testing.T) {
	if err := run([]string{"try", "--db", filepath.Join(t.TempDir(), "d.db")}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestDefaultDatabaseDirectoryIsCreated(t *testing.T) {
	t.Chdir(t.TempDir())
	var out bytes.Buffer
	if err := run([]string{"status"}, &out); err != nil {
		t.Fatalf("status with the default database path: %v", err)
	}
	if _, err := os.Stat(filepath.Join("data", "dispatch.db")); err != nil {
		t.Fatal(err)
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestServeAnswersWithTheTokenAndStopsOnCancel(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	out := &lockedBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, []string{"--db", filepath.Join(dir, "d.db"), "--addr", "127.0.0.1:0", "--token-file", filepath.Join(dir, "token")}, out)
	}()
	var base string
	for i := 0; i < 100 && base == ""; i++ {
		if _, rest, ok := strings.Cut(out.String(), "listening on "); ok {
			base = strings.TrimSpace(strings.SplitN(rest, "\n", 2)[0])
		} else {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if base == "" {
		t.Fatalf("server did not start: %q", out.String())
	}
	token, err := os.ReadFile(filepath.Join(dir, "token"))
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", base+"/api/tasks", nil)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without a token: %v, %v", resp, err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("with a token: %v, %v", resp, err)
	}
	resp.Body.Close()
	if strings.Contains(out.String(), strings.TrimSpace(string(token))) {
		t.Fatal("the token must never be printed")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop")
	}
}

func TestServeRefusesANonLoopbackAddress(t *testing.T) {
	err := serve(context.Background(), []string{"--db", filepath.Join(t.TempDir(), "d.db"), "--addr", "0.0.0.0:0", "--token-file", filepath.Join(t.TempDir(), "t")}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("err = %v", err)
	}
}
