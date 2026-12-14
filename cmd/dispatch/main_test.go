package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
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

func TestDefaultDatabaseDirectoryFailureIsReported(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("data", []byte("a file where the directory should be"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"status"}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error when data is a file")
	}
}

func TestTryStopsWhenTheTerminalCloses(t *testing.T) {
	repo := newGitRepo(t)
	dir := t.TempDir()
	in = strings.NewReader("")
	t.Cleanup(func() { in = os.Stdin })
	err := run([]string{
		"try", "--db", filepath.Join(dir, "d.db"), "--repo", repo, "--title", "x",
		"--copilot", fakeAgentScript(t), "--worktrees", filepath.Join(dir, "wt"), "--verify", "true",
	}, &bytes.Buffer{})
	if err == nil {
		t.Fatal("expected an error when no answer can be read")
	}
}

func TestTryReportsAFailedVerification(t *testing.T) {
	repo := newGitRepo(t)
	dir := t.TempDir()
	var out bytes.Buffer
	err := run([]string{
		"try", "--db", filepath.Join(dir, "d.db"), "--repo", repo, "--title", "x",
		"--copilot", fakeAgentScript(t), "--worktrees", filepath.Join(dir, "wt"),
		"--verify", "false", "--auto-approve",
	}, &out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "verification: FAILED") {
		t.Fatalf("output = %s", out.String())
	}
}

func TestServeReportsStartupFailures(t *testing.T) {
	dir := t.TempDir()
	loose := filepath.Join(dir, "loose")
	if err := os.WriteFile(loose, []byte(strings.Repeat("a", 40)), 0o644); err != nil {
		t.Fatal(err)
	}
	args := func(extra ...string) []string {
		return append([]string{"--db", filepath.Join(dir, "d.db"), "--addr", "127.0.0.1:0"}, extra...)
	}
	if err := serve(context.Background(), args("--token-file", loose), &bytes.Buffer{}); err == nil {
		t.Error("a world-readable token file must stop the server")
	}
	if err := serve(context.Background(), []string{"--db", dir, "--addr", "127.0.0.1:0", "--token-file", filepath.Join(dir, "t2")}, &bytes.Buffer{}); err == nil {
		t.Error("an unusable database path must stop the server")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if err := serve(context.Background(), []string{"--db", filepath.Join(dir, "d2.db"), "--addr", ln.Addr().String(), "--token-file", filepath.Join(dir, "t3")}, &bytes.Buffer{}); err == nil {
		t.Error("an address already in use must stop the server")
	}
	if err := serve(context.Background(), []string{"--bogus"}, &bytes.Buffer{}); err == nil {
		t.Error("an unknown flag must be reported")
	}
}

func TestServeCreatesTheDefaultTokenDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	out := &lockedBuffer{}
	done := make(chan error, 1)
	go func() { done <- serve(ctx, []string{"--addr", "127.0.0.1:0"}, out) }()
	for i := 0; i < 100 && !strings.Contains(out.String(), "listening on"); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join("data", "api-token")); err != nil {
		t.Fatal(err)
	}
}

// brokenDB returns a migrated database from which one table has been dropped, so a
// command that touches it fails after the database opened fine.
func brokenDB(t *testing.T, drop string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "d.db")
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec("DROP TABLE " + drop); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMainReportsAnErrorAndExits(t *testing.T) {
	oldArgs, oldExit := os.Args, exit
	t.Cleanup(func() { os.Args, exit = oldArgs, oldExit })
	code := -1
	exit = func(c int) { code = c }
	os.Args = []string{"dispatch", "no-such-command"}
	main()
	if code != 1 {
		t.Fatalf("exit code = %d", code)
	}
}

func TestMainReturnsNormallyOnSuccess(t *testing.T) {
	oldArgs, oldExit := os.Args, exit
	t.Cleanup(func() { os.Args, exit = oldArgs, oldExit })
	exit = func(int) { t.Fatal("exit must not be called on success") }
	os.Args = []string{"dispatch", "status", "--db", filepath.Join(t.TempDir(), "d.db")}
	main()
}

func TestFlagErrorsAreReported(t *testing.T) {
	for _, args := range [][]string{{"status", "--bogus"}, {"try", "--bogus"}} {
		if err := run(args, &bytes.Buffer{}); err == nil {
			t.Errorf("%v: expected error", args)
		}
	}
}

func TestStatusReportsAFailureCountingTasks(t *testing.T) {
	if err := run([]string{"status", "--db", brokenDB(t, "tasks")}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestBackupReportsAnExistingDestination(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "b.db")
	if err := os.WriteFile(dest, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"backup", "--db", filepath.Join(dir, "d.db"), dest}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestServeStopsOnATerminationSignal(t *testing.T) {
	dir := t.TempDir()
	out := &lockedBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- run([]string{"serve", "--db", filepath.Join(dir, "d.db"), "--addr", "127.0.0.1:0", "--token-file", filepath.Join(dir, "token")}, out)
	}()
	for i := 0; i < 100 && !strings.Contains(out.String(), "listening on"); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server ignored SIGTERM")
	}
}

func TestServeReportsAFailureStartingTheDefaultTokenDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("data", []byte("a file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := serve(context.Background(), []string{"--addr", "127.0.0.1:0"}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestServeReportsFailuresMarkingInterruptedWork(t *testing.T) {
	for _, drop := range []string{"runs", "tasks"} {
		args := []string{"--db", brokenDB(t, drop), "--addr", "127.0.0.1:0", "--token-file", filepath.Join(t.TempDir(), "token")}
		if err := serve(context.Background(), args, &bytes.Buffer{}); err == nil {
			t.Errorf("a missing %s table must stop the server", drop)
		}
	}
}

func TestTryReportsStartupFailures(t *testing.T) {
	dir := t.TempDir()
	if err := run([]string{"try", "--db", dir, "--title", "x"}, &bytes.Buffer{}); err == nil {
		t.Error("a database path that is a directory must fail")
	}
	if err := run([]string{"try", "--db", brokenDB(t, "runs"), "--title", "x"}, &bytes.Buffer{}); err == nil {
		t.Error("a database that cannot be recovered must fail")
	}
}

func TestApproverShortensALongSummary(t *testing.T) {
	var out bytes.Buffer
	ask := askApprover(bufio.NewReader(strings.NewReader("yes\n")), &out)
	ok, err := ask("design", strings.Repeat("x", summaryPreview*2))
	if err != nil || !ok {
		t.Fatalf("ok = %v, err = %v", ok, err)
	}
	if strings.Count(out.String(), "x") > summaryPreview {
		t.Fatal("the summary was not shortened")
	}
}

func TestServeReportsAFailurePurgingOldEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO events(kind, task_id, at) VALUES ('task.created', 't', '2020-01-01T00:00:00.000Z')`,
		`CREATE TRIGGER refuse BEFORE DELETE ON events BEGIN SELECT RAISE(ABORT, 'injected'); END`,
	} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	args := []string{"--db", path, "--addr", "127.0.0.1:0", "--token-file", filepath.Join(t.TempDir(), "token")}
	if err := serve(context.Background(), args, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "injected") {
		t.Fatalf("err = %v", err)
	}
}

func TestServeServesTheUIPageWithoutAToken(t *testing.T) {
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
	resp, err := http.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	// 200 once the UI is built, 503 with the placeholder; never a demand for a token.
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "script-src 'self'") {
		t.Fatal("the page must carry the content security policy")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestVersionPrintsTheBuildVersion(t *testing.T) {
	old := version
	version = "v1.2.3"
	t.Cleanup(func() { version = old })
	var out bytes.Buffer
	if err := run([]string{"version"}, &out); err != nil || out.String() != "dispatch v1.2.3\n" {
		t.Fatalf("out = %q, err = %v", out.String(), err)
	}
	closed, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	if err := run([]string{"version"}, closed); err == nil {
		t.Fatal("a failed write must be reported")
	}
}

func TestUpdateBeforeServeWarnsAndContinuesAfterCheckFailure(t *testing.T) {
	oldVersion, oldCheck := version, checkForUpdate
	version = "v1.0.0"
	checkForUpdate = func(context.Context, string) (string, bool, error) {
		return "", false, errors.New("offline")
	}
	t.Cleanup(func() {
		version, checkForUpdate = oldVersion, oldCheck
	})
	var out bytes.Buffer
	if err := updateBeforeServe(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "warning: self-update check failed; continuing with v1.0.0: offline") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestUpdateBeforeServeRestartsAfterInstallingUpdate(t *testing.T) {
	oldVersion, oldCheck, oldRestart := version, checkForUpdate, restartSelf
	version = "v1.0.0"
	checkForUpdate = func(context.Context, string) (string, bool, error) {
		return "v1.1.0", true, nil
	}
	restarted := false
	restartSelf = func() error {
		restarted = true
		return nil
	}
	t.Cleanup(func() {
		version, checkForUpdate, restartSelf = oldVersion, oldCheck, oldRestart
	})
	var out bytes.Buffer
	if err := updateBeforeServe(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	if !restarted || !strings.Contains(out.String(), "updated to v1.1.0; restarting") {
		t.Fatalf("restarted = %v, output = %q", restarted, out.String())
	}
}

func TestUpdateBeforeServeReturnsWarningWriteFailure(t *testing.T) {
	oldCheck := checkForUpdate
	checkForUpdate = func(context.Context, string) (string, bool, error) {
		return "", false, errors.New("offline")
	}
	t.Cleanup(func() { checkForUpdate = oldCheck })
	if err := updateBeforeServe(context.Background(), failingWriter{}); err == nil {
		t.Fatal("expected writer error")
	}
}

func TestUpdateBeforeServeReturnsRestartOutputFailure(t *testing.T) {
	oldCheck := checkForUpdate
	checkForUpdate = func(context.Context, string) (string, bool, error) {
		return "v1.1.0", true, nil
	}
	t.Cleanup(func() { checkForUpdate = oldCheck })
	if err := updateBeforeServe(context.Background(), failingWriter{}); err == nil {
		t.Fatal("expected restart output failure")
	}
}

func TestUpdateBeforeServeReturnsRestartFailure(t *testing.T) {
	oldVersion, oldCheck, oldRestart := version, checkForUpdate, restartSelf
	version = "v1.0.0"
	checkForUpdate = func(context.Context, string) (string, bool, error) {
		return "v1.1.0", true, nil
	}
	restartSelf = func() error { return errors.New("restart failed") }
	t.Cleanup(func() {
		version, checkForUpdate, restartSelf = oldVersion, oldCheck, oldRestart
	})
	if err := updateBeforeServe(context.Background(), &bytes.Buffer{}); err == nil || err.Error() != "restart failed" {
		t.Fatalf("err = %v", err)
	}
}

func TestServeNoSelfUpdateSkipsCheck(t *testing.T) {
	oldVersion, oldCheck := version, checkForUpdate
	version = "v1.0.0"
	checkForUpdate = func(context.Context, string) (string, bool, error) {
		t.Fatal("self-update check must be skipped")
		return "", false, nil
	}
	t.Cleanup(func() {
		version, checkForUpdate = oldVersion, oldCheck
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dir := t.TempDir()
	err := serve(ctx, []string{
		"--db", filepath.Join(dir, "d.db"),
		"--addr", "127.0.0.1:0",
		"--token-file", filepath.Join(dir, "token"),
		"--no-self-update",
	}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
}

func TestServeReturnsSelfUpdateOutputFailure(t *testing.T) {
	oldCheck := checkForUpdate
	checkForUpdate = func(context.Context, string) (string, bool, error) {
		return "", false, errors.New("offline")
	}
	t.Cleanup(func() { checkForUpdate = oldCheck })

	err := serve(context.Background(), []string{
		"--db", filepath.Join(t.TempDir(), "d.db"),
		"--addr", "127.0.0.1:0",
		"--token-file", filepath.Join(t.TempDir(), "token"),
	}, failingWriter{})
	if err == nil {
		t.Fatal("expected update warning output failure")
	}
}

type failingListener struct{}

func (failingListener) Accept() (net.Conn, error) { return nil, errors.New("listener accept failed") }
func (failingListener) Close() error              { return nil }
func (failingListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7878}
}

func TestServeReturnsServerFailure(t *testing.T) {
	oldListen := listenTCP
	listenTCP = func(string, string) (net.Listener, error) { return failingListener{}, nil }
	t.Cleanup(func() { listenTCP = oldListen })

	err := serve(context.Background(), []string{
		"--db", filepath.Join(t.TempDir(), "d.db"),
		"--addr", "127.0.0.1:0",
		"--token-file", filepath.Join(t.TempDir(), "token"),
		"--no-self-update",
	}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "listener accept failed") {
		t.Fatalf("error = %v", err)
	}
}

func TestRestartExecutesCurrentBinary(t *testing.T) {
	oldExecutablePath, oldExec := executablePath, execProcess
	expectedPath := "/tmp/dispatch-test"
	executablePath = func() (string, error) { return expectedPath, nil }
	called := false
	execProcess = func(path string, args, env []string) error {
		called = true
		if path != expectedPath || len(args) == 0 || len(env) == 0 {
			t.Fatalf("exec path = %q, args = %v, env length = %d", path, args, len(env))
		}
		return nil
	}
	t.Cleanup(func() {
		executablePath, execProcess = oldExecutablePath, oldExec
	})
	if err := restart(); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("process replacement was not invoked")
	}
}

func TestRestartReturnsExecutableLookupFailure(t *testing.T) {
	oldExecutablePath := executablePath
	executablePath = func() (string, error) { return "", errors.New("lookup failed") }
	t.Cleanup(func() { executablePath = oldExecutablePath })
	if err := restart(); err == nil || !strings.Contains(err.Error(), "lookup failed") {
		t.Fatalf("err = %v", err)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
