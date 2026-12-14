// Package engine runs an agent CLI as an untrusted headless subprocess.
package engine

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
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
	// AllowEnv, when set, switches to an allowlist: only these parent variables are passed,
	// and credentials are still stripped unless named in KeepEnv.
	AllowEnv []string
	// Limits caps CPU time and the size of any file the run writes.
	Limits Limits
	// Timeout is the wall-clock limit and is required.
	Timeout        time.Duration
	MaxOutputBytes int
}

// DefaultAllowEnv is the minimal environment a CLI needs to start: no tokens, no proxies, no editor state.
var DefaultAllowEnv = []string{"PATH", "HOME", "USER", "LOGNAME", "LANG", "LC_ALL", "TERM", "TMPDIR", "SHELL"}

// Limits are per-process resource caps. A zero value means no cap.
type Limits struct {
	CPUSeconds   int
	MaxFileBytes int64
}

// limitWrapper sets the caps in a shell and then replaces itself with the real command,
// so the process group, signals and exit code are the command's own.
const limitWrapper = `ulimit -t "$1" && ulimit -f "$2" && shift 2 && exec "$@"`

// fileBlockBytes is the larger of the block sizes shells use for ulimit -f (bash counts 1024,
// dash 512), so the cap is a ceiling and can be lower than asked, never higher.
const fileBlockBytes = 1024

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

	if spec.Limits.CPUSeconds < 0 || spec.Limits.MaxFileBytes < 0 {
		return Result{}, errors.New("engine: limits must not be negative")
	}
	command, args := withLimits(spec)
	cmd := exec.CommandContext(runCtx, command, args...)
	cmd.Dir = spec.Dir
	cmd.Env = append(runEnv(spec), spec.Env...)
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

func runEnv(spec Spec) []string {
	env := os.Environ()
	if spec.AllowEnv != nil {
		allowed := map[string]bool{}
		for _, n := range spec.AllowEnv {
			allowed[n] = true
		}
		kept := make([]string, 0, len(spec.AllowEnv))
		for _, kv := range env {
			if name, _, _ := strings.Cut(kv, "="); allowed[name] {
				kept = append(kept, kv)
			}
		}
		env = kept
	}
	return SanitizedEnv(env, spec.KeepEnv)
}

func withLimits(spec Spec) (string, []string) {
	l := spec.Limits
	if l.CPUSeconds == 0 && l.MaxFileBytes == 0 {
		return spec.Command, spec.Args
	}
	cpu, blocks := "unlimited", "unlimited"
	if l.CPUSeconds > 0 {
		cpu = strconv.Itoa(l.CPUSeconds)
	}
	if l.MaxFileBytes > 0 {
		blocks = strconv.FormatInt((l.MaxFileBytes+fileBlockBytes-1)/fileBlockBytes, 10)
	}
	args := append([]string{"-c", limitWrapper, "sh", cpu, blocks, spec.Command}, spec.Args...)
	return "/bin/sh", args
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
