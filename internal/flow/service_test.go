package flow

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iafelix/agent-dispatch/internal/budget"
	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/scheduler"
	"github.com/iafelix/agent-dispatch/internal/store"
)

func TestUIWorkflowRunsOnlyApprovedStagesAndStopsForReview(t *testing.T) {
	e := newEnv(t, fakeAgent(t, goodDesign), budget.Limits{}, []string{"true"})
	s := &store.Store{DB: e.db}
	repo, err := s.SaveRepository(store.Repository{Name: "example", Path: e.repo, Base: "main", Verify: []string{"true"}, LocalRuns: true})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.CreateRequest(store.TaskInput{RepoID: repo.ID, Title: "Add example", Description: "Write feature.txt"})
	if err != nil {
		t.Fatal(err)
	}
	service := &Service{Store: s, Deps: e.deps}
	if ran, err := service.Step(context.Background()); err != nil || ran {
		t.Fatalf("ran without approval: %v %v", ran, err)
	}
	if err := e.deps.Pipe.Approve(id, pipeline.StageIntake, 1, "user"); err != nil {
		t.Fatal(err)
	}
	if ran, err := service.Step(context.Background()); err != nil || !ran {
		t.Fatalf("design: %v %v", ran, err)
	}
	if ran, err := service.Step(context.Background()); err != nil || ran {
		t.Fatalf("code ran without approval: %v %v", ran, err)
	}
	if err := e.deps.Pipe.Approve(id, pipeline.StageDesign, 1, "user"); err != nil {
		t.Fatal(err)
	}
	if ran, err := service.Step(context.Background()); err != nil || !ran {
		t.Fatalf("code: %v %v", ran, err)
	}
	state, err := e.deps.Pipe.State(id)
	if err != nil || state != pipeline.StateReviewing {
		t.Fatalf("state=%s err=%v", state, err)
	}
	_, path, err := e.deps.Pipe.Worktree(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(path, "feature.txt")); err != nil {
		t.Fatal(err)
	}
	review, err := e.deps.Pipe.GetVersion(id, pipeline.StageReview, 1)
	if err != nil || review.ApprovedAt != "" {
		t.Fatalf("review=%+v err=%v", review, err)
	}
	totals, err := e.deps.Runs.TaskTotals(id)
	if err != nil || totals.Runs != 2 || totals.Tokens == 0 {
		t.Fatalf("totals=%+v err=%v", totals, err)
	}
}

func TestUIWorkflowSurfacesAgentFailureWithoutAdvancing(t *testing.T) {
	e := newEnv(t, "/nonexistent/agent", budget.Limits{}, []string{"true"})
	s := &store.Store{DB: e.db}
	repo, err := s.SaveRepository(store.Repository{Name: "example", Path: e.repo, Base: "main", Verify: []string{"true"}, LocalRuns: true})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.CreateRequest(store.TaskInput{RepoID: repo.ID, Title: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.deps.Pipe.Approve(id, pipeline.StageIntake, 1, "user"); err != nil {
		t.Fatal(err)
	}
	service := &Service{Store: s, Deps: e.deps}
	if ran, err := service.Step(context.Background()); !ran || err == nil {
		t.Fatalf("failure hidden: %v %v", ran, err)
	}
	result, err := s.Execution(id)
	if err != nil || result.Status != "failed" || result.Error == "" {
		t.Fatalf("execution=%+v err=%v", result, err)
	}
}

func localEnv(t *testing.T) (*Service, string, store.Repository) {
	t.Helper()
	e := newEnv(t, fakeAgent(t, goodDesign), budget.Limits{}, []string{"true"})
	s := &store.Store{DB: e.db}
	repo, err := s.SaveRepository(store.Repository{Name: "example", Path: e.repo, Base: "main", Verify: []string{"true"}, LocalRuns: true})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.CreateRequest(store.TaskInput{RepoID: repo.ID, Title: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.deps.Pipe.Approve(id, pipeline.StageIntake, 1, "user"); err != nil {
		t.Fatal(err)
	}
	return &Service{Store: s, Deps: e.deps}, id, repo
}

func TestLocalRepositoryValidation(t *testing.T) {
	service, _, repo := localEnv(t)
	if _, err := ValidateRepository(context.Background(), repo); err != nil {
		t.Fatal(err)
	}
	cases := []store.Repository{
		{}, {Name: "example", Path: repo.Path, Base: "main", Verify: []string{""}},
		{Name: "example", Path: t.TempDir(), Base: "main", Verify: []string{"true"}},
		{Name: "example", Path: repo.Path, Base: "--unsafe", Verify: []string{"true"}},
		{Name: "example", Path: repo.Path, Base: "missing", Verify: []string{"true"}},
	}
	for _, input := range cases {
		if _, err := ValidateRepository(context.Background(), input); !errors.Is(err, store.ErrInvalidInput) {
			t.Fatalf("validation: %v", err)
		}
	}
	if err := service.Store.Close(); err != nil {
		t.Fatal(err)
	}
	if ran, err := service.Step(context.Background()); ran || err == nil {
		t.Fatalf("closed worker: %v %v", ran, err)
	}
}

func TestConfiguredRolesChooseModelsAndAddRoleInstructions(t *testing.T) {
	service, id, repo := localEnv(t)
	repo.Roles.Design = store.AgentRole{Name: "Planner", Avatar: "freya", Model: "design-model", Prompt: "Design guidance."}
	repo.Roles.Code = store.AgentRole{Name: "Builder", Avatar: "thor", Model: "code-model", Prompt: "Code guidance."}
	if _, err := service.Store.SaveRepository(repo); err != nil {
		t.Fatal(err)
	}
	if err := service.Deps.Pipe.Approve(id, pipeline.StageIntake, 1, "user"); err != nil {
		t.Fatal(err)
	}
	if ran, err := service.Step(context.Background()); err != nil || !ran {
		t.Fatalf("design run: %v %v", ran, err)
	}
	if err := service.Deps.Pipe.Approve(id, pipeline.StageDesign, 1, "user"); err != nil {
		t.Fatal(err)
	}
	if ran, err := service.Step(context.Background()); err != nil || !ran {
		t.Fatalf("code run: %v %v", ran, err)
	}
	rows, err := service.Store.DB.Query(`SELECT stage,model FROM runs WHERE task_id=? ORDER BY id`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]string{}
	for rows.Next() {
		var stage, model string
		if err := rows.Scan(&stage, &model); err != nil {
			t.Fatal(err)
		}
		got[stage] = model
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if got["design"] != "design-model" || got["code"] != "code-model" {
		t.Fatalf("configured stage models = %v", got)
	}
	req := Request{Title: "Example", Description: "Task description",
		DesignRole: repo.Roles.Design, CodeRole: repo.Roles.Code}
	if !strings.Contains(designPrompt(req), "Planner") || !strings.Contains(designPrompt(req), "Design guidance.") {
		t.Fatalf("design role instructions missing: %s", designPrompt(req))
	}
	if !strings.Contains(codePrompt(req, Design{}), "Builder") || !strings.Contains(codePrompt(req, Design{}), "Code guidance.") {
		t.Fatalf("code role instructions missing: %s", codePrompt(req, Design{}))
	}
}

func TestTaskRolesResolveConfiguredDefaultsAndOverrides(t *testing.T) {
	repo := store.Repository{Roles: store.RoleSettings{
		Design: store.AgentRole{Name: "Planner", Model: "design-default"},
		Code:   store.AgentRole{Name: "Builder", Model: "code-default"},
		Review: store.AgentRole{Name: "Auditor", Model: "review-default"},
	}}
	tests := []struct {
		name        string
		input       store.TaskInput
		designModel string
		codeModel   string
		reviewModel string
	}{
		{name: "repository defaults", designModel: "design-default", codeModel: "code-default"},
		{name: "task author override", input: store.TaskInput{Model: "task-model"}, designModel: "task-model", codeModel: "task-model"},
		{name: "stage overrides", input: store.TaskInput{DesignModel: "custom-design", CodeModel: "custom-code", ReviewModel: "custom-review"},
			designModel: "custom-design", codeModel: "custom-code", reviewModel: "custom-review"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			design, code, review := taskRoles(repo, tt.input)
			if design.Name != "Planner" || design.Model != tt.designModel ||
				code.Name != "Builder" || code.Model != tt.codeModel ||
				review.Name != "Auditor" || review.Model != tt.reviewModel {
				t.Fatalf("resolved roles = %+v, %+v, %+v", design, code, review)
			}
		})
	}
}

func TestLocalStageFailuresAreVisibleAndNeverProceed(t *testing.T) {
	for _, tt := range []struct {
		name string
		code bool
		sql  string
	}{
		{"invalid intake JSON", false, `UPDATE stage_versions SET output='{' WHERE stage='intake'`},
		{"empty intake title", false, `UPDATE stage_versions SET output='{"title":""}' WHERE stage='intake'`},
		{"missing repository config", false, `UPDATE repos SET config='{"local_runs":true}' WHERE name='example'`},
		{"design publishing failure", false, `CREATE TRIGGER fail_stage BEFORE INSERT ON stage_versions WHEN NEW.stage='design' BEGIN SELECT RAISE(ABORT,'injected'); END`},
		{"design transition failure", false, `CREATE TRIGGER fail_stage BEFORE UPDATE ON tasks WHEN NEW.state='planned' BEGIN SELECT RAISE(ABORT,'injected'); END`},
		{"malformed design", true, `UPDATE stage_versions SET output='{}' WHERE stage='design'`},
		{"code transition failure", true, `CREATE TRIGGER fail_stage BEFORE UPDATE ON tasks WHEN NEW.state='designed' BEGIN SELECT RAISE(ABORT,'injected'); END`},
		{"missing recorded worktree column", true, `ALTER TABLE tasks RENAME COLUMN worktree TO previous_worktree`},
		{"missing base branch", true, `UPDATE repos SET config=json_set(config,'$.base','missing') WHERE name='example'`},
		{"worktree binding failure", true, `CREATE TRIGGER fail_stage BEFORE UPDATE OF branch ON tasks BEGIN SELECT RAISE(ABORT,'injected'); END`},
		{"running transition failure", true, `CREATE TRIGGER fail_stage BEFORE UPDATE ON tasks WHEN NEW.state='running' BEGIN SELECT RAISE(ABORT,'injected'); END`},
		{"review publishing failure", true, `CREATE TRIGGER fail_stage BEFORE INSERT ON stage_versions WHEN NEW.stage='review' BEGIN SELECT RAISE(ABORT,'injected'); END`},
		{"verification failure", true, `UPDATE repos SET config=json_set(config,'$.verify',json('["false"]')) WHERE name='example'`},
		{"review transition failure", true, `CREATE TRIGGER fail_stage BEFORE UPDATE ON tasks WHEN NEW.state='reviewing' BEGIN SELECT RAISE(ABORT,'injected'); END`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			service, id, _ := localEnv(t)
			if tt.code {
				if _, err := service.Step(context.Background()); err != nil {
					t.Fatal(err)
				}
				if err := service.Deps.Pipe.Approve(id, pipeline.StageDesign, 1, "user"); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := service.Store.DB.Exec(tt.sql); err != nil {
				t.Fatal(err)
			}
			if _, err := service.Step(context.Background()); err == nil {
				t.Fatal("stage failure hidden")
			}
			result, err := service.Store.Execution(id)
			if err != nil || result.Status != "failed" || result.Error == "" {
				t.Fatalf("failure=%+v err=%v", result, err)
			}
		})
	}
}

func TestLocalWorkflowRevisesDesignAndReusesWorktreeAfterExplicitRetry(t *testing.T) {
	service, id, _ := localEnv(t)
	if _, err := service.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := service.Deps.Pipe.RequestChanges(id, pipeline.StageDesign, 1, "user", "Keep the change small"); err != nil {
		t.Fatal(err)
	}
	if ran, err := service.Step(context.Background()); !ran || err != nil {
		t.Fatalf("revision: %v %v", ran, err)
	}
	if err := service.Deps.Pipe.Approve(id, pipeline.StageDesign, 2, "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, path, err := service.Deps.Pipe.Worktree(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Store.FinishRequest(id, "code", "failed", "deliberate retry"); err != nil {
		t.Fatal(err)
	}
	if err := service.Store.RetryRequest(id); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, again, err := service.Deps.Pipe.Worktree(id)
	if err != nil || path != again {
		t.Fatalf("worktree changed: %s %s %v", path, again, err)
	}
}

func TestLocalClaimsPinInputsAndRejectLiveEdits(t *testing.T) {
	service, id, repo := localEnv(t)
	claim, err := service.Store.ClaimRequest()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Deps.Pipe.Edit(id, pipeline.StageIntake, 1, "user", `{"title":"different"}`); !errors.Is(err, pipeline.ErrExecuting) {
		t.Fatalf("live edit: %v", err)
	}
	for _, bad := range []store.Claim{
		{TaskID: id, RepoID: "missing", IntakeVersion: 1, Stage: "design"},
		{TaskID: id, RepoID: repo.ID, IntakeVersion: 99, Stage: "design"},
		{TaskID: id, RepoID: repo.ID, IntakeVersion: 1, DesignVersion: 99, Stage: "design"},
		{TaskID: id, RepoID: repo.ID, IntakeVersion: 1, DesignVersion: 99, Stage: "code"},
	} {
		if err := service.execute(context.Background(), bad); err == nil {
			t.Fatal("invalid pinned input accepted")
		}
	}
	old := localTaskState
	localTaskState = func(*pipeline.Pipeline, string) (pipeline.State, error) { return "", errors.New("state unavailable") }
	t.Cleanup(func() { localTaskState = old })
	if err := service.execute(context.Background(), claim); err == nil {
		t.Fatal("state error hidden")
	}
}

type failedWorkerWriter struct{}

func (failedWorkerWriter) Write([]byte) (int, error) { return 0, errors.New("output unavailable") }

func TestLocalWorkerLifecycleAndCancellation(t *testing.T) {
	for _, mode := range []string{"idle", "closed", "stage failure", "writer failure", "cancelled stage"} {
		t.Run(mode, func(t *testing.T) {
			service, id, _ := localEnv(t)
			if mode == "idle" {
				if _, err := service.Store.DB.Exec(`UPDATE stage_versions SET approved_at=NULL`); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "closed" {
				_ = service.Store.Close()
			}
			if mode == "stage failure" || mode == "writer failure" || mode == "cancelled stage" {
				service.Deps.Sched = scheduler.New(scheduler.Config{Command: "/nonexistent/agent", Workers: 1}, service.Deps.Runs, budget.New(service.Deps.Runs, budget.Limits{}), service.Deps.Pipe)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
			defer cancel()
			if mode == "cancelled stage" {
				cancel()
				if _, err := service.Step(ctx); err == nil {
					t.Fatal("cancelled stage hidden")
				}
				result, err := service.Store.Execution(id)
				if err != nil || result.Status != "interrupted" {
					t.Fatalf("cancelled: %+v %v", result, err)
				}
				return
			}
			output := io.Discard
			if mode == "writer failure" {
				output = failedWorkerWriter{}
			}
			err := service.Run(ctx, output)
			if (mode == "closed" || mode == "writer failure") && err == nil {
				t.Fatal("worker failure hidden")
			}
			if mode == "idle" || mode == "stage failure" {
				if err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestLocalCodeAgentFailureIsStored(t *testing.T) {
	service, id, _ := localEnv(t)
	if _, err := service.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := service.Deps.Pipe.Approve(id, pipeline.StageDesign, 1, "user"); err != nil {
		t.Fatal(err)
	}
	service.Deps.Sched = scheduler.New(scheduler.Config{Command: "/nonexistent/agent", Workers: 1}, service.Deps.Runs, budget.New(service.Deps.Runs, budget.Limits{}), service.Deps.Pipe)
	if _, err := service.Step(context.Background()); err == nil || !strings.Contains(err.Error(), "nonexistent") {
		t.Fatalf("agent failure: %v", err)
	}
}
