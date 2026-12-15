package flow

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iafelix/agent-dispatch/internal/budget"
	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/runs"
	"github.com/iafelix/agent-dispatch/internal/scheduler"
	"github.com/iafelix/agent-dispatch/internal/store"
	"github.com/iafelix/agent-dispatch/internal/worktree"
)

const usageJSON = `{"totalPremiumRequestCost":1,"totalNanoAiu":1000,"modelMetrics":{"m":{"usage":{"inputTokens":100,"outputTokens":20}}}}`

const goodDesign = `{\"decisions\":[\"keep it small\"],\"files\":[\"feature.txt\"],\"test_plan\":[\"check the file\"]}`

// fakeAgent answers the design stage with JSON and the code stage by writing feature.txt.
// designAnswers lists the answers to give for successive design calls; the last repeats.
func fakeAgent(t *testing.T, designAnswers ...string) string {
	t.Helper()
	dir := t.TempDir()
	var cases string
	for i, a := range designAnswers {
		cases += "  " + string(rune('0'+i)) + `) answer='` + a + `';;` + "\n"
	}
	last := string(rune('0' + len(designAnswers) - 1))
	script := `#!/bin/sh
prompt="$2"
usage=""
while [ $# -gt 0 ]; do
  if [ "$1" = "--usage-output-file" ]; then usage="$2"; fi
  shift
done
[ -n "$usage" ] && printf '%s' '` + usageJSON + `' > "$usage"
case "$prompt" in
*"STAGE: design"*)
  n=$(cat ` + dir + `/count 2>/dev/null || echo 0)
  [ "$n" -gt ` + last + ` ] && n=` + last + `
  case "$n" in
` + cases + `  esac
  echo $((n+1)) > ` + dir + `/count
  ;;
*)
  echo done > feature.txt
  answer='implemented'
  ;;
esac
printf '{"type":"assistant.message","data":{"content":"%s","phase":"final_answer"}}\n' "$answer"
echo '{"type":"result","sessionId":"s1","exitCode":0}'
`
	path := filepath.Join(dir, "copilot")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

type env struct {
	deps Deps
	db   *sql.DB
	repo string
}

func newEnv(t *testing.T, agent string, limits budget.Limits, verify []string) *env {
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
	st, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	p := pipeline.New(st.DB)
	r := runs.New(st.DB)
	deps := Deps{
		DB: st.DB, Pipe: p, Runs: r,
		Sched:  scheduler.New(scheduler.Config{Command: agent, Workers: 1}, r, budget.New(r, limits), p),
		WT:     worktree.New(filepath.Join(t.TempDir(), "worktrees")),
		Verify: verify,
	}
	return &env{deps: deps, db: st.DB, repo: repo}
}

func (e *env) request() Request {
	return Request{RepoPath: e.repo, Title: "Add the feature file", Description: "Create feature.txt", Base: "main",
		DesignTimeout: 20 * time.Second, CodeTimeout: 20 * time.Second}
}

func approveAll(stages *[]string) Approver {
	return func(stage, _ string) (bool, error) {
		*stages = append(*stages, stage)
		return true, nil
	}
}

func TestRunHappyPath(t *testing.T) {
	e := newEnv(t, fakeAgent(t, goodDesign), budget.Limits{}, []string{"test", "-f", "feature.txt"})
	var stages []string
	rep, err := Run(context.Background(), e.deps, e.request(), approveAll(&stages), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(stages, ",") != "intake,design,review" {
		t.Fatalf("approvals asked = %v", stages)
	}
	if strings.Join(rep.Files, ",") != "feature.txt" || !rep.VerifyOK {
		t.Fatalf("report = %+v", rep)
	}
	if st, _ := e.deps.Pipe.State(rep.TaskID); st != pipeline.StateReviewing {
		t.Fatalf("state = %s", st)
	}
	if rep.Totals.Runs != 2 || rep.Totals.Tokens != 240 {
		t.Fatalf("totals = %+v", rep.Totals)
	}
	versions, err := e.deps.Pipe.Versions(rep.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	actors := map[pipeline.Stage]string{
		pipeline.StageIntake: pipeline.ActorUser,
		pipeline.StageDesign: pipeline.ActorMimir,
		pipeline.StageCode:   pipeline.ActorCoder,
		pipeline.StageReview: pipeline.ActorSystem,
	}
	for _, row := range versions {
		if row.Actor != actors[row.Stage] {
			t.Errorf("%s actor = %q, want %q", row.Stage, row.Actor, actors[row.Stage])
		}
		delete(actors, row.Stage)
	}
	if len(actors) != 0 {
		t.Errorf("missing version actors for stages: %v", actors)
	}
	if _, err := os.Stat(filepath.Join(rep.Worktree, "feature.txt")); err != nil {
		t.Fatal("worktree must be kept for review")
	}
}

func TestRunStopsWhenTheDesignIsRejected(t *testing.T) {
	e := newEnv(t, fakeAgent(t, goodDesign), budget.Limits{}, []string{"true"})
	approve := func(stage, _ string) (bool, error) { return stage != "design", nil }
	_, err := Run(context.Background(), e.deps, e.request(), approve, io.Discard)
	if !errors.Is(err, ErrRejected) {
		t.Fatalf("err = %v", err)
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM runs`).Scan(&n)
	if n != 1 {
		t.Fatalf("runs = %d, want only the design run", n)
	}
	if entries, _ := os.ReadDir(e.deps.WT.Root); len(entries) != 0 {
		t.Fatal("no worktree may exist before the design is approved")
	}
}

func TestRunRetriesAMalformedDesignOnce(t *testing.T) {
	e := newEnv(t, fakeAgent(t, "not json at all", goodDesign), budget.Limits{}, []string{"true"})
	var stages []string
	rep, err := Run(context.Background(), e.deps, e.request(), approveAll(&stages), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Totals.Runs != 3 {
		t.Fatalf("runs = %d, want 2 design attempts and 1 code run", rep.Totals.Runs)
	}
}

func TestRunFailsWhenTheDesignStaysMalformed(t *testing.T) {
	e := newEnv(t, fakeAgent(t, "nope"), budget.Limits{}, []string{"true"})
	var stages []string
	if _, err := Run(context.Background(), e.deps, e.request(), approveAll(&stages), io.Discard); !errors.Is(err, ErrBadDesign) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunReportsAFailedVerification(t *testing.T) {
	e := newEnv(t, fakeAgent(t, goodDesign), budget.Limits{}, []string{"test", "-f", "missing.txt"})
	var stages []string
	rep, err := Run(context.Background(), e.deps, e.request(), approveAll(&stages), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if rep.VerifyOK {
		t.Fatal("verification must be reported as failed")
	}
}

func TestRunStopsWhenTheBudgetRefuses(t *testing.T) {
	e := newEnv(t, fakeAgent(t, goodDesign), budget.Limits{MaxRunsPerTask: 1}, []string{"true"})
	var stages []string
	var ex *budget.ExceededError
	if _, err := Run(context.Background(), e.deps, e.request(), approveAll(&stages), io.Discard); !errors.As(err, &ex) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunRejectsAnUnregisteredOrNonRepoPath(t *testing.T) {
	e := newEnv(t, fakeAgent(t, goodDesign), budget.Limits{}, []string{"true"})
	req := e.request()
	req.RepoPath = t.TempDir()
	var stages []string
	if _, err := Run(context.Background(), e.deps, req, approveAll(&stages), io.Discard); err == nil {
		t.Fatal("expected error for a path that is not a git repository")
	}
}

func TestParseDesign(t *testing.T) {
	d, err := ParseDesign("Here it is:\n```json\n{\"decisions\":[\"a\"],\"files\":[\"x.go\"],\"test_plan\":[\"t\"]}\n```\n")
	if err != nil || d.Files[0] != "x.go" {
		t.Fatalf("design = %+v, err = %v", d, err)
	}
	for _, bad := range []string{"", "no json", `{"files":[],"test_plan":["t"]}`, `{"files":["x"],"test_plan":[]}`, `{"files":["../../etc/passwd"],"test_plan":["t"]}`, `{"files":["/abs"],"test_plan":["t"]}`} {
		if _, err := ParseDesign(bad); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}

func TestApproverErrorStopsTheRun(t *testing.T) {
	e := newEnv(t, fakeAgent(t, goodDesign), budget.Limits{}, []string{"true"})
	boom := errors.New("terminal closed")
	_, err := Run(context.Background(), e.deps, e.request(), func(string, string) (bool, error) { return false, boom }, io.Discard)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunNamesTheRepositoryFromItsDirectoryWhenGivenDot(t *testing.T) {
	e := newEnv(t, fakeAgent(t, goodDesign), budget.Limits{}, []string{"true"})
	t.Chdir(e.repo)
	req := e.request()
	req.RepoPath = "."
	var stages []string
	rep, err := Run(context.Background(), e.deps, req, approveAll(&stages), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	if err := e.db.QueryRow(`SELECT repo_id FROM tasks WHERE id = ?`, rep.TaskID).Scan(&id); err != nil || id != "example-repo" {
		t.Fatalf("repo id = %q, err = %v", id, err)
	}
}

func TestRunFailsWhenTheCodeStageFails(t *testing.T) {
	agent := fakeAgent(t, goodDesign)
	// A second script wraps the first and fails the code stage only.
	dir := t.TempDir()
	wrapper := filepath.Join(dir, "copilot")
	script := "#!/bin/sh\ncase \"$2\" in *\"STAGE: code\"*) exit 3;; esac\nexec " + agent + " \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, wrapper, budget.Limits{}, []string{"true"})
	var stages []string
	rep, err := Run(context.Background(), e.deps, e.request(), approveAll(&stages), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "code run failed") {
		t.Fatalf("err = %v", err)
	}
	if st, _ := e.deps.Pipe.State(rep.TaskID); st != pipeline.StateFailed {
		t.Fatalf("state = %s", st)
	}
}

func TestRunFailsWhenTheDesignRunFails(t *testing.T) {
	dir := t.TempDir()
	agent := filepath.Join(dir, "copilot")
	if err := os.WriteFile(agent, []byte("#!/bin/sh\nexit 2\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, agent, budget.Limits{}, []string{"true"})
	var stages []string
	if _, err := Run(context.Background(), e.deps, e.request(), approveAll(&stages), io.Discard); err == nil || !strings.Contains(err.Error(), "design run failed") {
		t.Fatalf("err = %v", err)
	}
}

func TestVerifyWithoutACommandFails(t *testing.T) {
	ok, out := verify(context.Background(), nil, t.TempDir(), time.Second)
	if ok || !strings.Contains(out, "no verification command") {
		t.Fatalf("ok = %v, out = %q", ok, out)
	}
}

func TestVerifyReportsAMissingCommand(t *testing.T) {
	ok, out := verify(context.Background(), []string{"/nonexistent/tool"}, t.TempDir(), time.Minute)
	if ok || out == "" {
		t.Fatalf("ok = %v, out = %q", ok, out)
	}
}

func TestClipShortensLongText(t *testing.T) {
	if got := clip("abcdef", 3); got != "abc…" {
		t.Fatalf("clip = %q", got)
	}
	if got := clip("abc", 3); got != "abc" {
		t.Fatalf("clip = %q", got)
	}
}

func TestRunReportsAFailingGateStore(t *testing.T) {
	e := newEnv(t, fakeAgent(t, goodDesign), budget.Limits{}, []string{"true"})
	if err := e.db.Close(); err != nil {
		t.Fatal(err)
	}
	var stages []string
	if _, err := Run(context.Background(), e.deps, e.request(), approveAll(&stages), io.Discard); err == nil {
		t.Fatal("expected an error from a closed database")
	}
}

func TestRunReportsAFailureStoringAGateVersion(t *testing.T) {
	e := newEnv(t, fakeAgent(t, goodDesign), budget.Limits{}, []string{"true"})
	if _, err := e.db.Exec(`CREATE TRIGGER refuse BEFORE INSERT ON stage_versions BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatal(err)
	}
	var stages []string
	if _, err := Run(context.Background(), e.deps, e.request(), approveAll(&stages), io.Discard); err == nil || !strings.Contains(err.Error(), "injected") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunStopsWhileTheSchedulerIsPaused(t *testing.T) {
	e := newEnv(t, fakeAgent(t, goodDesign), budget.Limits{}, []string{"true"})
	if err := e.deps.Runs.Pause(); err != nil {
		t.Fatal(err)
	}
	var stages []string
	if _, err := Run(context.Background(), e.deps, e.request(), approveAll(&stages), io.Discard); !errors.Is(err, budget.ErrPaused) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunReportsAWorktreeThatStopsBeingOne(t *testing.T) {
	agent := fakeAgent(t, goodDesign)
	wrapper := filepath.Join(t.TempDir(), "copilot")
	script := "#!/bin/sh\n" + agent + " \"$@\"\ncase \"$2\" in *\"STAGE: code\"*) rm -f .git;; esac\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, wrapper, budget.Limits{}, []string{"true"})
	var stages []string
	if _, err := Run(context.Background(), e.deps, e.request(), approveAll(&stages), io.Discard); err == nil {
		t.Fatal("expected an error when the worktree can no longer be inspected")
	}
}

func TestVerifyReportsACommandThatCannotRun(t *testing.T) {
	ok, out := verify(context.Background(), []string{"true"}, t.TempDir(), 0)
	if ok || !strings.Contains(out, "timeout") {
		t.Fatalf("ok = %v, out = %q", ok, out)
	}
}

func TestParseDesignRejectsBrokenJSON(t *testing.T) {
	if _, err := ParseDesign("{oops}"); err == nil {
		t.Fatal("expected error")
	}
}

func TestRegisterRepoReportsAnUnresolvablePath(t *testing.T) {
	old := absPath
	absPath = func(string) (string, error) { return "", errors.New("no working directory") }
	t.Cleanup(func() { absPath = old })
	e := newEnv(t, fakeAgent(t, goodDesign), budget.Limits{}, []string{"true"})
	var stages []string
	if _, err := Run(context.Background(), e.deps, e.request(), approveAll(&stages), io.Discard); err == nil {
		t.Fatal("expected error")
	}
}

func TestRunRecordsTheTaskBranchAndWorktree(t *testing.T) {
	e := newEnv(t, fakeAgent(t, goodDesign), budget.Limits{}, []string{"true"})
	var stages []string
	rep, err := Run(context.Background(), e.deps, e.request(), approveAll(&stages), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	branch, path, err := e.deps.Pipe.Worktree(rep.TaskID)
	if err != nil || branch != rep.Branch || path != rep.Worktree {
		t.Fatalf("recorded %q %q, report has %q %q, err = %v", branch, path, rep.Branch, rep.Worktree, err)
	}
}

func TestRunReportsAFailureRecordingTheWorktree(t *testing.T) {
	e := newEnv(t, fakeAgent(t, goodDesign), budget.Limits{}, []string{"true"})
	if _, err := e.db.Exec(`CREATE TRIGGER refuse BEFORE UPDATE OF branch ON tasks BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatal(err)
	}
	var stages []string
	if _, err := Run(context.Background(), e.deps, e.request(), approveAll(&stages), io.Discard); err == nil || !strings.Contains(err.Error(), "injected") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunReportsAWorktreeThatCannotBeCreated(t *testing.T) {
	e := newEnv(t, fakeAgent(t, goodDesign), budget.Limits{}, []string{"true"})
	req := e.request()
	req.Base = "no-such-branch"
	var stages []string
	if _, err := Run(context.Background(), e.deps, req, approveAll(&stages), io.Discard); err == nil {
		t.Fatal("expected an error for an unknown base branch")
	}
}
