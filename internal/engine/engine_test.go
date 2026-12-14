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

func TestRunAllowlistPassesOnlyListedVariables(t *testing.T) {
	t.Setenv("KEEP_ME", "kept")
	t.Setenv("DROP_ME", "dropped")
	res, err := Run(context.Background(), Spec{
		Command:  fake(t, `echo "[$KEEP_ME][$DROP_ME][$EXPLICIT]"`),
		AllowEnv: []string{"KEEP_ME", "PATH"},
		Env:      []string{"EXPLICIT=yes"},
		Timeout:  5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(res.Stdout); got != "[kept][][yes]" {
		t.Fatalf("stdout = %q", got)
	}
}

func TestRunAllowlistStillStripsCredentials(t *testing.T) {
	t.Setenv("GH_TOKEN", "secret")
	res, err := Run(context.Background(), Spec{
		Command:  fake(t, `echo "[$GH_TOKEN]"`),
		AllowEnv: []string{"GH_TOKEN", "PATH"},
		Timeout:  5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(res.Stdout); got != "[]" {
		t.Fatalf("credential leaked through the allowlist: %q", got)
	}
}

func TestRunCPULimitStopsABusyProcess(t *testing.T) {
	start := time.Now()
	res, err := Run(context.Background(), Spec{
		Command: fake(t, `while :; do :; done`),
		Limits:  Limits{CPUSeconds: 1},
		Timeout: 30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.TimedOut || res.ExitCode == 0 {
		t.Fatalf("expected the CPU limit to stop it, got %+v", res)
	}
	if time.Since(start) > 15*time.Second {
		t.Fatal("CPU limit did not stop the process promptly")
	}
}

func TestRunFileSizeLimitStopsALargeWrite(t *testing.T) {
	out := filepath.Join(t.TempDir(), "big")
	res, err := Run(context.Background(), Spec{
		Command: fake(t, `head -c 2000000 /dev/zero > `+out),
		Limits:  Limits{MaxFileBytes: 100000},
		Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode == 0 {
		t.Fatalf("expected a failure, got %+v", res)
	}
	if info, err := os.Stat(out); err != nil || info.Size() > 101024 {
		t.Fatalf("file size = %v, err = %v", info, err)
	}
}

func TestRunWithLimitsKeepsArgumentsIntact(t *testing.T) {
	res, err := Run(context.Background(), Spec{
		Command: fake(t, `printf '%s|%s' "$1" "$2"`),
		Args:    []string{"two words", `quote'"s`},
		Limits:  Limits{CPUSeconds: 5, MaxFileBytes: 1 << 20},
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stdout != `two words|quote'"s` {
		t.Fatalf("stdout = %q", res.Stdout)
	}
}

func TestRunRejectsNegativeLimits(t *testing.T) {
	if _, err := Run(context.Background(), Spec{Command: fake(t, "true"), Limits: Limits{CPUSeconds: -1}, Timeout: time.Second}); err == nil {
		t.Fatal("expected error")
	}
}

func TestRunReportsAProcessThatHoldsItsOutputOpenAfterExit(t *testing.T) {
	// The script exits at once but leaves a child holding stdout, so Wait gives up
	// after its grace period with an error that is not an exit status.
	res, err := Run(context.Background(), Spec{Command: fake(t, `sleep 6 &`), Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != -1 {
		t.Fatalf("exit code = %d, want -1", res.ExitCode)
	}
}
