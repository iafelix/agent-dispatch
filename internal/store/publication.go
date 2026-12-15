package store

import (
	"database/sql"
	"errors"
)

// Publication is the pull request a task produced, or the attempt to create it.
type Publication struct {
	TaskID      string `json:"task_id"`
	CodeVersion int    `json:"code_version"`
	Branch      string `json:"branch"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	URL         string `json:"url,omitempty"`
	Error       string `json:"error,omitempty"`
}

// TaskMeta is what publishing needs to know about a local task.
type TaskMeta struct {
	RepoID         string
	Title          string
	ReviewRequired bool
	Running        bool
}

// TaskMeta returns ErrNotFound for legacy tasks that have no execution cursor.
func (s *Store) TaskMeta(id string) (TaskMeta, error) {
	var m TaskMeta
	err := s.DB.QueryRow(`SELECT t.repo_id,t.title,r.review_required,r.status='running' FROM tasks t JOIN task_requests r ON r.task_id=t.id WHERE t.id=?`, id).
		Scan(&m.RepoID, &m.Title, &m.ReviewRequired, &m.Running)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	return m, err
}

// Publication returns ErrNotFound until a publish was attempted.
func (s *Store) Publication(id string) (Publication, error) {
	var p Publication
	err := s.DB.QueryRow(`SELECT task_id,code_version,branch,title,status,url,error FROM publications WHERE task_id=?`, id).
		Scan(&p.TaskID, &p.CodeVersion, &p.Branch, &p.Title, &p.Status, &p.URL, &p.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// BeginPublication claims the one publication a task may have, or retakes a failed one. The
// extra writes run in the same transaction, so the outbox entry commits with the claim.
func (s *Store) BeginPublication(p Publication, alongside func(*sql.Tx) error) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO publications(task_id,code_version,branch,title,status) VALUES(?,?,?,?,'running')
		ON CONFLICT(task_id) DO UPDATE SET code_version=excluded.code_version,branch=excluded.branch,title=excluded.title,status='running',error=''
		WHERE publications.status='failed'`, p.TaskID, p.CodeVersion, p.Branch, p.Title)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrConflict
	}
	if err := alongside(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// FinishPublication records the pull request URL, or a visible failure when message is not empty.
func (s *Store) FinishPublication(id, url, message string) error {
	status := "done"
	if message != "" {
		status = "failed"
	}
	_, err := s.DB.Exec(`UPDATE publications SET status=?,url=?,error=? WHERE task_id=? AND status='running'`, status, url, message, id)
	return err
}
