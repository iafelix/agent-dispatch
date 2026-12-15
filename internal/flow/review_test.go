package flow

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iafelix/agent-dispatch/internal/budget"
	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/runs"
	"github.com/iafelix/agent-dispatch/internal/scheduler"
	"github.com/iafelix/agent-dispatch/internal/store"
)

const goodReview = `{"summary":"Checked the approved design","findings":[{"severity":"low","file":"feature.txt","line":1,"message":"Consider a clearer example"}]}`

func reviewEnv(t *testing.T, answer, model string) (*Service, string, string) {
	t.Helper()
	service, id, repo := localEnv(t)
	repo.Roles.Review.Name = "Auditor"
	repo.Roles.Review.Prompt = "Check edge cases."
	if _, err := service.Store.SaveRepository(repo); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(t.TempDir(), "review-args")
	agent := filepath.Join(filepath.Dir(record), "agent")
	event := mustJSON(map[string]any{"type": "assistant.message", "data": map[string]string{"content": answer, "phase": "final_answer"}})
	script := `#!/bin/sh
case "$2" in
*"STAGE: review"*)
  printf '%s\n' "$PWD" "$@" >> '` + record + `'
  while [ $# -gt 0 ]; do
    if [ "$1" = "--usage-output-file" ]; then
      printf '%s' '{"modelMetrics":{"` + model + `":{"usage":{"inputTokens":10,"outputTokens":5}}}}' > "$2"
    fi
    shift
  done
  printf '%s\n' '` + event + `'
  ;;
*) exec '` + fakeAgent(t, goodDesign) + `' "$@" ;;
esac
`
	if err := os.WriteFile(agent, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	service.Deps.Sched = scheduler.New(scheduler.Config{Command: agent}, service.Deps.Runs, budget.New(service.Deps.Runs, budget.Limits{}), service.Deps.Pipe)
	if _, err := service.Store.DB.Exec(`UPDATE stage_versions SET output=json_set(output,'$.review_model','review-model') WHERE task_id=? AND stage='intake'`, id); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []pipeline.Stage{pipeline.StageIntake, pipeline.StageDesign} {
		if stage == pipeline.StageDesign {
			if err := service.Deps.Pipe.Approve(id, stage, 1, "user"); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := service.Step(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	return service, id, record
}

func TestIndependentReviewWaitsForCodeApprovalAndHumanDecision(t *testing.T) {
	service, id, record := reviewEnv(t, goodReview, "review-model")
	execution, err := service.Store.Execution(id)
	if err != nil || execution.Stage != "review" || execution.Status != "waiting" {
		t.Fatalf("review gate missing: %+v %v", execution, err)
	}
	if ran, err := service.Step(context.Background()); ran || err != nil {
		t.Fatalf("review ran before code approval: %v %v", ran, err)
	}
	if err := service.Deps.Pipe.Approve(id, pipeline.StageCode, 1, "user"); err != nil {
		t.Fatal(err)
	}
	if ran, err := service.Step(context.Background()); !ran || err != nil {
		t.Fatalf("review failed: %v %v", ran, err)
	}
	row, err := service.Deps.Pipe.GetVersion(id, pipeline.StageReview, 1)
	if err != nil || row.Actor != "tyr" || row.ApprovedAt != "" || !strings.Contains(row.Output, "Consider a clearer example") {
		t.Fatalf("review not awaiting human approval: %+v %v", row, err)
	}
	if state, err := service.Deps.Pipe.State(id); err != nil || state != pipeline.StateReviewing {
		t.Fatalf("review auto-advanced: %s %v", state, err)
	}
	args, err := os.ReadFile(record)
	if err != nil || !strings.Contains(string(args), "--available-tools=") || !strings.Contains(string(args), "--deny-tool=shell") || !strings.Contains(string(args), "+done") || !strings.Contains(string(args), "verify_ok") || !strings.Contains(string(args), "Auditor") || !strings.Contains(string(args), "Check edge cases.") {
		t.Fatalf("missing constrained review context: %s %v", args, err)
	}
	if ran, err := service.Step(context.Background()); ran || err != nil {
		t.Fatalf("completed review repeated: %v %v", ran, err)
	}
}

func TestIndependentReviewRejectsAuthorModelAndChangedWorktree(t *testing.T) {
	for _, mode := range []string{"same requested model", "same reported model", "worktree changed", "malformed output"} {
		t.Run(mode, func(t *testing.T) {
			answer, model := goodReview, "review-model"
			if mode == "same reported model" {
				model = "m"
			}
			if mode == "malformed output" {
				answer = `{"findings":null}`
			}
			service, id, record := reviewEnv(t, answer, model)
			if mode == "same requested model" {
				if _, err := service.Store.DB.Exec(`UPDATE stage_versions SET output=json_set(output,'$.review_model','m') WHERE task_id=? AND stage='intake'`, id); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "worktree changed" {
				_, path, err := service.Deps.Pipe.Worktree(id)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(path, "feature.txt"), []byte("changed\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			approveCode(t, service, id)
			if _, err := service.Step(context.Background()); err == nil {
				t.Fatal("invalid review accepted")
			}
			execution, err := service.Store.Execution(id)
			if err != nil || execution.Status != "failed" || execution.Error == "" {
				t.Fatalf("failure hidden: %+v %v", execution, err)
			}
			if _, err := service.Deps.Pipe.GetVersion(id, pipeline.StageReview, 1); err == nil {
				t.Fatal("failed review published a result")
			}
			if mode == "same requested model" || mode == "worktree changed" {
				if _, err := os.Stat(record); !os.IsNotExist(err) {
					t.Fatal("reviewer ran on invalid input")
				}
			}
		})
	}
}

func TestReviewSchemaRejectsMalformedAndUnsafeFindings(t *testing.T) {
	for _, answer := range []string{
		"{", "null", `{"summary":"ok","findings":[],"unknown":true}`,
		`{"summary":"ok","findings":[]} trailing`, `{"summary":"ok","findings":[]} {}`,
		`{"summary":" ","findings":[]}`, `{"summary":"ok","findings":null}`,
		mustJSON(Review{Summary: strings.Repeat("x", maxSummaryChars+1), Findings: []Finding{}}),
		mustJSON(Review{Summary: "ok", Findings: make([]Finding, maxReviewFindings+1)}),
	} {
		if _, err := ParseReview(answer); err == nil {
			t.Fatalf("malformed review accepted: %s", answer)
		}
	}
	for _, finding := range []Finding{
		{Severity: "unknown", File: "main.go", Line: 1, Message: "issue"},
		{Severity: "high", File: "../outside.go", Line: 1, Message: "issue"},
		{Severity: "high", File: "/outside.go", Line: 1, Message: "issue"},
		{Severity: "high", File: ".", Line: 1, Message: "issue"},
		{Severity: "high", File: `C:\outside.go`, Line: 1, Message: "issue"},
		{Severity: "high", File: "main.go", Line: 0, Message: "issue"},
		{Severity: "high", File: "main.go", Line: 1, Message: ""},
		{Severity: "high", File: "main.go", Line: 1, Message: strings.Repeat("x", maxSummaryChars+1)},
	} {
		if _, err := ParseReview(mustJSON(Review{Summary: "ok", Findings: []Finding{finding}})); err == nil {
			t.Fatalf("unsafe finding accepted: %+v", finding)
		}
	}
	for _, severity := range []string{"critical", "high", "medium", "low"} {
		if _, err := ParseReview(mustJSON(Review{Summary: "ok", Findings: []Finding{{Severity: severity, File: "src/main.go", Line: 1, Message: "issue"}}})); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ParseReview(`{"summary":"No issues found","findings":[]}`); err != nil {
		t.Fatal(err)
	}
}

func rewriteReviewer(t *testing.T, record, old, replacement string) {
	t.Helper()
	path := filepath.Join(filepath.Dir(record), "agent")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), old) {
		t.Fatalf("missing fake-agent replacement target %q", old)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(body), old, replacement, 1)), 0o700); err != nil {
		t.Fatal(err)
	}
}

func approveCode(t *testing.T, service *Service, id string) {
	t.Helper()
	if err := service.Deps.Pipe.Approve(id, pipeline.StageCode, 1, "user"); err != nil {
		t.Fatal(err)
	}
}

func TestReviewRetriesMalformedOutputOnceThenPublishesValidatedResult(t *testing.T) {
	service, id, record := reviewEnv(t, "not JSON", "review-model")
	old := mustJSON(map[string]any{"type": "assistant.message", "data": map[string]string{"content": "not JSON", "phase": "final_answer"}})
	good := mustJSON(map[string]any{"type": "assistant.message", "data": map[string]string{"content": goodReview, "phase": "final_answer"}})
	marker := filepath.Join(filepath.Dir(record), "attempted")
	rewriteReviewer(t, record, "printf '%s\\n' '"+old+"'", "if [ -f '"+marker+"' ]; then printf '%s\\n' '"+good+"'; else printf '%s\\n' '"+old+"'; fi\ntouch '"+marker+"'")
	approveCode(t, service, id)
	if _, err := service.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	totals, err := service.Deps.Runs.TaskTotals(id)
	if err != nil || totals.Runs != 4 {
		t.Fatalf("expected exactly two review attempts: %+v %v", totals, err)
	}
	row, err := service.Deps.Pipe.GetVersion(id, pipeline.StageReview, 1)
	var report ReviewReport
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(row.Output), &report); err != nil || report.CodeVersion != 1 || report.DesignVersion != 1 || report.IntakeVersion != 1 || len(report.ReviewerModels) != 1 {
		t.Fatalf("missing review provenance: %+v %v", report, err)
	}
}

func TestReviewFailuresNeverPublishAndRequireExplicitRetry(t *testing.T) {
	for _, mode := range []string{"no snapshot", "wrong evidence version", "missing author", "missing requested model", "missing reported model",
		"missing worktree", "invalid worktree", "missing design", "temporary directory unavailable", "agent cannot start",
		"agent failed", "budget refused", "unknown finding file", "worktree changed during review", "worktree unreadable during review", "publish failed", "finish failed"} {
		t.Run(mode, func(t *testing.T) {
			service, id, record := reviewEnv(t, goodReview, "review-model")
			approveCode(t, service, id)
			claim, err := service.Store.ClaimRequest()
			if err != nil {
				t.Fatal(err)
			}
			var query string
			switch mode {
			case "no snapshot":
				query = `DELETE FROM code_snapshots`
			case "wrong evidence version":
				query = `UPDATE code_snapshots SET design_version=99`
			case "missing author":
				query = `UPDATE code_snapshots SET author_models='[""]'`
			case "missing requested model":
				query = `UPDATE stage_versions SET output=json_set(output,'$.review_model','') WHERE stage='intake'`
			case "missing reported model":
				rewriteReviewer(t, record, `"review-model":{"usage"`, `"":{ "usage"`)
			case "missing worktree":
				query = `UPDATE tasks SET worktree=NULL`
			case "invalid worktree":
				query = `UPDATE tasks SET worktree='/not/managed'`
			case "missing design":
				query = `DELETE FROM stage_versions WHERE stage='design'`
			case "temporary directory unavailable":
				t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
			case "agent cannot start":
				service.Deps.Sched = scheduler.New(scheduler.Config{Command: "/missing/agent"}, service.Deps.Runs, budget.New(service.Deps.Runs, budget.Limits{}), service.Deps.Pipe)
			case "agent failed":
				rewriteReviewer(t, record, `case "$2" in`, "exit 2\n"+`case "$2" in`)
			case "budget refused":
				service.Deps.Sched = scheduler.New(scheduler.Config{Command: filepath.Join(filepath.Dir(record), "agent")}, service.Deps.Runs, budget.New(service.Deps.Runs, budget.Limits{MaxRunsPerTask: 2}), service.Deps.Pipe)
			case "unknown finding file":
				rewriteReviewer(t, record, "feature.txt", "unrelated.txt")
			case "worktree changed during review", "worktree unreadable during review":
				_, path, err := service.Deps.Pipe.Worktree(id)
				if err != nil {
					t.Fatal(err)
				}
				target := "feature.txt"
				if mode == "worktree unreadable during review" {
					target = ".git"
				}
				rewriteReviewer(t, record, `case "$2" in`, "printf changed > '"+filepath.Join(path, target)+"'\n"+`case "$2" in`)
			case "publish failed":
				query = `CREATE TRIGGER fail_review BEFORE INSERT ON stage_versions WHEN NEW.stage='review' BEGIN SELECT RAISE(ABORT,'injected'); END`
			case "finish failed":
				query = `CREATE TRIGGER fail_finish BEFORE UPDATE ON task_requests WHEN NEW.status='done' BEGIN SELECT RAISE(ABORT,'injected'); END`
			}
			if query != "" {
				if _, err := service.Store.DB.Exec(query); err != nil {
					t.Fatal(err)
				}
			}
			if err := service.execute(context.Background(), claim); err == nil {
				t.Fatal("review failure hidden")
			}
			if mode != "finish failed" {
				if _, err := service.Deps.Pipe.GetVersion(id, pipeline.StageReview, 1); err == nil {
					t.Fatal("invalid review published")
				}
			}
			if err := service.Store.FinishRequest(id, "review", "failed", "visible failure"); err != nil {
				t.Fatal(err)
			}
			if ran, err := service.Step(context.Background()); ran || err != nil {
				t.Fatalf("failed review automatically retried: %v %v", ran, err)
			}
		})
	}
}

func TestReviewRetryKeepsCodeEvidenceAndDoesNotRerunCode(t *testing.T) {
	service, id, record := reviewEnv(t, goodReview, "review-model")
	approveCode(t, service, id)
	rewriteReviewer(t, record, `case "$2" in`, "exit 2\n"+`case "$2" in`)
	if _, err := service.Step(context.Background()); err == nil {
		t.Fatal("failed reviewer accepted")
	}
	rewriteReviewer(t, record, "exit 2\n", "")
	if err := service.Store.RetryRequest(id); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	var codeRuns int
	if err := service.Store.DB.QueryRow(`SELECT COUNT(*) FROM runs WHERE task_id=? AND stage='code'`, id).Scan(&codeRuns); err != nil || codeRuns != 1 {
		t.Fatalf("review retry reran code: %d %v", codeRuns, err)
	}
}

func TestCodeSnapshotFailuresStopBeforeReviewGate(t *testing.T) {
	for _, mode := range []string{"unknown author history", "empty author history", "empty model identity", "diff failed", "oversized diff", "snapshot write failed"} {
		t.Run(mode, func(t *testing.T) {
			service, id, _ := localEnv(t)
			if _, err := service.Store.DB.Exec(`UPDATE stage_versions SET output=json_set(output,'$.review_model','review-model') WHERE stage='intake'`); err != nil {
				t.Fatal(err)
			}
			if _, err := service.Step(context.Background()); err != nil {
				t.Fatal(err)
			}
			if err := service.Deps.Pipe.Approve(id, pipeline.StageDesign, 1, "user"); err != nil {
				t.Fatal(err)
			}
			var query string
			switch mode {
			case "unknown author history":
				query = `CREATE TRIGGER alter_models AFTER UPDATE OF status ON runs BEGIN UPDATE runs SET reported_models='[]' WHERE id=NEW.id; END`
			case "empty author history":
				query = `CREATE TRIGGER alter_models AFTER UPDATE OF status ON runs BEGIN DELETE FROM runs WHERE id=NEW.id; END`
			case "empty model identity":
				query = `CREATE TRIGGER alter_models AFTER UPDATE OF status ON runs BEGIN UPDATE runs SET reported_models='[""]' WHERE id=NEW.id; END`
			case "diff failed":
				query = `UPDATE repos SET config=json_set(config,'$.verify',json('["sh","-c","printf broken > .git"]'))`
			case "oversized diff":
				query = `UPDATE repos SET config=json_set(config,'$.verify',json('["sh","-c","printf %1100000s x > feature.txt"]'))`
			case "snapshot write failed":
				query = `CREATE TRIGGER fail_snapshot BEFORE INSERT ON code_snapshots BEGIN SELECT RAISE(ABORT,'injected'); END`
			}
			if _, err := service.Store.DB.Exec(query); err != nil {
				t.Fatal(err)
			}
			if _, err := service.Step(context.Background()); err == nil {
				t.Fatal("code evidence failure hidden")
			}
			execution, err := service.Store.Execution(id)
			if err != nil || execution.Status != "failed" || execution.Stage != "code" {
				t.Fatalf("invalid code advanced to review: %+v %v", execution, err)
			}
		})
	}
}

func TestReviewRejectsEarlierAuthorsEvenAfterSuccessfulRetry(t *testing.T) {
	service, id, record := reviewEnv(t, goodReview, "review-model")
	prior, err := service.Deps.Runs.Start(id, "code", "copilot", "another-model")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Deps.Runs.Finish(prior, runs.StatusFailed, 1, runs.Usage{}, "review-model"); err != nil {
		t.Fatal(err)
	}
	if err := service.Store.FinishRequest(id, "code", "failed", "retry deliberately"); err != nil {
		t.Fatal(err)
	}
	if err := service.Store.RetryRequest(id); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := service.Deps.Pipe.Approve(id, pipeline.StageCode, 2, "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Step(context.Background()); err == nil {
		t.Fatal("an earlier author was allowed to review")
	}
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Fatal("overlapping reviewer was invoked")
	}
}

func TestReviewCannotConsumeEditedCodeEvidence(t *testing.T) {
	service, id, _ := reviewEnv(t, goodReview, "review-model")
	if _, err := service.Deps.Pipe.Edit(id, pipeline.StageCode, 1, "user", `{"verify_ok":true,"author_models":["invented"]}`); err != nil {
		t.Fatal(err)
	}
	if err := service.Deps.Pipe.Approve(id, pipeline.StageCode, 2, "user"); err != nil {
		t.Fatal(err)
	}
	claim, err := service.Store.ClaimRequest()
	if err != nil || claim.CodeVersion != 2 {
		t.Fatalf("edited version not pinned: %+v %v", claim, err)
	}
	if err := service.execute(context.Background(), claim); err == nil {
		t.Fatal("edited stage output forged review evidence")
	}
	if _, err := service.Store.CodeSnapshot(id, 2); err != store.ErrNotFound {
		t.Fatalf("edited output created evidence: %v", err)
	}
}

func TestIndependentReviewRequirementCannotBeRemovedFromIntake(t *testing.T) {
	service, id, _ := localEnv(t)
	if _, err := service.Store.DB.Exec(`UPDATE task_requests SET review_required=1 WHERE task_id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Step(context.Background()); err == nil || !strings.Contains(err.Error(), "requires an independent reviewer") {
		t.Fatalf("review requirement bypassed: %v", err)
	}
	if totals, err := service.Deps.Runs.TaskTotals(id); err != nil || totals.Runs != 0 {
		t.Fatalf("invalid intake started an agent: %+v %v", totals, err)
	}
}

// fixAgent makes the fake agent answer a requested-changes code run with new content.
func fixAgent(t *testing.T, record string) string {
	t.Helper()
	prompts := filepath.Join(filepath.Dir(record), "fix-prompts")
	event := mustJSON(map[string]any{"type": "assistant.message", "data": map[string]string{"content": "fixed", "phase": "final_answer"}})
	rewriteReviewer(t, record, "*) exec '", `*"Requested changes"*)
  printf '%s\n' "$2" >> '`+prompts+`'
  echo fixed > feature.txt
  while [ $# -gt 0 ]; do
    if [ "$1" = "--usage-output-file" ]; then
      printf '%s' '{"modelMetrics":{"m":{"usage":{"inputTokens":10,"outputTokens":5}}}}' > "$2"
    fi
    shift
  done
  printf '%s\n' '`+event+`'
  ;;
*) exec '`)
	return prompts
}

func reviewedTask(t *testing.T) (*Service, string, string) {
	t.Helper()
	service, id, record := reviewEnv(t, goodReview, "review-model")
	if _, err := service.Store.DB.Exec(`UPDATE task_requests SET review_required=1 WHERE task_id=?`, id); err != nil {
		t.Fatal(err)
	}
	approveCode(t, service, id)
	if _, err := service.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	return service, id, record
}

func TestRequestedReviewChangesRunAFixThenAnApprovedReReview(t *testing.T) {
	service, id, record := reviewedTask(t)
	prompts := fixAgent(t, record)
	if err := service.Deps.Pipe.RequestChanges(id, pipeline.StageReview, 1, "user", "Use a clearer example"); err != nil {
		t.Fatal(err)
	}
	if ran, err := service.Step(context.Background()); !ran || err != nil {
		t.Fatalf("fix run failed: %v %v", ran, err)
	}
	body, err := os.ReadFile(prompts)
	if err != nil || !strings.Contains(string(body), "Use a clearer example") || !strings.Contains(string(body), "Consider a clearer example") || !strings.Contains(string(body), "Approved design") {
		t.Fatalf("fix prompt lacks the feedback or design: %s %v", body, err)
	}
	if execution, err := service.Store.Execution(id); err != nil || execution.Stage != "review" || execution.Status != "waiting" {
		t.Fatalf("fixed code must wait for review: %+v %v", execution, err)
	}
	if ran, err := service.Step(context.Background()); ran || err != nil {
		t.Fatalf("review ran before the fixed code was approved: %v %v", ran, err)
	}
	if err := service.Deps.Pipe.Approve(id, pipeline.StageCode, 2, "user"); err != nil {
		t.Fatal(err)
	}
	if ran, err := service.Step(context.Background()); !ran || err != nil {
		t.Fatalf("re-review failed: %v %v", ran, err)
	}
	review, err := service.Deps.Pipe.GetVersion(id, pipeline.StageReview, 2)
	if err != nil || !strings.Contains(review.Output, `"code_version":2`) || review.ApprovedAt != "" {
		t.Fatalf("re-review not pinned to the fixed code: %+v %v", review, err)
	}
	snapshot, err := service.Store.CodeSnapshot(id, 2)
	if err != nil || !strings.Contains(snapshot.Patch, "fixed") {
		t.Fatalf("fixed code has no evidence: %+v %v", snapshot, err)
	}
	if state, err := service.Deps.Pipe.State(id); err != nil || state != pipeline.StateReviewing {
		t.Fatalf("state = %s %v", state, err)
	}
}

func TestFixRunFailuresAreVisibleAndRetryRerunsTheFix(t *testing.T) {
	service, id, record := reviewedTask(t)
	fixAgent(t, record)
	rewriteReviewer(t, record, "echo fixed > feature.txt", "echo fixed > feature.txt; trap 'exit 2' EXIT")
	if err := service.Deps.Pipe.RequestChanges(id, pipeline.StageReview, 1, "user", "Use a clearer example"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Step(context.Background()); err == nil {
		t.Fatal("failed fix run hidden")
	}
	if execution, err := service.Store.Execution(id); err != nil || execution.Status != "failed" || execution.Stage != "code" {
		t.Fatalf("failed fix must wait for a deliberate retry: %+v %v", execution, err)
	}
	rewriteReviewer(t, record, "; trap 'exit 2' EXIT", "")
	if err := service.Store.RetryRequest(id); err != nil {
		t.Fatal(err)
	}
	if ran, err := service.Step(context.Background()); !ran || err != nil {
		t.Fatalf("retried fix failed: %v %v", ran, err)
	}
	if err := service.Deps.Pipe.Approve(id, pipeline.StageCode, 2, "user"); err != nil {
		t.Fatalf("the retried fix did not produce the next code version: %v", err)
	}
}

func TestChangesRequestedWithoutARequiredReviewNeverStartAFix(t *testing.T) {
	service, id, record := reviewEnv(t, goodReview, "review-model")
	fixAgent(t, record)
	approveCode(t, service, id)
	if _, err := service.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := service.Deps.Pipe.RequestChanges(id, pipeline.StageReview, 1, "user", "Use a clearer example"); err != nil {
		t.Fatal(err)
	}
	if ran, err := service.Step(context.Background()); ran || err != nil {
		t.Fatalf("a task without a required reviewer started a fix: %v %v", ran, err)
	}
}

func TestFixStartFailuresAreVisible(t *testing.T) {
	for _, mode := range []string{"reopen", "versions"} {
		t.Run(mode, func(t *testing.T) {
			service, id, record := reviewedTask(t)
			fixAgent(t, record)
			if err := service.Deps.Pipe.RequestChanges(id, pipeline.StageReview, 1, "user", "Use a clearer example"); err != nil {
				t.Fatal(err)
			}
			query := `UPDATE stage_versions SET version='x' WHERE stage='review'`
			if mode == "reopen" {
				query = `CREATE TRIGGER fail_reopen BEFORE UPDATE OF state ON tasks BEGIN SELECT RAISE(ABORT,'injected'); END`
			}
			if _, err := service.Store.DB.Exec(query); err != nil {
				t.Fatal(err)
			}
			if _, err := service.Step(context.Background()); err == nil {
				t.Fatal("fix start failure hidden")
			}
			if execution, err := service.Store.Execution(id); err != nil || execution.Status != "failed" {
				t.Fatalf("fix start failure not recorded: %+v %v", execution, err)
			}
		})
	}
}

func TestReviewFeedbackIsEmptyWithoutARequestedChange(t *testing.T) {
	service, id, _ := reviewedTask(t)
	feedback, err := reviewFeedback(service.Deps, store.Claim{TaskID: id, ReviewRequired: true})
	if err != nil || feedback != "" {
		t.Fatalf("feedback = %q, %v", feedback, err)
	}
}
