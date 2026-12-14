// Package worktree creates and removes the git worktrees agents work in.
package worktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Kind says what a branch is for, because cleanup differs.
type Kind int

// Branch kinds.
const (
	// KindTask is a task branch: the branch is deleted with its worktree.
	KindTask Kind = iota
	// KindPromotion is a promotion branch: it is never deleted.
	KindPromotion
)

var (
	safeID     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	safeRef    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	protected  = map[string]bool{"main": true, "master": true, "development": true, "staging": true}
	errUnknown = errors.New("worktree: no managed worktree with that id")
)

// Manager keeps every worktree directly under Root.
type Manager struct{ Root string }

// New returns a Manager for the given root directory. The root is made absolute here, because git
// runs inside the repository and would otherwise read a relative path from there.
func New(root string) *Manager {
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	return &Manager{Root: root}
}

// Info describes one managed worktree.
type Info struct {
	Path   string
	Branch string
}

// Create adds a worktree for taskID on a new branch cut from base and returns its path.
func (m *Manager) Create(ctx context.Context, repo, taskID, branch, base string) (string, error) {
	if !safeID.MatchString(taskID) || strings.Contains(taskID, "..") {
		return "", fmt.Errorf("worktree: unsafe task id %q", taskID)
	}
	if err := validRef(ctx, repo, branch); err != nil {
		return "", err
	}
	if protected[branch] {
		return "", fmt.Errorf("worktree: %q is a protected branch name", branch)
	}
	if err := validRef(ctx, repo, base); err != nil {
		return "", err
	}
	if err := os.MkdirAll(m.Root, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(m.Root, taskID)
	if _, err := run(ctx, repo, "worktree", "add", "-b", branch, path, base); err != nil {
		return "", err
	}
	return path, nil
}

// Remove deletes the worktree. It refuses to discard uncommitted work. A task
// branch is deleted with it; a promotion branch and the protected branches never are.
func (m *Manager) Remove(ctx context.Context, repo, taskID, branch string, kind Kind) error {
	if kind == KindTask && protected[branch] {
		return fmt.Errorf("worktree: refusing to delete protected branch %q", branch)
	}
	if !safeID.MatchString(taskID) || strings.Contains(taskID, "..") {
		return fmt.Errorf("worktree: unsafe task id %q", taskID)
	}
	path := filepath.Join(m.Root, taskID)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("%w: %s", errUnknown, taskID)
	}
	if _, err := run(ctx, repo, "worktree", "remove", path); err != nil {
		return err
	}
	if kind == KindPromotion {
		return nil
	}
	// Squash merges leave the branch unmerged in git's view, so -d would refuse.
	// Callers remove only after the pull request is merged and approved.
	_, err := run(ctx, repo, "branch", "-D", branch)
	return err
}

// List returns the worktrees under Root.
func (m *Manager) List(ctx context.Context, repo string) ([]Info, error) {
	out, err := run(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(m.Root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var infos []Info
	var cur Info
	flush := func() {
		if cur.Path != "" && filepath.Dir(cur.Path) == root {
			infos = append(infos, cur)
		}
		cur = Info{}
	}
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			cur.Path = strings.TrimPrefix(line, "worktree ")
		case strings.HasPrefix(line, "branch refs/heads/"):
			cur.Branch = strings.TrimPrefix(line, "branch refs/heads/")
		}
	}
	flush()
	return infos, nil
}

// Changed lists the files modified or added in a managed worktree, one path per entry.
func (m *Manager) Changed(ctx context.Context, path string) ([]string, error) {
	if filepath.Dir(filepath.Clean(path)) != filepath.Clean(m.Root) {
		return nil, fmt.Errorf("worktree: %q is not a managed worktree", path)
	}
	out, err := run(ctx, path, "status", "--porcelain", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	var files []string
	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) <= 3 {
			continue
		}
		files = append(files, entry[3:])
		// A rename or copy is followed by its original path as a separate entry.
		if entry[0] == 'R' || entry[0] == 'C' {
			i++
		}
	}
	return files, nil
}

// MaxPatchBytes is the most patch text Diff returns.
const MaxPatchBytes = 1 << 20

// DiffResult is the change a task made in its worktree, including files it created.
type DiffResult struct {
	Files     []string `json:"files"`
	Patch     string   `json:"patch"`
	Truncated bool     `json:"truncated"`
}

// Diff returns the uncommitted changes of a managed worktree against its starting commit.
// New files are marked intent-to-add so they appear, which changes the index and never the files.
// External diff programs and text conversion filters are switched off, because a worktree is
// where untrusted agent output lives.
func (m *Manager) Diff(ctx context.Context, path string) (DiffResult, error) {
	files, err := m.Changed(ctx, path)
	if err != nil {
		return DiffResult{}, err
	}
	if _, err := run(ctx, path, "add", "--intent-to-add", "--all"); err != nil {
		return DiffResult{}, err
	}
	patch, truncated, err := runCapped(ctx, path, MaxPatchBytes, "diff", "HEAD", "--no-color", "--no-ext-diff", "--no-textconv")
	if err != nil {
		return DiffResult{}, err
	}
	return DiffResult{Files: files, Patch: patch, Truncated: truncated}, nil
}

// runCapped keeps at most limit bytes of output and stops git as soon as there is more, so a
// huge change never has to fit in memory.
func runCapped(ctx context.Context, repo string, limit int, args ...string) (string, bool, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := &capWriter{limit: limit, stop: cancel}
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
	cmd.Stdout, cmd.Stderr = out, &stderr
	if err := cmd.Run(); err != nil && !out.over {
		return "", false, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out.buf.String(), out.over, nil
}

// capWriter accepts every write but stores only the first limit bytes, and calls stop once it
// has seen more than that.
type capWriter struct {
	buf   bytes.Buffer
	limit int
	over  bool
	stop  func()
}

func (w *capWriter) Write(p []byte) (int, error) {
	if room := w.limit - w.buf.Len(); len(p) > room {
		w.buf.Write(p[:room])
		w.over = true
		w.stop()
	} else {
		w.buf.Write(p)
	}
	return len(p), nil
}

func validRef(ctx context.Context, repo, ref string) error {
	if !safeRef.MatchString(ref) || strings.Contains(ref, "..") {
		return fmt.Errorf("worktree: unsafe ref %q", ref)
	}
	if _, err := run(ctx, repo, "check-ref-format", "refs/heads/"+ref); err != nil {
		return fmt.Errorf("worktree: invalid ref %q", ref)
	}
	return nil
}

func run(ctx context.Context, repo string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
