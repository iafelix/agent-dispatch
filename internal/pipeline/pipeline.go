// Package pipeline holds the task state machine, stage versions and approvals.
package pipeline

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iafelix/agent-dispatch/internal/store"
)

// State is a task lifecycle state.
type State string

// Task lifecycle states.
const (
	StateNew         State = "new"
	StateSized       State = "sized"
	StatePlanned     State = "planned"
	StateDesigned    State = "designed"
	StateRunning     State = "running"
	StateReviewing   State = "reviewing"
	StateMerged      State = "merged"
	StateCleaned     State = "cleaned"
	StateBlocked     State = "blocked"
	StateInterrupted State = "interrupted"
	StateFailed      State = "failed"
)

// Stage is a pipeline stage whose output is versioned.
type Stage string

// Pipeline stages, in order.
const (
	StageIntake Stage = "intake"
	StageDesign Stage = "design"
	StageCode   Stage = "code"
	StageReview Stage = "review"
)

// Actors identify who produced a stage output.
const (
	ActorUser   = "user"
	ActorMimir  = "mimir"
	ActorCoder  = "coder"
	ActorSystem = "system"
	ActorTyr    = "tyr"
)

var stageOrder = []Stage{StageIntake, StageDesign, StageCode, StageReview}

// Errors returned by pipeline operations.
var (
	ErrIllegalTransition = errors.New("illegal transition")
	ErrConflict          = errors.New("state or version changed concurrently")
	ErrNotApproved       = errors.New("stage output is not approved")
	ErrStale             = errors.New("stage output is stale")
	ErrResolved          = errors.New("stage output was already rejected or sent back")
	ErrRevisionCap       = errors.New("automatic revisions are capped; edit the output by hand")
	ErrInvalidInput      = errors.New("invalid input")
	ErrNotFound          = errors.New("not found")
	ErrExecuting         = errors.New("a task stage is executing")
)

// MaxRevisions is how many times changes can be requested on one stage before the user must edit by hand.
const MaxRevisions = 3

var forward = map[State][]State{
	StateNew:         {StateSized},
	StateSized:       {StatePlanned},
	StatePlanned:     {StateDesigned},
	StateDesigned:    {StateRunning},
	StateRunning:     {StateReviewing},
	StateReviewing:   {StateMerged},
	StateMerged:      {StateCleaned},
	StateInterrupted: {StateRunning},
	StateBlocked:     {StateSized, StatePlanned, StateDesigned, StateRunning},
	StateFailed:      {StateRunning},
}

var sideStates = []State{StateBlocked, StateInterrupted, StateFailed}

// gate names the stage that must have an approved output before a transition.
var gate = map[[2]State]Stage{
	{StateSized, StatePlanned}:    StageIntake,
	{StatePlanned, StateDesigned}: StageDesign,
	{StateReviewing, StateMerged}: StageReview,
}

// Pipeline operates on the store database.
type Pipeline struct{ db *sql.DB }

// New returns a Pipeline over db.
func New(db *sql.DB) *Pipeline { return &Pipeline{db: db} }

func allowed(from, to State) bool {
	for _, s := range forward[from] {
		if s == to {
			return true
		}
	}
	if from == StateMerged || from == StateCleaned {
		return false
	}
	for _, s := range sideStates {
		if s == to {
			return true
		}
	}
	return false
}

// CreateTask registers a task for a registered repository.
func (p *Pipeline) CreateTask(repoID, title string) (string, error) {
	var id string
	err := p.db.QueryRow(
		`INSERT INTO tasks(id, repo_id, title) SELECT lower(hex(randomblob(8))), id, ? FROM repos WHERE id = ? RETURNING id`,
		title, repoID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("repository %q is not registered", repoID)
	}
	return id, err
}

// State returns the current state of a task.
func (p *Pipeline) State(taskID string) (State, error) {
	var s State
	err := p.db.QueryRow(`SELECT state FROM tasks WHERE id = ?`, taskID).Scan(&s)
	return s, err
}

// Advance moves a task from one state to another. It fails with ErrConflict
// if the task is no longer in from, so concurrent actions never race.
func (p *Pipeline) Advance(taskID string, from, to State) error {
	if !allowed(from, to) {
		return fmt.Errorf("%w: %s -> %s", ErrIllegalTransition, from, to)
	}
	tx, err := p.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if stage, gated := gate[[2]State{from, to}]; gated {
		var n int
		err := tx.QueryRow(
			`SELECT COUNT(*) FROM stage_versions WHERE task_id = ? AND stage = ? AND approved_at IS NOT NULL AND stale = 0
			 AND version = (SELECT MAX(version) FROM stage_versions WHERE task_id = ? AND stage = ?)`,
			taskID, stage, taskID, stage).Scan(&n)
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: %s", ErrNotApproved, stage)
		}
	}
	res, err := tx.Exec(`UPDATE tasks SET state = ? WHERE id = ? AND state = ?`, to, taskID, from)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrConflict
	}
	return tx.Commit()
}

// AddVersion stores a new version of a stage output and marks every later
// stage's versions stale, because they were built on the old output.
func (p *Pipeline) AddVersion(taskID string, stage Stage, output string) (int, error) {
	return p.addVersionWithActor(taskID, stage, "", output)
}

// AddVersionBy stores a new stage output and the actor that produced it.
func (p *Pipeline) AddVersionBy(taskID string, stage Stage, actor, output string) (int, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return 0, fmt.Errorf("%w: stage actor is required", ErrInvalidInput)
	}
	return p.addVersionWithActor(taskID, stage, actor, output)
}

func (p *Pipeline) addVersionWithActor(taskID string, stage Stage, actor, output string) (int, error) {
	tx, err := p.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	v, err := addVersion(tx, taskID, stage, output, "", actor)
	if err != nil {
		return 0, err
	}
	return v, tx.Commit()
}

func addVersion(tx *sql.Tx, taskID string, stage Stage, output, editedBy, actor string) (int, error) {
	idx := stageIndex(stage)
	if idx < 0 {
		return 0, fmt.Errorf("%w: unknown stage %q", ErrInvalidInput, stage)
	}
	if !json.Valid([]byte(output)) {
		return 0, fmt.Errorf("%w: stage output must be valid JSON", ErrInvalidInput)
	}
	var v int
	err := tx.QueryRow(
		`INSERT INTO stage_versions(task_id, stage, version, output, edited_by, actor)
		 VALUES (?, ?, (SELECT COALESCE(MAX(version), 0) + 1 FROM stage_versions WHERE task_id = ? AND stage = ?), ?, NULLIF(?, ''), NULLIF(?, ''))
		 RETURNING version`, taskID, stage, taskID, stage, output, editedBy, actor).Scan(&v)
	if err != nil {
		return 0, err
	}
	for _, later := range stageOrder[idx+1:] {
		if _, err := tx.Exec(`UPDATE stage_versions SET stale = 1 WHERE task_id = ? AND stage = ?`, taskID, later); err != nil {
			return 0, err
		}
	}
	return v, nil
}

// Approve pins an approval to one version. It only succeeds on the latest,
// non-stale version, compared and set in one transaction.
func (p *Pipeline) Approve(taskID string, stage Stage, version int, approver string) error {
	tx, err := p.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cur, err := currentVersion(tx, taskID, stage, version)
	if err != nil {
		return err
	}
	if cur.resolved() {
		return ErrResolved
	}
	if _, err := tx.Exec(
		`UPDATE stage_versions SET approved_by = ?, approved_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
		 WHERE task_id = ? AND stage = ? AND version = ?`, approver, taskID, stage, version); err != nil {
		return err
	}
	return tx.Commit()
}

// CountByState returns the number of tasks in each state.
func (p *Pipeline) CountByState() (map[State]int, error) {
	type pair struct {
		state State
		n     int
	}
	pairs, err := store.Collect(p.db, func(r *sql.Rows) (pair, error) {
		var c pair
		err := r.Scan(&c.state, &c.n)
		return c, err
	}, `SELECT state, COUNT(*) FROM tasks GROUP BY state`)
	if err != nil {
		return nil, err
	}
	out := map[State]int{}
	for _, c := range pairs {
		out[c.state] = c.n
	}
	return out, nil
}

// MarkInterrupted flags tasks left running by a previous process.
func (p *Pipeline) MarkInterrupted() (int64, error) {
	res, err := p.db.Exec(`UPDATE tasks SET state = ? WHERE state = ?`, StateInterrupted, StateRunning)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func stageIndex(s Stage) int {
	for i, o := range stageOrder {
		if o == s {
			return i
		}
	}
	return -1
}

// TaskRow is a task as listed.
type TaskRow struct {
	ID        string `json:"id"`
	RepoID    string `json:"repo_id"`
	Title     string `json:"title"`
	State     State  `json:"state"`
	CreatedAt string `json:"created_at"`
	// Branch is the task branch once a worktree exists. The worktree path stays on the server.
	Branch  string `json:"branch,omitempty"`
	Managed bool   `json:"managed,omitempty"`
}

// VersionRow is one stored stage output.
type VersionRow struct {
	TaskID     string `json:"task_id"`
	Stage      Stage  `json:"stage"`
	Version    int    `json:"version"`
	Output     string `json:"output"`
	Actor      string `json:"actor,omitempty"`
	Stale      bool   `json:"stale"`
	ApprovedBy string `json:"approved_by,omitempty"`
	ApprovedAt string `json:"approved_at,omitempty"`
	CreatedAt  string `json:"created_at"`

	RejectedBy     string `json:"rejected_by,omitempty"`
	RejectedAt     string `json:"rejected_at,omitempty"`
	Reason         string `json:"reason,omitempty"`
	ChangesComment string `json:"changes_comment,omitempty"`
	ChangesBy      string `json:"changes_by,omitempty"`
	EditedBy       string `json:"edited_by,omitempty"`
}

// ListTasks returns every task, newest first.
func (p *Pipeline) ListTasks() ([]TaskRow, error) {
	return store.Collect(p.db, func(r *sql.Rows) (TaskRow, error) {
		var t TaskRow
		err := r.Scan(&t.ID, &t.RepoID, &t.Title, &t.State, &t.CreatedAt, &t.Branch, &t.Managed)
		return t, err
	}, `SELECT id, repo_id, title, state, created_at, COALESCE(branch, ''), EXISTS(SELECT 1 FROM task_requests WHERE task_id=tasks.id) FROM tasks ORDER BY created_at DESC, rowid DESC`)
}

const versionColumns = `task_id, stage, version, output, COALESCE(actor, ''), stale, COALESCE(approved_by, ''), COALESCE(approved_at, ''), created_at,
	COALESCE(rejected_by, ''), COALESCE(rejected_at, ''), COALESCE(reason, ''), COALESCE(changes_comment, ''), COALESCE(changes_by, ''), COALESCE(edited_by, '')`

// Versions returns every stage version of a task in creation order.
func (p *Pipeline) Versions(taskID string) ([]VersionRow, error) {
	return p.queryVersions(`SELECT `+versionColumns+` FROM stage_versions WHERE task_id = ? ORDER BY created_at, rowid`, taskID)
}

// GetVersion returns one stage version, or ErrNotFound.
func (p *Pipeline) GetVersion(taskID string, stage Stage, version int) (VersionRow, error) {
	rows, err := p.queryVersions(
		`SELECT `+versionColumns+` FROM stage_versions WHERE task_id = ? AND stage = ? AND version = ?`, taskID, stage, version)
	if err != nil {
		return VersionRow{}, err
	}
	if len(rows) == 0 {
		return VersionRow{}, ErrNotFound
	}
	return rows[0], nil
}

// Pending is the approvals inbox: the latest version of each stage that is
// fresh and not yet approved, oldest first.
func (p *Pipeline) Pending() ([]VersionRow, error) {
	return p.queryVersions(
		`SELECT ` + versionColumns + ` FROM stage_versions sv
		 WHERE approved_at IS NULL AND rejected_at IS NULL AND changes_comment IS NULL AND stale = 0
		   AND version = (SELECT MAX(version) FROM stage_versions WHERE task_id = sv.task_id AND stage = sv.stage)
		 ORDER BY created_at, rowid`)
}

func (p *Pipeline) queryVersions(query string, args ...any) ([]VersionRow, error) {
	return store.Collect(p.db, func(r *sql.Rows) (VersionRow, error) {
		var v VersionRow
		var stale int
		err := r.Scan(&v.TaskID, &v.Stage, &v.Version, &v.Output, &v.Actor, &stale, &v.ApprovedBy, &v.ApprovedAt, &v.CreatedAt,
			&v.RejectedBy, &v.RejectedAt, &v.Reason, &v.ChangesComment, &v.ChangesBy, &v.EditedBy)
		v.Stale = stale == 1
		return v, err
	}, query, args...)
}

type versionState struct{ rejected, sentBack bool }

func (v versionState) resolved() bool { return v.rejected || v.sentBack }

// currentVersion checks that version is the latest, fresh one and says whether it was already
// rejected or sent back. It returns ErrConflict, ErrStale or nil.
func currentVersion(tx *sql.Tx, taskID string, stage Stage, version int) (versionState, error) {
	var running int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM task_requests WHERE task_id=? AND status='running'`, taskID).Scan(&running); err != nil {
		return versionState{}, err
	}
	if running != 0 {
		return versionState{}, ErrExecuting
	}
	var stale, rejected, sentBack, latest int
	err := tx.QueryRow(
		`SELECT stale, rejected_at IS NOT NULL, changes_comment IS NOT NULL,
		        (SELECT MAX(version) FROM stage_versions WHERE task_id = ? AND stage = ?)
		 FROM stage_versions WHERE task_id = ? AND stage = ? AND version = ?`,
		taskID, stage, taskID, stage, version).Scan(&stale, &rejected, &sentBack, &latest)
	if errors.Is(err, sql.ErrNoRows) {
		return versionState{}, ErrConflict
	}
	if err != nil {
		return versionState{}, err
	}
	if stale == 1 {
		return versionState{}, ErrStale
	}
	if version != latest {
		return versionState{}, ErrConflict
	}
	return versionState{rejected: rejected == 1, sentBack: sentBack == 1}, nil
}

// Reject records a reason against the latest fresh version and blocks the task.
func (p *Pipeline) Reject(taskID string, stage Stage, version int, rejecter, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return fmt.Errorf("%w: a rejection needs a reason", ErrInvalidInput)
	}
	tx, err := p.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cur, err := currentVersion(tx, taskID, stage, version)
	if err != nil {
		return err
	}
	if cur.resolved() {
		return ErrResolved
	}
	if _, err := tx.Exec(
		`UPDATE stage_versions SET rejected_by = ?, rejected_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), reason = ?
		 WHERE task_id = ? AND stage = ? AND version = ?`, rejecter, reason, taskID, stage, version); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE tasks SET state = ? WHERE id = ? AND state NOT IN (?, ?)`,
		StateBlocked, taskID, StateMerged, StateCleaned); err != nil {
		return err
	}
	return tx.Commit()
}

// RequestChanges sends a version back with a comment. After MaxRevisions rounds on
// one stage it refuses, and the user must edit by hand.
func (p *Pipeline) RequestChanges(taskID string, stage Stage, version int, requester, comment string) error {
	comment = strings.TrimSpace(comment)
	if comment == "" {
		return fmt.Errorf("%w: requesting changes needs a comment", ErrInvalidInput)
	}
	tx, err := p.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cur, err := currentVersion(tx, taskID, stage, version)
	if err != nil {
		return err
	}
	if cur.resolved() {
		return ErrResolved
	}
	// The cap is checked in the same statement that records the comment, so two
	// requests cannot both slip under it.
	res, err := tx.Exec(
		`UPDATE stage_versions SET changes_comment = ?, changes_by = ?
		 WHERE task_id = ? AND stage = ? AND version = ?
		   AND (SELECT COUNT(*) FROM stage_versions WHERE task_id = ? AND stage = ? AND changes_comment IS NOT NULL) < ?`,
		comment, requester, taskID, stage, version, taskID, stage, MaxRevisions)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrRevisionCap
	}
	return tx.Commit()
}

// Edit replaces the latest fresh version with the user's own output as a new version,
// so the diff against the previous one is kept. It marks later stages stale.
func (p *Pipeline) Edit(taskID string, stage Stage, version int, editor, output string) (int, error) {
	tx, err := p.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	cur, err := currentVersion(tx, taskID, stage, version)
	if err != nil {
		return 0, err
	}
	if cur.rejected {
		return 0, ErrResolved
	}
	v, err := addVersion(tx, taskID, stage, output, editor, ActorUser)
	if err != nil {
		return 0, err
	}
	return v, tx.Commit()
}

// Event is one entry of the change log. It names what changed, never its content.
type Event struct {
	ID     int64  `json:"id"`
	Kind   string `json:"kind"`
	TaskID string `json:"task_id"`
	Ref    string `json:"ref,omitempty"`
	At     string `json:"at"`
}

const eventTimeLayout = "2006-01-02T15:04:05.000Z"

// EventsSince returns up to limit events with an id greater than afterID, oldest first.
func (p *Pipeline) EventsSince(afterID int64, limit int) ([]Event, error) {
	return store.Collect(p.db, func(r *sql.Rows) (Event, error) {
		var e Event
		err := r.Scan(&e.ID, &e.Kind, &e.TaskID, &e.Ref, &e.At)
		return e, err
	}, `SELECT id, kind, task_id, ref, at FROM events WHERE id > ? ORDER BY id LIMIT ?`, afterID, limit)
}

// LastEventID is the id of the newest event, or 0 when there are none.
func (p *Pipeline) LastEventID() (int64, error) {
	var id int64
	err := p.db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM events`).Scan(&id)
	return id, err
}

// PurgeEvents deletes events older than maxAge and returns how many.
func (p *Pipeline) PurgeEvents(maxAge time.Duration) (int64, error) {
	res, err := p.db.Exec(`DELETE FROM events WHERE at < ?`, time.Now().Add(-maxAge).UTC().Format(eventTimeLayout))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// SetWorktree records the branch and worktree path a task works in.
func (p *Pipeline) SetWorktree(taskID, branch, path string) error {
	res, err := p.db.Exec(`UPDATE tasks SET branch = ?, worktree = ? WHERE id = ?`, branch, path, taskID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Worktree returns the branch and worktree path of a task, or ErrNotFound when it has none.
func (p *Pipeline) Worktree(taskID string) (branch, path string, err error) {
	err = p.db.QueryRow(`SELECT branch, worktree FROM tasks WHERE id = ? AND worktree IS NOT NULL`, taskID).Scan(&branch, &path)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return branch, path, err
}
