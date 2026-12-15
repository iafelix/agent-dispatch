package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

var (
	ErrNotFound     = errors.New("not found")
	ErrConflict     = errors.New("execution changed concurrently")
	ErrInvalidInput = errors.New("invalid local task input")
)

// Repository is an explicit opt-in for local work, not permission for tracker writes.
type Repository struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Path        string       `json:"path"`
	Base        string       `json:"base"`
	Model       string       `json:"model"`
	ReviewModel string       `json:"review_model"`
	Roles       RoleSettings `json:"roles"`
	Verify      []string     `json:"verify"`
	LocalRuns   bool         `json:"local_runs"`
	// Publish lets Go push task branches and open pull requests after approval; it is off by default.
	Publish bool `json:"publish"`
}

// TaskInput is previewed by the user before it is persisted as intake output.
type TaskInput struct {
	RepoID      string `json:"repo_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Model       string `json:"model"`
	DesignModel string `json:"design_model,omitempty"`
	CodeModel   string `json:"code_model,omitempty"`
	ReviewModel string `json:"review_model"`
}

// Execution exposes local execution status without exposing executable paths.
type Execution struct {
	Status string `json:"status"`
	Stage  string `json:"stage"`
	Error  string `json:"error"`
}

// Claim pins the versions a local stage is allowed to consume.
type Claim struct {
	TaskID         string
	RepoID         string
	Stage          string
	IntakeVersion  int
	DesignVersion  int
	CodeVersion    int
	ReviewRequired bool
}

// SaveRepository creates or updates a registration, but never during an active run.
func (s *Store) SaveRepository(repo Repository) (Repository, error) {
	if strings.TrimSpace(repo.Name) == "" || repo.Path == "" || repo.Base == "" || len(repo.Verify) == 0 {
		return Repository{}, ErrInvalidInput
	}
	repo = normalizeRepositoryRoles(repo)
	if err := validateRoleSettings(repo.Roles); err != nil {
		return Repository{}, err
	}
	repo.Model = repo.Roles.Code.Model
	repo.ReviewModel = repo.Roles.Review.Model
	body, _ := json.Marshal(repo)
	err := s.DB.QueryRow(
		`INSERT INTO repos(id,name,config)
		 SELECT COALESCE(NULLIF(?,''),lower(hex(randomblob(8)))),?,?
		 WHERE NOT EXISTS (SELECT 1 FROM repos WHERE name=? AND id<>?)
		 ON CONFLICT(id) DO UPDATE SET name=excluded.name,config=excluded.config
		 WHERE NOT EXISTS (SELECT 1 FROM tasks t JOIN task_requests r ON r.task_id=t.id WHERE t.repo_id=repos.id AND r.status='running')
		 RETURNING id`, repo.ID, repo.Name, string(body), repo.Name, repo.ID).Scan(&repo.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return Repository{}, ErrConflict
	}
	return repo, err
}

// Repositories lists only explicit local registrations, never legacy CLI entries.
func (s *Store) Repositories() ([]Repository, error) {
	return s.repositories(`SELECT id,name,config FROM repos WHERE json_extract(config,'$.path') IS NOT NULL ORDER BY name`)
}

func (s *Store) repositories(query string, args ...any) ([]Repository, error) {
	return Collect(s.DB, func(row *sql.Rows) (Repository, error) {
		var repo Repository
		var id, name, body string
		if err := row.Scan(&id, &name, &body); err != nil {
			return repo, err
		}
		err := json.Unmarshal([]byte(body), &repo)
		repo.ID, repo.Name = id, name
		repo = normalizeRepositoryRoles(repo)
		return repo, err
	}, query, args...)
}

// Repository returns one explicit local registration.
func (s *Store) Repository(id string) (Repository, error) {
	repos, err := s.repositories(`SELECT id,name,config FROM repos WHERE id=? AND json_extract(config,'$.path') IS NOT NULL`, id)
	if err != nil {
		return Repository{}, err
	}
	if len(repos) == 0 {
		return Repository{}, ErrNotFound
	}
	return repos[0], nil
}

// CreateRequest stores the task, initial approval gate, and execution cursor atomically.
func (s *Store) CreateRequest(input TaskInput) (string, error) {
	repo, err := s.Repository(input.RepoID)
	if err != nil {
		return "", err
	}
	if !repo.LocalRuns || strings.TrimSpace(input.Title) == "" {
		return "", ErrInvalidInput
	}
	body, _ := json.Marshal(input)
	tx, err := s.DB.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var id string
	if err := tx.QueryRow(`INSERT INTO tasks(id,repo_id,title,state) VALUES(lower(hex(randomblob(8))),?,?,'sized') RETURNING id`, input.RepoID, input.Title).Scan(&id); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`INSERT INTO stage_versions(task_id,stage,version,actor,output) VALUES(?,'intake',1,'user',?)`, id, string(body)); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`INSERT INTO task_requests(task_id,review_required) VALUES(?,?)`, id, strings.TrimSpace(input.ReviewModel) != ""); err != nil {
		return "", err
	}
	return id, tx.Commit()
}

// ClaimRequest releases the database lock before any agent, Git, or verification command runs.
func (s *Store) ClaimRequest() (Claim, error) {
	var claim Claim
	err := s.DB.QueryRow(`
		WITH ready AS (
		 SELECT r.task_id,
		   CASE WHEN r.status='done' THEN 'code' WHEN r.next_stage='code' AND (d.stale=1 OR d.changes_comment IS NOT NULL OR r.intake_version<>i.version) THEN 'design' ELSE r.next_stage END AS stage,
		   i.version AS intake, COALESCE(d.version,0) AS design, COALESCE(c.version,0) AS code
		 FROM task_requests r JOIN tasks t ON t.id=r.task_id JOIN repos p ON p.id=t.repo_id
		 JOIN stage_versions i ON i.task_id=t.id AND i.stage='intake' AND i.version=(SELECT MAX(version) FROM stage_versions WHERE task_id=t.id AND stage='intake')
		 LEFT JOIN stage_versions d ON d.task_id=t.id AND d.stage='design' AND d.version=(SELECT MAX(version) FROM stage_versions WHERE task_id=t.id AND stage='design')
		 LEFT JOIN stage_versions c ON c.task_id=t.id AND c.stage='code' AND c.version=(SELECT MAX(version) FROM stage_versions WHERE task_id=t.id AND stage='code')
		 LEFT JOIN stage_versions v ON v.task_id=t.id AND v.stage='review' AND v.version=(SELECT MAX(version) FROM stage_versions WHERE task_id=t.id AND stage='review')
		 WHERE t.state NOT IN ('blocked','failed','interrupted')
		   AND json_extract(p.config,'$.local_runs')=1
		   AND i.approved_at IS NOT NULL AND i.stale=0 AND i.rejected_at IS NULL AND i.changes_comment IS NULL
		   AND ((r.status='waiting' AND ((r.next_stage IN ('design','code') AND
		        (r.next_stage='design' OR d.stale=1 OR d.changes_comment IS NOT NULL OR r.intake_version<>i.version
		        OR (d.approved_at IS NOT NULL AND d.rejected_at IS NULL)))
		     OR (r.next_stage='review' AND r.intake_version=i.version AND r.design_version=d.version
		        AND d.approved_at IS NOT NULL AND d.stale=0 AND d.rejected_at IS NULL AND d.changes_comment IS NULL
		        AND c.approved_at IS NOT NULL AND c.stale=0 AND c.rejected_at IS NULL AND c.changes_comment IS NULL)))
		     OR (r.status='done' AND r.next_stage='review' AND r.review_required=1
		        AND r.intake_version=i.version AND r.design_version=d.version
		        AND d.approved_at IS NOT NULL AND d.stale=0 AND d.rejected_at IS NULL AND d.changes_comment IS NULL
		        AND c.approved_at IS NOT NULL AND c.stale=0 AND c.rejected_at IS NULL AND c.changes_comment IS NULL
		        AND v.actor='tyr' AND v.changes_comment IS NOT NULL AND v.stale=0 AND v.rejected_at IS NULL))
		 ORDER BY t.created_at,t.id LIMIT 1
		)
		UPDATE task_requests SET status='running',error='',
		 next_stage=(SELECT stage FROM ready),intake_version=(SELECT intake FROM ready),design_version=(SELECT design FROM ready),code_version=(SELECT code FROM ready)
		WHERE task_id=(SELECT task_id FROM ready) AND status IN ('waiting','done')
		RETURNING task_id,(SELECT repo_id FROM tasks WHERE id=task_requests.task_id),next_stage,intake_version,design_version,code_version,review_required`).Scan(&claim.TaskID, &claim.RepoID, &claim.Stage, &claim.IntakeVersion, &claim.DesignVersion, &claim.CodeVersion, &claim.ReviewRequired)
	if errors.Is(err, sql.ErrNoRows) {
		return Claim{}, ErrNotFound
	}
	return claim, err
}

// ReopenCode returns a reviewed task to the planned state so a fix run can start from it.
func (s *Store) ReopenCode(id string) error {
	_, err := s.DB.Exec(`UPDATE tasks SET state='planned' WHERE id=? AND state='reviewing'`, id)
	return err
}

// FinishRequest records completion or a visible failure after the subprocess has ended.
func (s *Store) FinishRequest(id, stage, status, message string) error {
	_, err := s.DB.Exec(`UPDATE task_requests SET next_stage=?,status=?,error=? WHERE task_id=?`, stage, status, message, id)
	return err
}

// Execution returns a UI task's execution cursor, or ErrNotFound for legacy tasks.
func (s *Store) Execution(id string) (Execution, error) {
	var result Execution
	err := s.DB.QueryRow(`SELECT status,next_stage,error FROM task_requests WHERE task_id=?`, id).Scan(&result.Status, &result.Stage, &result.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return result, ErrNotFound
	}
	return result, err
}

// RecoverRequests preserves worktrees and requires a deliberate retry after a stopped run.
func (s *Store) RecoverRequests() error {
	if _, err := s.DB.Exec(`UPDATE publications SET status='failed',error='Server stopped while publishing; publishing again adopts any pull request that was already created.' WHERE status='running'`); err != nil {
		return err
	}
	_, err := s.DB.Exec(`UPDATE task_requests SET status='interrupted',error='Server stopped during execution; review the worktree before retrying.' WHERE status='running'`)
	return err
}

// RetryRequest never retries a live or successful stage.
func (s *Store) RetryRequest(id string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var task string
	if err := tx.QueryRow(`UPDATE task_requests SET status='waiting',error='' WHERE task_id=? AND status IN ('failed','interrupted') RETURNING task_id`, id).Scan(&task); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		return err
	}
	if _, err := tx.Exec(`UPDATE tasks SET state=CASE (SELECT next_stage FROM task_requests WHERE task_id=?) WHEN 'design' THEN 'sized' WHEN 'review' THEN 'reviewing' ELSE 'planned' END WHERE id=?`, id, id); err != nil {
		return err
	}
	return tx.Commit()
}
