// Package publish pushes an approved task branch and opens its pull request. Go performs every
// write with the user's own git and gh sessions; agents never hold push or tracker credentials.
package publish

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iafelix/agent-dispatch/internal/outbox"
	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/store"
	"github.com/iafelix/agent-dispatch/internal/worktree"
)

const (
	remoteName     = "origin"
	branchPrefix   = "task/"
	maxTitleChars  = 200
	maxBodyChars   = 60000
	maxErrorChars  = 2000
	publishTimeout = 20 * time.Minute
	outboxKind     = "pr.create"
)

// ErrNotReady means the task cannot be published yet; the message says what is missing.
var ErrNotReady = errors.New("not ready to publish")

// Preview is exactly what confirming will write: nothing else reaches the remote.
type Preview struct {
	TaskID      string             `json:"task_id"`
	CodeVersion int                `json:"code_version"`
	Branch      string             `json:"branch"`
	Base        string             `json:"base"`
	Title       string             `json:"title"`
	Body        string             `json:"body"`
	Files       []string           `json:"files"`
	Publication *store.Publication `json:"publication,omitempty"`
}

// Publisher owns the publish steps and the background goroutines that run them.
type Publisher struct {
	Store  *store.Store
	Pipe   *pipeline.Pipeline
	WT     *worktree.Manager
	Outbox *outbox.Outbox
	// Log receives failures that cannot be stored; it defaults to the standard logger.
	Log func(format string, args ...any)
	ctx context.Context
	wg  sync.WaitGroup
}

// New returns a Publisher whose background work stops when ctx ends.
func New(ctx context.Context, s *store.Store, pipe *pipeline.Pipeline, wt *worktree.Manager) *Publisher {
	return &Publisher{Store: s, Pipe: pipe, WT: wt, Outbox: outbox.New(s.DB), Log: log.Printf, ctx: ctx}
}

// Wait blocks until every started publish has ended.
func (p *Publisher) Wait() { p.wg.Wait() }

type plan struct {
	meta     store.TaskMeta
	repo     store.Repository
	branch   string
	path     string
	code     pipeline.VersionRow
	snapshot store.CodeSnapshot
	review   *pipeline.VersionRow
	files    []string
	// uncommitted is true until Go commits the verified change on the task branch.
	uncommitted bool
}

// Preview drafts the pull request from approved evidence. It writes nothing.
func (p *Publisher) Preview(ctx context.Context, id string) (Preview, error) {
	pl, err := p.plan(ctx, id)
	if err != nil {
		return Preview{}, err
	}
	body, err := p.body(pl, id)
	if err != nil {
		return Preview{}, err
	}
	preview := Preview{TaskID: id, CodeVersion: pl.code.Version, Branch: pl.branch, Base: pl.repo.Base, Title: pl.meta.Title, Body: body, Files: pl.files}
	existing, err := p.Store.Publication(id)
	if err == nil {
		preview.Publication = &existing
	} else if !errors.Is(err, store.ErrNotFound) {
		return Preview{}, err
	}
	return preview, nil
}

// Publish validates the confirmed pull request, claims it, and finishes it in the background.
// The confirmation is pinned to codeVersion, so code approved later needs a new preview.
func (p *Publisher) Publish(ctx context.Context, id string, codeVersion int, title, body string) (store.Publication, error) {
	pl, err := p.plan(ctx, id)
	if err != nil {
		return store.Publication{}, err
	}
	if pl.code.Version != codeVersion {
		return store.Publication{}, fmt.Errorf("%w: approved code changed since the preview; reload it", ErrNotReady)
	}
	title = strings.TrimSpace(title)
	if title == "" || len(title) > maxTitleChars || strings.ContainsAny(title, "\r\n") || len(body) > maxBodyChars {
		return store.Publication{}, fmt.Errorf("%w: title must be one line of at most %d characters and the body at most %d", store.ErrInvalidInput, maxTitleChars, maxBodyChars)
	}
	pub := store.Publication{TaskID: id, CodeVersion: codeVersion, Branch: pl.branch, Title: title, Status: "running"}
	payload, _ := json.Marshal(map[string]any{"branch": pl.branch, "base": pl.repo.Base, "code_version": codeVersion})
	err = p.Store.BeginPublication(pub, func(tx *sql.Tx) error {
		_, err := p.Outbox.Enqueue(tx, outboxKey(id), outboxKind, string(payload))
		return err
	})
	if err != nil {
		return store.Publication{}, err
	}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		p.finish(pl, id, title, body)
	}()
	return pub, nil
}

func outboxKey(id string) string { return "publish:" + id }

func (p *Publisher) finish(pl plan, id, title, body string) {
	ctx, cancel := context.WithTimeout(p.ctx, publishTimeout)
	defer cancel()
	link, err := p.push(ctx, pl, id, title, body)
	if err != nil {
		err = p.Store.FinishPublication(id, "", clip(err.Error(), maxErrorChars))
	} else {
		err = errors.Join(p.Outbox.MarkDone(outboxKey(id)), p.Store.FinishPublication(id, link, ""))
	}
	if err != nil {
		p.Log("publish %s: recording the result failed: %v", id, err)
	}
}

// push is idempotent: committing is skipped when nothing is left to commit, pushing the same
// commit succeeds again, and an existing pull request for the branch is adopted.
func (p *Publisher) push(ctx context.Context, pl plan, id, title, body string) (string, error) {
	steps := [][]string{{"git", "push", "--set-upstream", remoteName, pl.branch}}
	if pl.uncommitted {
		message := title + "\n\nCreated by agent-dispatch task " + id + "."
		steps = append([][]string{{"git", "add", "--all"}, {"git", "commit", "--message", message}}, steps...)
	}
	for _, step := range steps {
		if _, err := command(ctx, pl.path, step[0], step[1:]...); err != nil {
			return "", err
		}
	}
	if existing, err := p.existing(ctx, pl); err != nil || existing != "" {
		return existing, err
	}
	out, err := command(ctx, pl.path, "gh", "pr", "create", "--base", pl.repo.Base, "--head", pl.branch, "--title", title, "--body", body)
	if err != nil {
		return "", err
	}
	words := strings.Fields(out)
	if len(words) == 0 {
		return "", errors.New("gh did not report a pull request URL")
	}
	return validURL(words[len(words)-1])
}

func (p *Publisher) existing(ctx context.Context, pl plan) (string, error) {
	out, err := command(ctx, pl.path, "gh", "pr", "list", "--head", pl.branch, "--state", "all", "--json", "url")
	if err != nil {
		return "", err
	}
	var found []struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal([]byte(out), &found); err != nil {
		return "", fmt.Errorf("gh pr list returned invalid JSON: %w", err)
	}
	if len(found) == 0 {
		return "", nil
	}
	return validURL(found[0].URL)
}

func validURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", fmt.Errorf("unexpected pull request URL %q", raw)
	}
	return raw, nil
}

// plan gathers the approved evidence. Every check fails closed with a reason the user can act on.
func (p *Publisher) plan(ctx context.Context, id string) (plan, error) {
	var pl plan
	var err error
	if pl.meta, err = p.Store.TaskMeta(id); err != nil {
		return pl, err
	}
	if pl.meta.Running {
		return pl, fmt.Errorf("%w: a stage is still running", ErrNotReady)
	}
	if pl.repo, err = p.Store.Repository(pl.meta.RepoID); err != nil {
		return pl, err
	}
	if !pl.repo.Publish {
		return pl, fmt.Errorf("%w: publishing is not enabled for this repository", ErrNotReady)
	}
	versions, err := p.Pipe.Versions(id)
	if err != nil {
		return pl, err
	}
	code, review := latest(versions, pipeline.StageCode), latest(versions, pipeline.StageReview)
	if !approved(code) {
		return pl, fmt.Errorf("%w: the latest code is not approved", ErrNotReady)
	}
	if pl.meta.ReviewRequired && !approved(review) {
		return pl, fmt.Errorf("%w: the latest independent review is not approved", ErrNotReady)
	}
	pl.code = *code
	if pl.meta.ReviewRequired {
		pl.review = review
	}
	if pl.snapshot, err = p.Store.CodeSnapshot(id, code.Version); err != nil {
		return pl, fmt.Errorf("%w: original code evidence is missing", ErrNotReady)
	}
	if pl.branch, pl.path, err = p.Pipe.Worktree(id); err != nil {
		return pl, fmt.Errorf("%w: the task worktree no longer exists", ErrNotReady)
	}
	if !strings.HasPrefix(pl.branch, branchPrefix) || pl.branch == pl.repo.Base {
		return pl, fmt.Errorf("%w: only task branches are published", ErrNotReady)
	}
	return pl, p.verifyWorktree(ctx, &pl)
}

// verifyWorktree refuses code that differs from what was verified and approved. A worktree with
// nothing uncommitted is accepted only when an earlier attempt already committed on the branch.
func (p *Publisher) verifyWorktree(ctx context.Context, pl *plan) error {
	diff, err := p.WT.Diff(ctx, pl.path)
	if err != nil {
		return err
	}
	if len(diff.Files) > 0 {
		if diff.Truncated || diff.Patch != pl.snapshot.Patch {
			return fmt.Errorf("%w: the worktree changed after verification; create a new task", ErrNotReady)
		}
		pl.files, pl.uncommitted = diff.Files, true
		return nil
	}
	ahead := "refs/heads/" + pl.repo.Base + ".." + pl.branch
	out, err := command(ctx, pl.path, "git", "rev-list", "--count", ahead)
	if err != nil {
		return err
	}
	if n, _ := strconv.Atoi(strings.TrimSpace(out)); n == 0 {
		return fmt.Errorf("%w: there is nothing to publish", ErrNotReady)
	}
	names, err := command(ctx, pl.path, "git", "diff", "--name-only", ahead)
	pl.files = strings.Split(strings.TrimSpace(names), "\n")
	return err
}

func clip(s string, limit int) string {
	if len(s) > limit {
		return s[:limit]
	}
	return s
}

func latest(versions []pipeline.VersionRow, stage pipeline.Stage) *pipeline.VersionRow {
	var found *pipeline.VersionRow
	for i := range versions {
		if versions[i].Stage == stage && (found == nil || versions[i].Version > found.Version) {
			found = &versions[i]
		}
	}
	return found
}

func approved(v *pipeline.VersionRow) bool {
	return v != nil && v.ApprovedAt != "" && !v.Stale && v.RejectedAt == "" && v.ChangesComment == ""
}

// command runs a tool in dir with the user's own session. Arguments are never shell-parsed.
func command(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "GIT_TERMINAL_PROMPT=0", "GH_PROMPT_DISABLED=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", name, args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
