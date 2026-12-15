package store

import (
	"errors"
	"testing"
)

func requestStore(t *testing.T) (*Store, Repository) {
	t.Helper()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	s.DB.SetMaxOpenConns(1)
	repo, err := s.SaveRepository(Repository{Name: "example-repo", Path: "/example/repo", Base: "main", Verify: []string{"go", "test", "./..."}, LocalRuns: true})
	if err != nil {
		t.Fatal(err)
	}
	return s, repo
}

func TestRequestStoreReportsMissingAndCorruptRegistrations(t *testing.T) {
	s, repo := requestStore(t)
	if _, err := s.Repository("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing registration: %v", err)
	}
	if _, err := s.CreateRequest(TaskInput{RepoID: "missing", Title: "Example"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unregistered task: %v", err)
	}
	if _, err := s.Execution("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing execution: %v", err)
	}
	if _, err := s.SaveRepository(Repository{}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid registration: %v", err)
	}
	repos, err := s.Repositories()
	if err != nil || len(repos) != 1 {
		t.Fatalf("registrations: %+v %v", repos, err)
	}
	if _, err := s.repositories(`SELECT NULL,NULL,NULL`); err == nil {
		t.Fatal("corrupt registration was accepted")
	}
	if _, err := s.DB.Exec(`UPDATE repos SET config='invalid' WHERE id=?`, repo.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Repository(repo.ID); err == nil {
		t.Fatal("invalid persisted config was accepted")
	}
}

func TestRequestCreationRollsBackEachFailedWrite(t *testing.T) {
	for _, table := range []string{"tasks", "stage_versions"} {
		t.Run(table, func(t *testing.T) {
			s, repo := requestStore(t)
			if _, err := s.DB.Exec(`CREATE TRIGGER fail_write BEFORE INSERT ON ` + table + ` BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
				t.Fatal(err)
			}
			if _, err := s.CreateRequest(TaskInput{RepoID: repo.ID, Title: "Example"}); err == nil {
				t.Fatal("expected write failure")
			}
			var count int
			if err := s.DB.QueryRow(`SELECT COUNT(*) FROM tasks`).Scan(&count); err != nil || count != 0 {
				t.Fatalf("partial task=%d err=%v", count, err)
			}
		})
	}
}

func TestRequestRetryIsExplicitAndPreservesItsStage(t *testing.T) {
	s, repo := requestStore(t)
	id, err := s.CreateRequest(TaskInput{RepoID: repo.ID, Title: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RetryRequest(id); !errors.Is(err, ErrConflict) {
		t.Fatalf("waiting task retry: %v", err)
	}
	if err := s.FinishRequest(id, "code", "failed", "verification failed"); err != nil {
		t.Fatal(err)
	}
	if err := s.RetryRequest(id); err != nil {
		t.Fatal(err)
	}
	result, err := s.Execution(id)
	if err != nil || result.Status != "waiting" || result.Stage != "code" || result.Error != "" {
		t.Fatalf("retry=%+v err=%v", result, err)
	}
	for _, table := range []string{"task_requests", "tasks"} {
		if err := s.FinishRequest(id, "code", "failed", "failed"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.Exec(`CREATE TRIGGER fail_retry BEFORE UPDATE ON ` + table + ` BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
			t.Fatal(err)
		}
		if err := s.RetryRequest(id); err == nil {
			t.Fatal("retry ignored database failure")
		}
		if _, err := s.DB.Exec(`DROP TRIGGER fail_retry`); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRequestStoreFailsLoudlyOnTransactionAndDatabaseErrors(t *testing.T) {
	s, repo := requestStore(t)
	if _, err := s.DB.Exec(`BEGIN`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRequest(TaskInput{RepoID: repo.ID, Title: "Example"}); err == nil {
		t.Fatal("nested transaction was accepted")
	}
	if err := s.RetryRequest("missing"); err == nil {
		t.Fatal("nested retry transaction was accepted")
	}
	if _, err := s.DB.Exec(`ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Repository(repo.ID); err == nil {
		t.Fatal("closed repository store")
	}
	if _, err := s.ClaimRequest(); err == nil {
		t.Fatal("closed execution store")
	}
	if _, err := s.Execution("missing"); err == nil {
		t.Fatal("closed execution lookup")
	}
}
func TestDuplicateRegistrationNeedsAnExplicitEdit(t *testing.T) {
	s, repo := requestStore(t)
	repo.ID = ""
	if _, err := s.SaveRepository(repo); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate registration: %v", err)
	}
}

func TestRequestIsCreatedAtomicallyAndWaitsForAnApprovedIntake(t *testing.T) {
	s, repo := requestStore(t)
	id, err := s.CreateRequest(TaskInput{RepoID: repo.ID, Title: "Add example", Description: "A small local change"})
	if err != nil {
		t.Fatal(err)
	}
	var state, output string
	if err := s.DB.QueryRow(`SELECT t.state, v.output FROM tasks t JOIN stage_versions v ON v.task_id=t.id WHERE t.id=?`, id).Scan(&state, &output); err != nil || state != "sized" {
		t.Fatalf("state=%q output=%q err=%v", state, output, err)
	}
	if _, err := s.ClaimRequest(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unapproved intake ran: %v", err)
	}
	if _, err := s.DB.Exec(`UPDATE stage_versions SET approved_at='now' WHERE task_id=?`, id); err != nil {
		t.Fatal(err)
	}
	claim, err := s.ClaimRequest()
	if err != nil || claim.TaskID != id || claim.Stage != "design" || claim.IntakeVersion != 1 {
		t.Fatalf("claim=%+v err=%v", claim, err)
	}
	if _, err := s.ClaimRequest(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("duplicate claim: %v", err)
	}
}

func TestRequestFailureRollsBackCreation(t *testing.T) {
	s, repo := requestStore(t)
	if _, err := s.DB.Exec(`CREATE TRIGGER fail_request BEFORE INSERT ON task_requests BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRequest(TaskInput{RepoID: repo.ID, Title: "Example"}); err == nil {
		t.Fatal("expected creation failure")
	}
	var count int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM tasks`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("partial task count=%d err=%v", count, err)
	}
}

func TestRepositoryOptInAndExecutionRecovery(t *testing.T) {
	s, repo := requestStore(t)
	repo.LocalRuns = false
	if _, err := s.SaveRepository(repo); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRequest(TaskInput{RepoID: repo.ID, Title: "Example"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("disabled repository: %v", err)
	}
	repo.LocalRuns = true
	if _, err := s.SaveRepository(repo); err != nil {
		t.Fatal(err)
	}
	id, err := s.CreateRequest(TaskInput{RepoID: repo.ID, Title: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE task_requests SET status='running' WHERE task_id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveRepository(repo); !errors.Is(err, ErrConflict) {
		t.Fatalf("repository changed during execution: %v", err)
	}
	if err := s.RecoverRequests(); err != nil {
		t.Fatal(err)
	}
	execution, err := s.Execution(id)
	if err != nil || execution.Status != "interrupted" || execution.Error == "" {
		t.Fatalf("execution=%+v err=%v", execution, err)
	}
}

func TestReopenCodeOnlyReopensAReviewedTask(t *testing.T) {
	s, repo := requestStore(t)
	id, err := s.CreateRequest(TaskInput{RepoID: repo.ID, Title: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	state := func() string {
		var v string
		if err := s.DB.QueryRow(`SELECT state FROM tasks WHERE id=?`, id).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := state()
	if err := s.ReopenCode(id); err != nil || state() != before {
		t.Fatalf("reopened a task that was not reviewing: %s %v", state(), err)
	}
	if _, err := s.DB.Exec(`UPDATE tasks SET state='reviewing' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if err := s.ReopenCode(id); err != nil || state() != "planned" {
		t.Fatalf("state=%s err=%v", state(), err)
	}
}
