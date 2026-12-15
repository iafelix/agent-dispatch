package publish

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/store"
	"github.com/iafelix/agent-dispatch/internal/worktree"
)

const (
	examplePR  = "https://github.example/example-org/example-repo/pull/7"
	reviewJSON = `{"summary":"Looks right.","findings":[],"author_models":["author-model"],"reviewer_models":["review-model"]}`
)

type env struct {
	p      *Publisher
	id     string
	remote string
	bin    string
	path   string
	logs   []string
}

type options struct {
	publish, review, change bool
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
		t.Fatal(err)
	}
}

// fakeGH records its arguments, lists the pull requests named in list.json, and fails while
// fail exists, so no test reaches a real GitHub.
func fakeGH(t *testing.T) string {
	bin := t.TempDir()
	write(t, filepath.Join(bin, "list.json"), "[]")
	write(t, filepath.Join(bin, "created"), examplePR+"\n")
	write(t, filepath.Join(bin, "gh"), `#!/bin/sh
printf '%s\n' "$@" >> "$(dirname "$0")/args"
[ -e "$(dirname "$0")/fail" ] && { echo "gh failed" >&2; exit 1; }
case "$2" in
list) cat "$(dirname "$0")/list.json" ;;
create) [ -e "$(dirname "$0")/failcreate" ] && { echo "create failed" >&2; exit 1; }; cat "$(dirname "$0")/created" ;;
esac
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return bin
}

func setup(t *testing.T, o options) *env {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_COUNT", "0")
	for _, key := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(key, "Example Author")
	}
	for _, key := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(key, "author@example.com")
	}
	root := t.TempDir()
	remote := filepath.Join(root, "origin.git")
	repo := filepath.Join(root, "repo")
	for _, dir := range []string{remote, repo} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	git(t, remote, "init", "--bare", "--initial-branch=main")
	git(t, repo, "init", "--initial-branch=main")
	write(t, filepath.Join(repo, "README.md"), "example\n")
	git(t, repo, "add", "--all")
	git(t, repo, "commit", "--message", "init")
	git(t, repo, "remote", "add", "origin", remote)
	git(t, repo, "push", "origin", "main")

	st, err := store.Open(filepath.Join(root, "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	saved, err := st.SaveRepository(store.Repository{Name: "example", Path: repo, Base: "main", Verify: []string{"go", "test"}, LocalRuns: true, Publish: o.publish})
	if err != nil {
		t.Fatal(err)
	}
	reviewer := ""
	if o.review {
		reviewer = "review-model"
	}
	id, err := st.CreateRequest(store.TaskInput{RepoID: saved.ID, Title: "Add feature", Description: "Adds a feature.", ReviewModel: reviewer})
	if err != nil {
		t.Fatal(err)
	}
	pipe := pipeline.New(st.DB)
	wt := worktree.New(filepath.Join(root, "wt"))
	branch := "task/" + id
	path, err := wt.Create(context.Background(), repo, id, branch, "main")
	if err != nil {
		t.Fatal(err)
	}
	if err := pipe.SetWorktree(id, branch, path); err != nil {
		t.Fatal(err)
	}
	if o.change {
		write(t, filepath.Join(path, "feature.txt"), "feature\n")
	}
	diff, err := wt.Diff(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveCodeSnapshot(store.CodeSnapshot{TaskID: id, CodeVersion: 1, IntakeVersion: 1, DesignVersion: 1, AuthorModels: []string{"author-model"}, Patch: diff.Patch, VerifyOutput: "ok"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pipe.AddVersionBy(id, pipeline.StageCode, "coder", "{}"); err != nil {
		t.Fatal(err)
	}
	if err := pipe.Approve(id, pipeline.StageCode, 1, "user"); err != nil {
		t.Fatal(err)
	}
	if o.review {
		if _, err := pipe.AddVersionBy(id, pipeline.StageReview, pipeline.ActorTyr, reviewJSON); err != nil {
			t.Fatal(err)
		}
		if err := pipe.Approve(id, pipeline.StageReview, 1, "user"); err != nil {
			t.Fatal(err)
		}
	}
	e := &env{id: id, remote: remote, bin: fakeGH(t), path: path}
	e.p = New(context.Background(), st, pipe, wt)
	e.p.Log = func(format string, args ...any) { e.logs = append(e.logs, format) }
	return e
}

func (e *env) publish(t *testing.T) store.Publication {
	t.Helper()
	pub, err := e.p.Publish(context.Background(), e.id, 1, "Add feature", "Body text")
	if err != nil {
		t.Fatal(err)
	}
	e.p.Wait()
	got, err := e.p.Store.Publication(e.id)
	if err != nil || got.TaskID != pub.TaskID {
		t.Fatalf("publication %+v %v", got, err)
	}
	return got
}

func (e *env) args(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.bin, "args"))
	if err != nil {
		return ""
	}
	return string(b)
}

func TestPreviewDraftsTheDescriptionFromApprovedEvidence(t *testing.T) {
	e := setup(t, options{publish: true, review: true, change: true})
	preview, err := e.p.Preview(context.Background(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Branch != "task/"+e.id || preview.Base != "main" || preview.Title != "Add feature" || preview.CodeVersion != 1 || len(preview.Files) != 1 || preview.Publication != nil {
		t.Fatalf("preview %+v", preview)
	}
	for _, want := range []string{"Adds a feature.", "`go test` passed", "Looks right.", "Findings: 0", "author-model", "review-model"} {
		if !strings.Contains(preview.Body, want) {
			t.Fatalf("body misses %q:\n%s", want, preview.Body)
		}
	}
	if e.args(t) != "" {
		t.Fatal("preview called gh")
	}
}

func TestPreviewWithoutAReviewRequirementSaysSo(t *testing.T) {
	e := setup(t, options{publish: true, change: true})
	preview, err := e.p.Preview(context.Background(), e.id)
	if err != nil || !strings.Contains(preview.Body, "Not required for this task.") {
		t.Fatalf("%+v %v", preview, err)
	}
}

func TestPublishPushesTheBranchAndOpensThePullRequest(t *testing.T) {
	e := setup(t, options{publish: true, review: true, change: true})
	got := e.publish(t)
	if got.Status != "done" || got.URL != examplePR || got.Error != "" {
		t.Fatalf("publication %+v", got)
	}
	branch := "task/" + e.id
	if git(t, e.remote, "log", "--format=%s", "-1", branch) != "Add feature" {
		t.Fatal("the commit did not reach the remote")
	}
	if git(t, e.remote, "show", branch+":feature.txt") != "feature" {
		t.Fatal("the approved change was not pushed")
	}
	args := e.args(t)
	for _, want := range []string{"create", "--base\nmain", "--head\n" + branch, "--title\nAdd feature", "--body\nBody text"} {
		if !strings.Contains(args, want) {
			t.Fatalf("gh args miss %q:\n%s", want, args)
		}
	}
	pending, err := e.p.Outbox.Pending()
	if err != nil || len(pending) != 0 {
		t.Fatalf("outbox %+v %v", pending, err)
	}
	if git(t, e.remote, "rev-parse", "main") != git(t, filepath.Dir(e.remote)+"/repo", "rev-parse", "main") {
		t.Fatal("the base branch was written")
	}
}

func TestPublishIsRefusedUntilEverythingIsApproved(t *testing.T) {
	cases := map[string]func(t *testing.T, e *env){
		"disabled": func(t *testing.T, e *env) {
			repo, _ := e.p.Store.Repository(mustMeta(t, e).RepoID)
			repo.Publish = false
			if _, err := e.p.Store.SaveRepository(repo); err != nil {
				t.Fatal(err)
			}
		},
		"running": func(t *testing.T, e *env) {
			sqlExec(t, e, `UPDATE task_requests SET status='running'`)
		},
		"code not approved": func(t *testing.T, e *env) {
			sqlExec(t, e, `UPDATE stage_versions SET approved_at=NULL WHERE stage='code'`)
		},
		"review not approved": func(t *testing.T, e *env) {
			sqlExec(t, e, `UPDATE stage_versions SET approved_at=NULL WHERE stage='review'`)
		},
		"evidence missing": func(t *testing.T, e *env) {
			sqlExec(t, e, `DELETE FROM code_snapshots`)
		},
		"worktree missing": func(t *testing.T, e *env) {
			sqlExec(t, e, `UPDATE tasks SET worktree=NULL`)
		},
		"not a task branch": func(t *testing.T, e *env) {
			sqlExec(t, e, `UPDATE tasks SET branch='main'`)
		},
		"changed after verification": func(t *testing.T, e *env) {
			write(t, filepath.Join(e.path, "feature.txt"), "tampered\n")
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			e := setup(t, options{publish: true, review: true, change: true})
			mutate(t, e)
			if _, err := e.p.Preview(context.Background(), e.id); !errors.Is(err, ErrNotReady) {
				t.Fatalf("preview err = %v", err)
			}
			if _, err := e.p.Publish(context.Background(), e.id, 1, "Add feature", "Body"); !errors.Is(err, ErrNotReady) {
				t.Fatalf("publish err = %v", err)
			}
			if e.args(t) != "" {
				t.Fatal("a refused publish called gh")
			}
		})
	}
}

func TestPublishNeedsSomethingToPublish(t *testing.T) {
	e := setup(t, options{publish: true})
	if _, err := e.p.Preview(context.Background(), e.id); !errors.Is(err, ErrNotReady) || !strings.Contains(err.Error(), "nothing to publish") {
		t.Fatalf("err = %v", err)
	}
}

func TestPublishIsPinnedToTheApprovedCodeVersion(t *testing.T) {
	e := setup(t, options{publish: true, change: true})
	if _, err := e.p.Publish(context.Background(), e.id, 2, "Add feature", "Body"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("err = %v", err)
	}
}

func TestPublishRejectsAnInvalidTitleOrBody(t *testing.T) {
	e := setup(t, options{publish: true, change: true})
	for _, title := range []string{"", " ", "two\nlines", strings.Repeat("x", maxTitleChars+1)} {
		if _, err := e.p.Publish(context.Background(), e.id, 1, title, "Body"); !errors.Is(err, store.ErrInvalidInput) {
			t.Fatalf("title %q err = %v", title, err)
		}
	}
	if _, err := e.p.Publish(context.Background(), e.id, 1, "Add feature", strings.Repeat("x", maxBodyChars+1)); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("body err = %v", err)
	}
}

func TestPublishFailureIsVisibleAndAnotherAttemptAdoptsTheCommit(t *testing.T) {
	e := setup(t, options{publish: true, review: true, change: true})
	write(t, filepath.Join(e.bin, "fail"), "")
	got := e.publish(t)
	if got.Status != "failed" || !strings.Contains(got.Error, "gh failed") {
		t.Fatalf("publication %+v", got)
	}
	if _, err := e.p.Publish(context.Background(), e.id, 1, "Add feature", "Body"); err != nil {
		t.Fatalf("a failed publication must be retryable: %v", err)
	}
	e.p.Wait()
	if err := os.Remove(filepath.Join(e.bin, "fail")); err != nil {
		t.Fatal(err)
	}
	preview, err := e.p.Preview(context.Background(), e.id)
	if err != nil || preview.Publication == nil || preview.Publication.Status != "failed" || len(preview.Files) != 1 {
		t.Fatalf("resume preview %+v %v", preview, err)
	}
	if got := e.publish(t); got.Status != "done" || got.URL != examplePR {
		t.Fatalf("publication %+v", got)
	}
	if git(t, e.path, "rev-list", "--count", "main..HEAD") != "1" {
		t.Fatal("retrying committed twice")
	}
}

func TestPublishedAndRunningTasksCannotBePublishedAgain(t *testing.T) {
	e := setup(t, options{publish: true, change: true})
	e.publish(t)
	if _, err := e.p.Publish(context.Background(), e.id, 1, "Add feature", "Body"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("published err = %v", err)
	}
}

func TestAnExistingPullRequestIsAdoptedInsteadOfDuplicated(t *testing.T) {
	e := setup(t, options{publish: true, change: true})
	write(t, filepath.Join(e.bin, "list.json"), `[{"url":"https://github.example/example-org/example-repo/pull/3"}]`)
	got := e.publish(t)
	if got.URL != "https://github.example/example-org/example-repo/pull/3" || strings.Contains(e.args(t), "create") {
		t.Fatalf("publication %+v\n%s", got, e.args(t))
	}
}

func TestBadToolOutputFailsVisibly(t *testing.T) {
	cases := map[string]struct{ file, content, want string }{
		"invalid list":    {"list.json", "not json", "invalid JSON"},
		"unsafe list url": {"list.json", `[{"url":"http://github.example/pull/1"}]`, "unexpected pull request URL"},
		"empty created":   {"created", "", "did not report"},
		"unsafe created":  {"created", "javascript:alert(1)\n", "unexpected pull request URL"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := setup(t, options{publish: true, change: true})
			write(t, filepath.Join(e.bin, c.file), c.content)
			if got := e.publish(t); got.Status != "failed" || !strings.Contains(got.Error, c.want) {
				t.Fatalf("publication %+v", got)
			}
		})
	}
}

func TestGitFailuresAreVisibleAndNothingElseRuns(t *testing.T) {
	e := setup(t, options{publish: true, change: true})
	t.Setenv("GIT_AUTHOR_NAME", "")
	if got := e.publish(t); got.Status != "failed" || !strings.Contains(got.Error, "git commit") {
		t.Fatalf("commit failure %+v", got)
	}
	if e.args(t) != "" {
		t.Fatal("gh ran after a failed commit")
	}
	if len(e.logs) != 0 {
		t.Fatalf("unexpected logs %v", e.logs)
	}
}

func TestAResultThatCannotBeRecordedIsLogged(t *testing.T) {
	e := setup(t, options{publish: true, change: true})
	sqlExec(t, e, `CREATE TRIGGER fail_finish BEFORE UPDATE ON publications BEGIN SELECT RAISE(ABORT,'injected'); END`)
	if _, err := e.p.Publish(context.Background(), e.id, 1, "Add feature", "Body"); err != nil {
		t.Fatal(err)
	}
	e.p.Wait()
	if len(e.logs) != 1 {
		t.Fatalf("logs %v", e.logs)
	}
}

func TestLongToolErrorsAreBounded(t *testing.T) {
	e := setup(t, options{publish: true, change: true})
	write(t, filepath.Join(e.bin, "gh"), "#!/bin/sh\nhead -c 5000 /dev/zero | tr '\\0' x >&2\nexit 1\n")
	if got := e.publish(t); len(got.Error) != maxErrorChars {
		t.Fatalf("error length %d", len(got.Error))
	}
}

func TestStoppedPublishingDoesNotStayRunning(t *testing.T) {
	e := setup(t, options{publish: true, change: true})
	pub := store.Publication{TaskID: e.id, CodeVersion: 1, Branch: "task/" + e.id, Title: "t"}
	if err := e.p.Store.BeginPublication(pub, func(*sql.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := e.p.Store.RecoverRequests(); err != nil {
		t.Fatal(err)
	}
	got, err := e.p.Store.Publication(e.id)
	if err != nil || got.Status != "failed" || got.Error == "" {
		t.Fatalf("%+v %v", got, err)
	}
}

func sqlExec(t *testing.T, e *env, query string) {
	t.Helper()
	if _, err := e.p.Store.DB.Exec(query); err != nil {
		t.Fatal(err)
	}
}

func mustMeta(t *testing.T, e *env) store.TaskMeta {
	t.Helper()
	m, err := e.p.Store.TaskMeta(e.id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestPreviewReportsUnexpectedStoreAndGitFailures(t *testing.T) {
	cases := map[string]struct {
		query string
		fix   func(t *testing.T, e *env)
	}{
		"unknown task":      {query: `DROP TABLE publications`},
		"repository gone":   {query: `ALTER TABLE repos RENAME TO repos_gone`},
		"versions gone":     {query: `ALTER TABLE stage_versions RENAME TO versions_gone`},
		"intake gone":       {query: `DELETE FROM stage_versions WHERE stage='intake'`},
		"publication table": {query: `DROP TABLE publications`},
		"worktree removed": {fix: func(t *testing.T, e *env) {
			if err := os.RemoveAll(e.path); err != nil {
				t.Fatal(err)
			}
		}},
		"base branch gone": {fix: func(t *testing.T, e *env) {
			git(t, e.path, "add", "--all")
			git(t, e.path, "commit", "--message", "x")
			sqlExec(t, e, `UPDATE repos SET config=json_set(config,'$.base','missing')`)
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := setup(t, options{publish: true, change: true})
			if c.query != "" {
				sqlExec(t, e, c.query)
			}
			if c.fix != nil {
				c.fix(t, e)
			}
			if _, err := e.p.Preview(context.Background(), e.id); err == nil || errors.Is(err, ErrNotReady) && name != "base branch gone" && name != "worktree removed" {
				t.Fatalf("err = %v", err)
			}
		})
	}
	e := setup(t, options{publish: true, change: true})
	if _, err := e.p.Preview(context.Background(), "missing"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestAFailedPullRequestCreationIsVisible(t *testing.T) {
	e := setup(t, options{publish: true, change: true})
	write(t, filepath.Join(e.bin, "failcreate"), "")
	if got := e.publish(t); got.Status != "failed" || !strings.Contains(got.Error, "create failed") {
		t.Fatalf("publication %+v", got)
	}
}
