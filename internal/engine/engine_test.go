package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fake writes an executable shell script and returns its path.
func fake(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunCapturesOutputAndExitCode(t *testing.T) {
	res, err := Run(context.Background(), Spec{Command: fake(t, `echo out; echo err >&2; exit 3`), Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 3 || strings.TrimSpace(res.Stdout) != "out" || strings.TrimSpace(res.Stderr) != "err" {
		t.Fatalf("result = %+v", res)
	}
}

func TestRunStripsCredentialsFromEnvironment(t *testing.T) {
	t.Setenv("GH_TOKEN", "secret-a")
	t.Setenv("AZURE_DEVOPS_EXT_PAT", "secret-b")
	t.Setenv("MY_SERVICE_TOKEN", "secret-c")
	t.Setenv("KEEP_ME", "visible")
	res, err := Run(context.Background(), Spec{
		Command: fake(t, `echo "[$GH_TOKEN][$AZURE_DEVOPS_EXT_PAT][$MY_SERVICE_TOKEN][$KEEP_ME]"`),
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(res.Stdout); got != "[][][][visible]" {
		t.Fatalf("env leaked or lost: %q", got)
	}
}

func TestRunKeepEnvOverridesTheDenyRules(t *testing.T) {
	t.Setenv("MY_SERVICE_TOKEN", "needed")
	res, err := Run(context.Background(), Spec{
		Command: fake(t, `echo "$MY_SERVICE_TOKEN"`),
		KeepEnv: []string{"MY_SERVICE_TOKEN"},
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(res.Stdout) != "needed" {
		t.Fatalf("stdout = %q", res.Stdout)
	}
}

func TestRunKillsTheWholeProcessGroupOnTimeout(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "child-survived")
	script := `(sleep 1; echo alive > ` + marker + `) &
sleep 30`
	start := time.Now()
	res, err := Run(context.Background(), Spec{Command: fake(t, script), Timeout: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if !res.TimedOut {
		t.Fatalf("expected TimedOut, got %+v", res)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("run was not stopped promptly")
	}
	time.Sleep(1500 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a child process outlived the timeout")
	}
}

func TestRunTruncatesLargeOutput(t *testing.T) {
	res, err := Run(context.Background(), Spec{
		Command:        fake(t, `yes x | head -c 100000`),
		Timeout:        5 * time.Second,
		MaxOutputBytes: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Stdout) != 1000 || !res.Truncated {
		t.Fatalf("len = %d, truncated = %v", len(res.Stdout), res.Truncated)
	}
}

func TestRunMissingCommand(t *testing.T) {
	if _, err := Run(context.Background(), Spec{Command: "/nonexistent/agent", Timeout: time.Second}); err == nil {
		t.Fatal("expected error")
	}
}

func TestRunRequiresATimeout(t *testing.T) {
	if _, err := Run(context.Background(), Spec{Command: fake(t, "true")}); err == nil {
		t.Fatal("a run without a timeout must be rejected")
	}
}

func TestRunStopsWhenContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	start := time.Now()
	res, err := Run(ctx, Spec{Command: fake(t, `sleep 30`), Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Cancelled || time.Since(start) > 5*time.Second {
		t.Fatalf("result = %+v", res)
	}
}
