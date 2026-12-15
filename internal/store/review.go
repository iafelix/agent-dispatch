package store

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// CodeSnapshot binds immutable review evidence to the code output the user approved.
type CodeSnapshot struct {
	TaskID        string
	CodeVersion   int
	IntakeVersion int
	DesignVersion int
	AuthorModels  []string
	Patch         string
	VerifyOutput  string
}

// SaveCodeSnapshot never replaces evidence for an existing code version.
func (s *Store) SaveCodeSnapshot(c CodeSnapshot) error {
	models, _ := json.Marshal(c.AuthorModels)
	_, err := s.DB.Exec(`INSERT INTO code_snapshots(task_id,code_version,intake_version,design_version,author_models,patch,verify_output) VALUES(?,?,?,?,?,?,?)`,
		c.TaskID, c.CodeVersion, c.IntakeVersion, c.DesignVersion, string(models), c.Patch, c.VerifyOutput)
	return err
}

// CodeSnapshot returns evidence produced by Go, not fields edited in a gate.
func (s *Store) CodeSnapshot(id string, version int) (CodeSnapshot, error) {
	c := CodeSnapshot{TaskID: id, CodeVersion: version}
	var models string
	err := s.DB.QueryRow(`SELECT intake_version,design_version,author_models,patch,verify_output FROM code_snapshots WHERE task_id=? AND code_version=?`, id, version).
		Scan(&c.IntakeVersion, &c.DesignVersion, &models, &c.Patch, &c.VerifyOutput)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	err = json.Unmarshal([]byte(models), &c.AuthorModels)
	return c, err
}
