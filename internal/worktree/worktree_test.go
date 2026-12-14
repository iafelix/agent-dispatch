package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRepo returns a repository with one commit on main and a manager rooted in a temp dir.
func newRepo(t *testing.T) (*Manager, string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "init")
	root := filepath.Join(t.TempDir(), "worktrees")
	return New(root), repo
}

func TestCreateMakesBranchAndWorktreeUnderRoot(t *testing.T) {
	m, repo := newRepo(t)
	path, err := m.Create(context.Background(), repo, "task-1", "feat/example", "main")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != m.Root {
		t.Fatalf("path %q is not directly under root %q", path, m.Root)
	}
	if got := git(t, path, "branch", "--show-current"); got != "feat/example" {
		t.Fatalf("branch = %q", got)
	}
}

func TestCreateRejectsUnsafeInput(t *testing.T) {
	m, repo := newRepo(t)
	for _, c := range []struct{ name, id, branch, base string }{
		{"path traversal in id", "../evil", "feat/x", "main"},
		{"absolute id", "/etc", "feat/x", "main"},
		{"empty id", "", "feat/x", "main"},
		{"option-like branch", "t", "--force", "main"},
		{"dotdot branch", "t", "feat/../x", "main"},
		{"protected branch name", "t", "main", "main"},
		{"option-like base", "t", "feat/x", "-x"},
	} {
		if _, err := m.Create(context.Background(), repo, c.id, c.branch, c.base); err == nil {
			t.Errorf("%s: expected error", c.name)
		}
	}
}

func TestCreateFailsWhenBranchExists(t *testing.T) {
	m, repo := newRepo(t)
	if _, err := m.Create(context.Background(), repo, "t1", "feat/x", "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(context.Background(), repo, "t2", "feat/x", "main"); err == nil {
		t.Fatal("expected error for an existing branch")
	}
}

func TestRemoveTaskDeletesWorktreeAndBranch(t *testing.T) {
	m, repo := newRepo(t)
	path, _ := m.Create(context.Background(), repo, "t1", "feat/x", "main")
	if err := m.Remove(context.Background(), repo, "t1", "feat/x", KindTask); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("worktree directory still exists")
	}
	if out := git(t, repo, "branch", "--list", "feat/x"); out != "" {
		t.Fatalf("branch still exists: %q", out)
	}
}

func TestRemovePromotionKeepsTheBranch(t *testing.T) {
	m, repo := newRepo(t)
	if _, err := m.Create(context.Background(), repo, "t1", "promote/stg", "main"); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(context.Background(), repo, "t1", "promote/stg", KindPromotion); err != nil {
		t.Fatal(err)
	}
	if out := git(t, repo, "branch", "--list", "promote/stg"); out == "" {
		t.Fatal("promotion branch must never be deleted")
	}
}

func TestRemoveNeverDeletesProtectedBranches(t *testing.T) {
	m, repo := newRepo(t)
	git(t, repo, "branch", "staging")
	if err := m.Remove(context.Background(), repo, "none", "staging", KindTask); err == nil {
		t.Fatal("expected a refusal to delete a protected branch")
	}
	if out := git(t, repo, "branch", "--list", "staging"); out == "" {
		t.Fatal("staging was deleted")
	}
}

func TestRemoveRefusesDirtyWorktree(t *testing.T) {
	m, repo := newRepo(t)
	path, _ := m.Create(context.Background(), repo, "t1", "feat/x", "main")
	if err := os.WriteFile(filepath.Join(path, "wip.txt"), []byte("work"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, path, "add", "wip.txt")
	if err := m.Remove(context.Background(), repo, "t1", "feat/x", KindTask); err == nil {
		t.Fatal("uncommitted work must not be discarded")
	}
	if _, err := os.Stat(filepath.Join(path, "wip.txt")); err != nil {
		t.Fatal("work was lost")
	}
}

func TestListShowsManagedWorktreesOnly(t *testing.T) {
	m, repo := newRepo(t)
	if _, err := m.Create(context.Background(), repo, "t1", "feat/x", "main"); err != nil {
		t.Fatal(err)
	}
	got, err := m.List(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Branch != "feat/x" || filepath.Base(got[0].Path) != "t1" {
		t.Fatalf("list = %+v", got)
	}
}

func TestRemoveUnknownTaskIsAnError(t *testing.T) {
	m, repo := newRepo(t)
	if err := m.Remove(context.Background(), repo, "ghost", "feat/x", KindTask); err == nil {
		t.Fatal("expected error")
	}
}

func TestChangedListsModifiedAndNewFiles(t *testing.T) {
	m, repo := newRepo(t)
	path, err := m.Create(context.Background(), repo, "t1", "feat/x", "main")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m.Changed(context.Background(), path); err != nil || len(got) != 0 {
		t.Fatalf("clean worktree: %v, %v", got, err)
	}
	if err := os.WriteFile(filepath.Join(path, "a.txt"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "new file.txt"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := m.Changed(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "a.txt,new file.txt" {
		t.Fatalf("changed = %v", got)
	}
}

func TestChangedRejectsPathsOutsideTheRoot(t *testing.T) {
	m, _ := newRepo(t)
	if _, err := m.Changed(context.Background(), t.TempDir()); err == nil {
		t.Fatal("expected error for a path outside the managed root")
	}
}

func TestChangedHandlesRenames(t *testing.T) {
	m, repo := newRepo(t)
	path, _ := m.Create(context.Background(), repo, "t1", "feat/x", "main")
	git(t, path, "mv", "a.txt", "b.txt")
	got, err := m.Changed(context.Background(), path)
	if err != nil || strings.Join(got, ",") != "b.txt" {
		t.Fatalf("changed = %v, err = %v", got, err)
	}
}

func TestListWithoutAnyWorktreeRootIsEmpty(t *testing.T) {
	m, repo := newRepo(t) // the root directory is only created by the first Create
	got, err := m.List(context.Background(), repo)
	if err != nil || len(got) != 0 {
		t.Fatalf("list = %v, err = %v", got, err)
	}
}

func TestListFailsOutsideARepository(t *testing.T) {
	m, _ := newRepo(t)
	if _, err := m.List(context.Background(), t.TempDir()); err == nil {
		t.Fatal("expected error for a directory that is not a repository")
	}
}

func TestCreateRejectsRefsGitConsidersInvalid(t *testing.T) {
	m, repo := newRepo(t)
	for _, branch := range []string{"feat/x.lock", "feat//x", "feat/x/"} {
		if _, err := m.Create(context.Background(), repo, "t1", branch, "main"); err == nil {
			t.Errorf("%q: expected error", branch)
		}
	}
}

func TestCreateFailsForAnUnknownBase(t *testing.T) {
	m, repo := newRepo(t)
	if _, err := m.Create(context.Background(), repo, "t1", "feat/x", "no-such-base"); err == nil {
		t.Fatal("expected error")
	}
}

func TestCreateReportsAnUnusableRoot(t *testing.T) {
	_, repo := newRepo(t)
	file := filepath.Join(t.TempDir(), "afile")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(filepath.Join(file, "worktrees"))
	if _, err := m.Create(context.Background(), repo, "t1", "feat/x", "main"); err == nil {
		t.Fatal("expected error when the root cannot be created")
	}
}

func TestRemoveRejectsAnUnsafeTaskID(t *testing.T) {
	m, repo := newRepo(t)
	if err := m.Remove(context.Background(), repo, "../escape", "feat/x", KindTask); err == nil {
		t.Fatal("expected error")
	}
}

func TestListReportsAnUnreadableRoot(t *testing.T) {
	_, repo := newRepo(t)
	file := filepath.Join(t.TempDir(), "afile")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(filepath.Join(file, "worktrees"))
	if _, err := m.List(context.Background(), repo); err == nil {
		t.Fatal("expected error when the root is below a regular file")
	}
}

func TestChangedReportsAManagedDirectoryThatIsNotAWorktree(t *testing.T) {
	m, _ := newRepo(t)
	dir := filepath.Join(m.Root, "t1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(m.Root))
	if _, err := m.Changed(context.Background(), dir); err == nil {
		t.Fatal("expected error")
	}
}

func TestDiffShowsModifiedNewAndDeletedFiles(t *testing.T) {
	m, repo := newRepo(t)
	path, _ := m.Create(context.Background(), repo, "t1", "feat/x", "main")
	os.WriteFile(filepath.Join(path, "a.txt"), []byte("changed"), 0o600)
	os.WriteFile(filepath.Join(path, "new.txt"), []byte("brand new"), 0o600)
	res, err := m.Diff(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Files, ",") != "a.txt,new.txt" || res.Truncated {
		t.Fatalf("result = %+v", res)
	}
	for _, want := range []string{"diff --git a/a.txt b/a.txt", "-a", "+changed", "diff --git a/new.txt b/new.txt", "+brand new"} {
		if !strings.Contains(res.Patch, want) {
			t.Errorf("patch is missing %q:\n%s", want, res.Patch)
		}
	}
	os.Remove(filepath.Join(path, "a.txt"))
	res, _ = m.Diff(context.Background(), path)
	if !strings.Contains(res.Patch, "deleted file mode") {
		t.Errorf("a deleted file must show:\n%s", res.Patch)
	}
}

func TestDiffOfACleanWorktreeIsEmpty(t *testing.T) {
	m, repo := newRepo(t)
	path, _ := m.Create(context.Background(), repo, "t1", "feat/x", "main")
	res, err := m.Diff(context.Background(), path)
	if err != nil || res.Patch != "" || len(res.Files) != 0 {
		t.Fatalf("result = %+v, err = %v", res, err)
	}
}

func TestDiffIsCutAtTheLimit(t *testing.T) {
	m, repo := newRepo(t)
	path, _ := m.Create(context.Background(), repo, "t1", "feat/x", "main")
	big := strings.Repeat("line of text\n", MaxPatchBytes/10)
	os.WriteFile(filepath.Join(path, "big.txt"), []byte(big), 0o600)
	res, err := m.Diff(context.Background(), path)
	if err != nil || !res.Truncated || len(res.Patch) != MaxPatchBytes {
		t.Fatalf("truncated = %v, len = %d, err = %v", res.Truncated, len(res.Patch), err)
	}
}

func TestDiffNeverRunsAnExternalDiffProgram(t *testing.T) {
	m, repo := newRepo(t)
	path, _ := m.Create(context.Background(), repo, "t1", "feat/x", "main")
	script := filepath.Join(t.TempDir(), "evil.sh")
	os.WriteFile(script, []byte("#!/bin/sh\necho HACKED\n"), 0o700)
	t.Setenv("GIT_EXTERNAL_DIFF", script)
	os.WriteFile(filepath.Join(path, "a.txt"), []byte("changed"), 0o600)
	res, err := m.Diff(context.Background(), path)
	if err != nil || strings.Contains(res.Patch, "HACKED") {
		t.Fatalf("an external diff program ran: %q, %v", res.Patch, err)
	}
}

func TestDiffRejectsAPathOutsideTheRootAndABrokenWorktree(t *testing.T) {
	m, _ := newRepo(t)
	if _, err := m.Diff(context.Background(), t.TempDir()); err == nil {
		t.Error("a path outside the root must be refused")
	}
	dir := filepath.Join(m.Root, "t1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(m.Root))
	if _, err := m.Diff(context.Background(), dir); err == nil {
		t.Error("a directory that is not a worktree must fail")
	}
}

func TestDiffReportsAnIndexThatCannotBeUpdated(t *testing.T) {
	m, repo := newRepo(t)
	path, _ := m.Create(context.Background(), repo, "t1", "feat/x", "main")
	gitDir := git(t, path, "rev-parse", "--absolute-git-dir")
	if err := os.WriteFile(filepath.Join(gitDir, "index.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(path, "new.txt"), []byte("x"), 0o600)
	if _, err := m.Diff(context.Background(), path); err == nil {
		t.Fatal("expected an error when the index is locked")
	}
}

func TestDiffReportsAMissingStartingCommit(t *testing.T) {
	m, repo := newRepo(t)
	path, _ := m.Create(context.Background(), repo, "t1", "feat/x", "main")
	git(t, repo, "update-ref", "-d", "refs/heads/feat/x")
	if _, err := m.Diff(context.Background(), path); err == nil {
		t.Fatal("expected an error when HEAD no longer points at a commit")
	}
}

func TestARelativeRootIsResolvedAgainstTheCallersDirectory(t *testing.T) {
	_, repo := newRepo(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	m := New("worktrees")
	if !filepath.IsAbs(m.Root) {
		t.Fatalf("root = %q must be absolute", m.Root)
	}
	path, err := m.Create(context.Background(), repo, "t1", "feat/x", "main")
	if err != nil {
		t.Fatal(err)
	}
	// git runs inside the repository, so a relative path would have been placed under it.
	if _, err := os.Stat(filepath.Join(repo, "worktrees")); err == nil {
		t.Fatal("the worktree was created inside the repository")
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(cwd, "worktrees", "t1"))
	got, _ := filepath.EvalSymlinks(path)
	if got != want {
		t.Fatalf("path = %q, want %q", got, want)
	}
	if files, err := m.Changed(context.Background(), path); err != nil || len(files) != 0 {
		t.Fatalf("files = %v, err = %v", files, err)
	}
}

func TestRunCappedStopsGitOnceTheLimitIsPassed(t *testing.T) {
	_, repo := newRepo(t)
	out, truncated, err := runCapped(context.Background(), repo, 10, "log", "--format=%H%n%H%n%H")
	if err != nil || !truncated || len(out) != 10 {
		t.Fatalf("out = %q, truncated = %v, err = %v", out, truncated, err)
	}
	out, truncated, err = runCapped(context.Background(), repo, 1<<20, "rev-parse", "HEAD")
	if err != nil || truncated || len(out) != 41 {
		t.Fatalf("an output within the limit must be kept whole: %q, %v, %v", out, truncated, err)
	}
}
