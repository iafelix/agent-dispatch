package store

import (
	"errors"
	"io/fs"
	"testing"
	"testing/fstest"
)

func TestReviewMigrationPreservesLegacyRequestsAndEvents(t *testing.T) {
	current := migrationFS
	t.Cleanup(func() { migrationFS = current })
	legacy := fstest.MapFS{}
	names, err := fs.Glob(embeddedMigrations, "migrations/000[1-7]_*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		body, err := fs.ReadFile(embeddedMigrations, name)
		if err != nil {
			t.Fatal(err)
		}
		legacy[name] = &fstest.MapFile{Data: body}
	}
	migrationFS = legacy
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.DB.SetMaxOpenConns(1)
	if _, err := s.DB.Exec(`
		INSERT INTO repos(id,name) VALUES('example','example');
		INSERT INTO tasks(id,repo_id,title,state) VALUES('task','example','Example','failed');
		INSERT INTO task_requests(task_id,next_stage,status,error,intake_version,design_version)
		VALUES('task','code','failed','prior failure',2,3)`); err != nil {
		t.Fatal(err)
	}
	migrationFS = current
	if err := s.migrate(); err != nil {
		t.Fatal(err)
	}
	execution, err := s.Execution("task")
	if err != nil || execution.Stage != "code" || execution.Status != "failed" || execution.Error != "prior failure" {
		t.Fatalf("legacy execution changed: %+v %v", execution, err)
	}
	var intake, design, code, required int
	if err := s.DB.QueryRow(`SELECT intake_version,design_version,code_version,review_required FROM task_requests WHERE task_id='task'`).Scan(&intake, &design, &code, &required); err != nil || intake != 2 || design != 3 || code != 0 || required != 0 {
		t.Fatalf("legacy pins changed: %d %d %d %d %v", intake, design, code, required, err)
	}
	if err := s.RetryRequest("task"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM events WHERE kind='task.execution' AND task_id='task' AND ref='waiting'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("migration lost execution notifications: %d %v", count, err)
	}
}

func TestNewReviewRequestsKeepTheRequirementOutsideEditableIntake(t *testing.T) {
	s, repo := requestStore(t)
	id, err := s.CreateRequest(TaskInput{RepoID: repo.ID, Title: "Example", ReviewModel: "review-model"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE stage_versions SET approved_at='now' WHERE task_id=?`, id); err != nil {
		t.Fatal(err)
	}
	claim, err := s.ClaimRequest()
	if err != nil || !claim.ReviewRequired {
		t.Fatalf("review requirement not persisted: %+v %v", claim, err)
	}
}

func TestCodeSnapshotIsImmutableAndBoundToOneVersion(t *testing.T) {
	s, repo := requestStore(t)
	id, err := s.CreateRequest(TaskInput{RepoID: repo.ID, Title: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := CodeSnapshot{TaskID: id, CodeVersion: 1, IntakeVersion: 2, DesignVersion: 3,
		AuthorModels: []string{"author-model"}, Patch: "+example", VerifyOutput: "tests passed"}
	if err := s.SaveCodeSnapshot(snapshot); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveCodeSnapshot(snapshot); err == nil {
		t.Fatal("snapshot evidence was replaced")
	}
	got, err := s.CodeSnapshot(id, 1)
	if err != nil || got.Patch != snapshot.Patch || got.VerifyOutput != snapshot.VerifyOutput || got.IntakeVersion != 2 || got.DesignVersion != 3 || len(got.AuthorModels) != 1 {
		t.Fatalf("snapshot: %+v %v", got, err)
	}
	if _, err := s.CodeSnapshot(id, 2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unbound code version: %v", err)
	}
	if _, err := s.DB.Exec(`UPDATE code_snapshots SET author_models='{'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CodeSnapshot(id, 1); err == nil {
		t.Fatal("corrupt model evidence accepted")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CodeSnapshot(id, 1); err == nil {
		t.Fatal("closed evidence store")
	}
}

func TestReviewClaimRequiresAllFreshApprovedVersions(t *testing.T) {
	for _, change := range []string{
		"", `UPDATE stage_versions SET approved_at=NULL WHERE stage='code'`,
		`UPDATE stage_versions SET stale=1 WHERE stage='code'`,
		`UPDATE stage_versions SET rejected_at='now' WHERE stage='code'`,
		`UPDATE stage_versions SET changes_comment='revise' WHERE stage='code'`,
		`UPDATE stage_versions SET approved_at=NULL WHERE stage='design'`,
		`UPDATE stage_versions SET stale=1 WHERE stage='design'`,
		`UPDATE stage_versions SET changes_comment='revise' WHERE stage='design'`,
		`UPDATE stage_versions SET stale=1 WHERE stage='intake'`,
		`UPDATE task_requests SET design_version=2`,
		`UPDATE task_requests SET intake_version=2`,
		`UPDATE repos SET config=json_set(config,'$.local_runs',json('false'))`,
	} {
		t.Run(change, func(t *testing.T) {
			s, repo := requestStore(t)
			id, err := s.CreateRequest(TaskInput{RepoID: repo.ID, Title: "Example"})
			if err != nil {
				t.Fatal(err)
			}
			for _, stage := range []string{"design", "code"} {
				if _, err := s.DB.Exec(`INSERT INTO stage_versions(task_id,stage,version,output) VALUES(?,?,1,'{}')`, id, stage); err != nil {
					t.Fatal(err)
				}
			}
			for _, query := range []string{
				`UPDATE stage_versions SET approved_at='now'`,
				`UPDATE task_requests SET next_stage='review',intake_version=1,design_version=1`,
				`UPDATE tasks SET state='reviewing'`,
			} {
				if _, err := s.DB.Exec(query); err != nil {
					t.Fatal(err)
				}
			}
			if change != "" {
				if _, err := s.DB.Exec(change); err != nil {
					t.Fatal(err)
				}
			}
			claim, err := s.ClaimRequest()
			if change != "" {
				if !errors.Is(err, ErrNotFound) {
					t.Fatalf("unapproved or stale review ran: %+v %v", claim, err)
				}
				return
			}
			if err != nil || claim.Stage != "review" || claim.IntakeVersion != 1 || claim.DesignVersion != 1 || claim.CodeVersion != 1 {
				t.Fatalf("unpinned review: %+v %v", claim, err)
			}
			if err := s.RecoverRequests(); err != nil {
				t.Fatal(err)
			}
			if err := s.RetryRequest(id); err != nil {
				t.Fatal(err)
			}
			var state string
			if err := s.DB.QueryRow(`SELECT state FROM tasks WHERE id=?`, id).Scan(&state); err != nil || state != "reviewing" {
				t.Fatalf("review retry lost stage: %s %v", state, err)
			}
		})
	}
}
