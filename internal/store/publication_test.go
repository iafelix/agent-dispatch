package store

import (
	"database/sql"
	"errors"
	"testing"
)

func TestTaskMetaAndPublicationAreMissingUntilUsed(t *testing.T) {
	s, repo := requestStore(t)
	if _, err := s.TaskMeta("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("meta err = %v", err)
	}
	id, err := s.CreateRequest(TaskInput{RepoID: repo.ID, Title: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	meta, err := s.TaskMeta(id)
	if err != nil || meta.RepoID != repo.ID || meta.Title != "Example" || meta.Running {
		t.Fatalf("meta = %+v %v", meta, err)
	}
	if _, err := s.Publication(id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("publication err = %v", err)
	}
}

func TestPublicationIsClaimedOnceAndRetakenOnlyAfterAFailure(t *testing.T) {
	s, repo := requestStore(t)
	id, err := s.CreateRequest(TaskInput{RepoID: repo.ID, Title: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	claim := Publication{TaskID: id, CodeVersion: 1, Branch: "task/" + id, Title: "Example"}
	noop := func(*sql.Tx) error { return nil }
	if err := s.BeginPublication(claim, noop); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginPublication(claim, noop); !errors.Is(err, ErrConflict) {
		t.Fatalf("second claim = %v", err)
	}
	if err := s.FinishPublication(id, "", "push failed"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Publication(id); got.Status != "failed" || got.Error != "push failed" {
		t.Fatalf("failed = %+v", got)
	}
	if err := s.BeginPublication(claim, noop); err != nil {
		t.Fatalf("retry = %v", err)
	}
	if got, _ := s.Publication(id); got.Status != "running" || got.Error != "" {
		t.Fatalf("retaken = %+v", got)
	}
	if err := s.FinishPublication(id, "https://example.com/pull/1", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Publication(id); got.Status != "done" || got.URL != "https://example.com/pull/1" {
		t.Fatalf("done = %+v", got)
	}
	if err := s.BeginPublication(claim, noop); !errors.Is(err, ErrConflict) {
		t.Fatalf("claim after done = %v", err)
	}
}

func TestPublicationClaimRollsBackWhenTheCompanionWriteFails(t *testing.T) {
	s, repo := requestStore(t)
	id, err := s.CreateRequest(TaskInput{RepoID: repo.ID, Title: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	if err := s.BeginPublication(Publication{TaskID: id}, func(*sql.Tx) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.Publication(id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("claim survived: %v", err)
	}
}

func TestPublicationWritesFailLoudlyWhenTheDatabaseFails(t *testing.T) {
	s, _ := requestStore(t)
	if _, err := s.DB.Exec(`DROP TABLE publications`); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginPublication(Publication{TaskID: "x"}, func(*sql.Tx) error { return nil }); err == nil {
		t.Fatal("claim succeeded without a table")
	}
	if err := s.FinishPublication("x", "", ""); err == nil {
		t.Fatal("finish succeeded without a table")
	}
	s.DB.Close()
	if err := s.BeginPublication(Publication{TaskID: "x"}, func(*sql.Tx) error { return nil }); err == nil {
		t.Fatal("claim succeeded on a closed database")
	}
}

func TestRecoveryFailsInterruptedPublications(t *testing.T) {
	s, repo := requestStore(t)
	id, err := s.CreateRequest(TaskInput{RepoID: repo.ID, Title: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BeginPublication(Publication{TaskID: id, CodeVersion: 1, Branch: "task/" + id, Title: "Example"}, func(*sql.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.RecoverRequests(); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Publication(id); got.Status != "failed" || got.Error == "" {
		t.Fatalf("recovered = %+v", got)
	}
}

func TestRecoveryFailsLoudlyWhenTheDatabaseFails(t *testing.T) {
	s, _ := requestStore(t)
	if _, err := s.DB.Exec(`DROP TABLE publications`); err != nil {
		t.Fatal(err)
	}
	if err := s.RecoverRequests(); err == nil {
		t.Fatal("recovery ignored a missing table")
	}
}
