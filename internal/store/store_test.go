package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenAppliesMigrationsOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	for i := 0; i < 2; i++ {
		s, err := Open(path)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		var n int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 4 {
			t.Fatalf("applied migrations = %d, want 4", n)
		}
		s.Close()
	}
}

func TestOpenEnablesWALAndForeignKeys(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var mode string
	s.DB.QueryRow(`PRAGMA journal_mode`).Scan(&mode)
	if mode != "wal" {
		t.Fatalf("journal_mode = %q", mode)
	}
	var fk int
	s.DB.QueryRow(`PRAGMA foreign_keys`).Scan(&fk)
	if fk != 1 {
		t.Fatal("foreign keys are off")
	}
}

func TestOpenInvalidPath(t *testing.T) {
	if _, err := Open(filepath.Join(t.TempDir(), "missing", "d.db")); err == nil {
		t.Fatal("expected error")
	}
}

func TestBackupCopiesData(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`INSERT INTO repos(id, name) VALUES('r1','example-org/example-repo')`); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "backup.db")
	if err := s.Backup(dest); err != nil {
		t.Fatal(err)
	}
	b, err := Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var name string
	if err := b.DB.QueryRow(`SELECT name FROM repos WHERE id='r1'`).Scan(&name); err != nil || name == "" {
		t.Fatalf("backup missing data: %v", err)
	}
}

func TestBackupRejectsExistingFile(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(filepath.Join(dir, "d.db"))
	defer s.Close()
	if err := s.Backup(filepath.Join(dir, "d.db")); err == nil {
		t.Fatal("expected error when destination exists")
	}
}

func TestOpenRefusesADatabaseWithAConflictingSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "foreign.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE repos (other TEXT)`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "migration") {
		t.Fatalf("err = %v", err)
	}
}

func TestFailedMigrationLeavesNothingApplied(t *testing.T) {
	path := filepath.Join(t.TempDir(), "foreign.db")
	raw, _ := sql.Open("sqlite", path)
	raw.Exec(`CREATE TABLE repos (other TEXT)`)
	raw.Close()
	Open(path)
	raw, _ = sql.Open("sqlite", path)
	defer raw.Close()
	var n int
	if err := raw.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("applied = %d, err = %v", n, err)
	}
}
