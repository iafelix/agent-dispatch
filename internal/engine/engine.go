// Package engine runs an agent CLI as an untrusted headless subprocess.
package engine

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const (
	defaultMaxOutputBytes = 1 << 20
	pipeDrainGrace        = 2 * time.Second
)

// Spec describes one agent run.
type Spec struct {
	Command string
	Args    []string
	Dir     string
	// Env is added after the sanitized parent environment.
	Env []string
	// KeepEnv names variables that survive credential stripping, for a CLI that needs its own.
	KeepEnv []string
	// Timeout is the wall-clock limit and is required.
	Timeout        time.Duration
	MaxOutputBytes int
}

// Result is the outcome of a run that started.
type Result struct {
	ExitCode  int
	Stdout    string
	Stderr    string
	Duration  time.Duration
	TimedOut  bool
	Cancelled bool
	Truncated bool
}

// credentialNames are always removed, because agents are untrusted and tracker writes belong to Go.
var credentialNames = map[string]bool{
	"GH_TOKEN":             true,
	"GITHUB_TOKEN":         true,
	"AZURE_DEVOPS_EXT_PAT": true,
}

var credentialSuffixes = []string{"_TOKEN", "_PAT", "_SECRET", "_PASSWORD", "_API_KEY"}

// Run starts the command and waits for it. It returns an error only when the
// process could not start; a non-zero exit, timeout or cancel is in Result.
func Run(ctx context.Context, spec Spec) (Result, error) {
	if spec.Timeout <= 0 {
		return Result{}, errors.New("engine: a timeout is required")
	}
	limit := spec.MaxOutputBytes
	if limit <= 0 {
		limit = defaultMaxOutputBytes
	}
	runCtx, stop := context.WithTimeout(ctx, spec.Timeout)
	defer stop()

	cmd := exec.CommandContext(runCtx, spec.Command, spec.Args...)
	cmd.Dir = spec.Dir
	cmd.Env = append(SanitizedEnv(os.Environ(), spec.KeepEnv), spec.Env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// Kill the whole group so children the agent started cannot outlive the run.
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = pipeDrainGrace
	stdout, stderr := &capped{limit: limit}, &capped{limit: limit}
	cmd.Stdout, cmd.Stderr = stdout, stderr

	start := time.Now()
	err := cmd.Start()
	if err != nil {
		return Result{}, err
	}
	waitErr := cmd.Wait()
	res := Result{
		Stdout:    stdout.buf.String(),
		Stderr:    stderr.buf.String(),
		Duration:  time.Since(start),
		Truncated: stdout.truncated || stderr.truncated,
		TimedOut:  errors.Is(runCtx.Err(), context.DeadlineExceeded),
		Cancelled: errors.Is(ctx.Err(), context.Canceled),
	}
	var exit *exec.ExitError
	switch {
	case waitErr == nil:
	case errors.As(waitErr, &exit):
		res.ExitCode = exit.ExitCode()
	default:
		res.ExitCode = -1
	}
	return res, nil
}

// SanitizedEnv returns env without credentials, except for names in keep.
func SanitizedEnv(env, keep []string) []string {
	kept := map[string]bool{}
	for _, k := range keep {
		kept[k] = true
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if !kept[name] && isCredential(name) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func isCredential(name string) bool {
	if credentialNames[name] {
		return true
	}
	for _, s := range credentialSuffixes {
		if strings.HasSuffix(name, s) {
			return true
		}
	}
	return false
}

// capped keeps at most limit bytes and reports whether it dropped any.
type capped struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *capped) Write(p []byte) (int, error) {
	room := c.limit - c.buf.Len()
	if room > 0 {
		n := min(room, len(p))
		c.buf.Write(p[:n])
		if n < len(p) {
			c.truncated = true
		}
	} else if len(p) > 0 {
		c.truncated = true
	}
	return len(p), nil
}
