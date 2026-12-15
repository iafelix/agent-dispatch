package store

import (
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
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
		if n != 8 {
			t.Fatalf("applied migrations = %d, want 8", n)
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

func closedStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestOpenReportsAnUnknownDriver(t *testing.T) {
	old := driverName
	driverName = "no-such-driver"
	t.Cleanup(func() { driverName = old })
	if _, err := Open(filepath.Join(t.TempDir(), "d.db")); err == nil {
		t.Fatal("expected error")
	}
}

func TestMigrateAndApplyReportDatabaseFailure(t *testing.T) {
	s := closedStore(t)
	if err := s.migrate(); err == nil {
		t.Error("migrate on a closed database must fail")
	}
	if err := s.apply(1, "0001_init.sql"); err == nil {
		t.Error("apply on a closed database must fail")
	}
}

func TestApplyReportsAMissingBookkeepingTable(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`DROP TABLE schema_migrations`); err != nil {
		t.Fatal(err)
	}
	if err := s.apply(99, "0001_init.sql"); err == nil {
		t.Fatal("expected error")
	}
}

func TestApplyReportsAFailureRecordingTheVersion(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	withMigrations(t, fstest.MapFS{"migrations/0099_noop.sql": {Data: []byte("SELECT 1")}})
	if _, err := s.DB.Exec(`CREATE TRIGGER refuse BEFORE INSERT ON schema_migrations BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.apply(99, "0099_noop.sql"); err == nil || !strings.Contains(err.Error(), "injected") {
		t.Fatalf("err = %v", err)
	}
}

type brokenFS struct{}

func (brokenFS) Open(string) (fs.File, error) { return nil, errors.New("unreadable") }

func withMigrations(t *testing.T, m fs.FS) {
	t.Helper()
	old := migrationFS
	migrationFS = m
	t.Cleanup(func() { migrationFS = old })
}

func TestOpenReportsUnreadableMigrations(t *testing.T) {
	withMigrations(t, brokenFS{})
	if _, err := Open(filepath.Join(t.TempDir(), "d.db")); err == nil {
		t.Fatal("expected error")
	}
}

func TestOpenRefusesAMigrationNamedWithoutANumber(t *testing.T) {
	withMigrations(t, fstest.MapFS{"migrations/init.sql": {Data: []byte("SELECT 1")}})
	if _, err := Open(filepath.Join(t.TempDir(), "d.db")); err == nil || !strings.Contains(err.Error(), "must start with a number") {
		t.Fatalf("err = %v", err)
	}
}

func TestOpenReportsAMigrationThatCannotBeRead(t *testing.T) {
	// A directory named like a migration lists fine but cannot be read as a file.
	withMigrations(t, fstest.MapFS{"migrations/0001_dir.sql/x": {Data: []byte("SELECT 1")}})
	if _, err := Open(filepath.Join(t.TempDir(), "d.db")); err == nil {
		t.Fatal("expected error")
	}
}

func TestBackupReportsAFailedCopy(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Backup(filepath.Join(t.TempDir(), "no-such-dir", "b.db")); err == nil {
		t.Fatal("expected error")
	}
}

func TestCollectReadsEveryRowAndReportsFailures(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.DB.Exec(`INSERT INTO repos(id, name) VALUES ('a','one'), ('b','two')`)
	name := func(r *sql.Rows) (string, error) {
		var n string
		return n, r.Scan(&n)
	}
	got, err := Collect(s.DB, name, `SELECT name FROM repos ORDER BY id`)
	if err != nil || strings.Join(got, ",") != "one,two" {
		t.Fatalf("got = %v, err = %v", got, err)
	}
	if _, err := Collect(s.DB, name, `SELECT name FROM no_such_table`); err == nil {
		t.Error("a failing query must be reported")
	}
	boom := errors.New("scan failed")
	if _, err := Collect(s.DB, func(*sql.Rows) (string, error) { return "", boom }, `SELECT name FROM repos`); !errors.Is(err, boom) {
		t.Errorf("a failing scan must be reported: %v", err)
	}
}
