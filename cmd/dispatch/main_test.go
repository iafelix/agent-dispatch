package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/store"
)

func TestStatusPrintsCounts(t *testing.T) {
	var out bytes.Buffer
	db := filepath.Join(t.TempDir(), "d.db")
	if err := run([]string{"status", "--db", db}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "tasks: 0") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestBackupCommand(t *testing.T) {
	var out bytes.Buffer
	dir := t.TempDir()
	db := filepath.Join(dir, "d.db")
	dest := filepath.Join(dir, "b.db")
	if err := run([]string{"backup", "--db", db, dest}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), dest) {
		t.Fatalf("output = %q", out.String())
	}
}

func TestUnknownCommand(t *testing.T) {
	if err := run([]string{"bogus"}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error")
	}
	if err := run(nil, &bytes.Buffer{}); err == nil {
		t.Fatal("expected usage error")
	}
}

func TestBackupNeedsDestination(t *testing.T) {
	if err := run([]string{"backup", "--db", filepath.Join(t.TempDir(), "d.db")}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestStatusListsStates(t *testing.T) {
	db := filepath.Join(t.TempDir(), "d.db")
	s, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO repos(id, name) VALUES('r1','example-org/example-repo')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pipeline.New(s.DB).CreateTask("r1", "Add example feature"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	var out bytes.Buffer
	if err := run([]string{"status", "--db", db}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "tasks: 1") || !strings.Contains(out.String(), "new: 1") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestBadDatabasePath(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "missing", "d.db")
	if err := run([]string{"status", "--db", bad}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error")
	}
	if err := run([]string{"backup", "--db", bad, "x.db"}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error")
	}
}
