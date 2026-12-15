package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/store"
)

const (
	localPollInterval  = 500 * time.Millisecond
	localDesignTimeout = 10 * time.Minute
	localCodeTimeout   = 30 * time.Minute
)

var localTaskState = (*pipeline.Pipeline).State

// Service runs persisted UI tasks, one approved stage at a time.
type Service struct {
	Store *store.Store
	Deps  Deps
}

// ValidateRepository checks an explicitly supplied checkout and base without changing Git.
func ValidateRepository(ctx context.Context, repo store.Repository) (store.Repository, error) {
	if strings.TrimSpace(repo.Name) == "" || !filepath.IsAbs(repo.Path) || repo.Base == "" || len(repo.Verify) == 0 {
		return repo, fmt.Errorf("%w: name, absolute checkout path, base branch, and verification command are required", store.ErrInvalidInput)
	}
	for _, arg := range repo.Verify {
		if strings.TrimSpace(arg) == "" {
			return repo, fmt.Errorf("%w: verification arguments must not be empty", store.ErrInvalidInput)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", repo.Path, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return repo, fmt.Errorf("%w: path is not a Git checkout", store.ErrInvalidInput)
	}
	repo.Path = strings.TrimSpace(string(out))
	if err := exec.CommandContext(ctx, "git", "-C", repo.Path, "check-ref-format", "--branch", repo.Base).Run(); err != nil {
		return repo, fmt.Errorf("%w: invalid base branch", store.ErrInvalidInput)
	}
	if err := exec.CommandContext(ctx, "git", "-C", repo.Path, "rev-parse", "--verify", "--end-of-options", "refs/heads/"+repo.Base+"^{commit}").Run(); err != nil {
		return repo, fmt.Errorf("%w: base branch does not exist locally", store.ErrInvalidInput)
	}
	return repo, nil
}

// Run owns the worker lifetime; database failures stop it instead of being silently ignored.
func (s *Service) Run(ctx context.Context, out io.Writer) error {
	ticker := time.NewTicker(localPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			ran, err := s.Step(ctx)
			if err != nil {
				if !ran {
					return err
				}
				if _, writeErr := fmt.Fprintf(out, "local task failed: %v\n", err); writeErr != nil {
					return writeErr
				}
			}
		}
	}
}

// Step atomically claims an approved input, then releases the store before invoking anything.
func (s *Service) Step(ctx context.Context) (bool, error) {
	claim, err := s.Store.ClaimRequest()
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := s.execute(ctx, claim); err != nil {
		status, state := "failed", pipeline.StateFailed
		if ctx.Err() != nil {
			status, state = "interrupted", pipeline.StateInterrupted
		}
		current, stateErr := localTaskState(s.Deps.Pipe, claim.TaskID)
		if stateErr == nil {
			stateErr = s.Deps.Pipe.Advance(claim.TaskID, current, state)
		}
		saveErr := s.Store.FinishRequest(claim.TaskID, claim.Stage, status, err.Error())
		return stateErr == nil && saveErr == nil, errors.Join(err, stateErr, saveErr)
	}
	return true, nil
}

func (s *Service) execute(ctx context.Context, claim store.Claim) error {
	repo, err := s.Store.Repository(claim.RepoID)
	if err != nil {
		return err
	}
	intake, err := s.Deps.Pipe.GetVersion(claim.TaskID, pipeline.StageIntake, claim.IntakeVersion)
	if err != nil {
		return err
	}
	var input store.TaskInput
	if err := json.Unmarshal([]byte(intake.Output), &input); err != nil {
		return err
	}
	if strings.TrimSpace(input.Title) == "" {
		return fmt.Errorf("%w: intake title is required", store.ErrInvalidInput)
	}
	if claim.ReviewRequired && strings.TrimSpace(input.ReviewModel) == "" {
		return fmt.Errorf("%w: this task requires an independent reviewer model; restore it in intake and approve again", store.ErrInvalidInput)
	}
	designRole, codeRole, reviewRole := taskRoles(repo, input)
	req := Request{
		RepoPath: repo.Path, Base: repo.Base, Title: input.Title, Description: input.Description,
		Model: input.Model, ReviewModel: reviewRole.Model,
		DesignRole: designRole, CodeRole: codeRole, ReviewRole: reviewRole,
		DesignTimeout: localDesignTimeout, CodeTimeout: localCodeTimeout,
	}
	d := s.Deps
	d.Verify = repo.Verify
	if claim.Stage == "design" {
		return s.design(ctx, d, req, claim)
	}
	if claim.Stage == "review" {
		return s.review(ctx, d, req, claim)
	}
	return s.code(ctx, d, req, claim)
}

func taskRoles(repo store.Repository, input store.TaskInput) (store.AgentRole, store.AgentRole, store.AgentRole) {
	designRole, codeRole, reviewRole := repo.Roles.Design, repo.Roles.Code, repo.Roles.Review
	if input.DesignModel != "" {
		designRole.Model = input.DesignModel
	} else if input.Model != "" {
		designRole.Model = input.Model
	}
	if input.CodeModel != "" {
		codeRole.Model = input.CodeModel
	} else if input.Model != "" {
		codeRole.Model = input.Model
	}
	if input.ReviewModel != "" {
		reviewRole.Model = input.ReviewModel
	} else {
		reviewRole.Model = ""
	}
	return designRole, codeRole, reviewRole
}

func (s *Service) design(ctx context.Context, d Deps, req Request, claim store.Claim) error {
	if claim.DesignVersion > 0 {
		previous, err := d.Pipe.GetVersion(claim.TaskID, pipeline.StageDesign, claim.DesignVersion)
		if err != nil {
			return err
		}
		req.Description += "\nPrevious design: " + previous.Output + "\nRequested changes: " + previous.ChangesComment
	}
	design, err := runDesign(ctx, d, req, claim.TaskID, io.Discard)
	if err != nil {
		return err
	}
	if _, err := d.Pipe.AddVersionBy(claim.TaskID, pipeline.StageDesign, pipeline.ActorMimir, mustJSON(design)); err != nil {
		return err
	}
	state, err := localTaskState(d.Pipe, claim.TaskID)
	if err != nil {
		return err
	}
	if state == pipeline.StateSized {
		if err := d.Pipe.Advance(claim.TaskID, state, pipeline.StatePlanned); err != nil {
			return err
		}
	}
	return s.Store.FinishRequest(claim.TaskID, "code", "waiting", "")
}

func (s *Service) code(ctx context.Context, d Deps, req Request, claim store.Claim) error {
	version, err := d.Pipe.GetVersion(claim.TaskID, pipeline.StageDesign, claim.DesignVersion)
	if err != nil {
		return err
	}
	design, err := ParseDesign(version.Output)
	if err != nil {
		return err
	}
	if req.Feedback, err = reviewFeedback(d, claim); err != nil {
		return err
	}
	if req.Feedback != "" {
		if err := s.Store.ReopenCode(claim.TaskID); err != nil {
			return err
		}
	}
	if err := d.Pipe.Advance(claim.TaskID, pipeline.StatePlanned, pipeline.StateDesigned); err != nil {
		return err
	}
	rep := Report{TaskID: claim.TaskID}
	rep.Branch, rep.Worktree, err = d.Pipe.Worktree(claim.TaskID)
	if errors.Is(err, pipeline.ErrNotFound) {
		rep.Branch = "task/" + claim.TaskID
		rep.Worktree, err = d.WT.Create(ctx, req.RepoPath, claim.TaskID, rep.Branch, req.Base)
		if err == nil {
			err = d.Pipe.SetWorktree(claim.TaskID, rep.Branch, rep.Worktree)
		}
	}
	if err != nil {
		return err
	}
	if err := d.Pipe.Advance(claim.TaskID, pipeline.StateDesigned, pipeline.StateRunning); err != nil {
		return err
	}
	if err := runCode(ctx, d, req, claim.TaskID, design, &rep, io.Discard); err != nil {
		return err
	}
	if req.ReviewModel == "" {
		if _, err := d.Pipe.AddVersionBy(claim.TaskID, pipeline.StageReview, pipeline.ActorSystem, mustJSON(map[string]any{"files_changed": rep.Files, "verify_ok": rep.VerifyOK})); err != nil {
			return err
		}
	}
	if !rep.VerifyOK {
		return errors.New("verification failed; inspect the code diff and retry deliberately")
	}
	if req.ReviewModel != "" {
		rep.AuthorModels, err = d.Runs.Models(claim.TaskID, "code")
		if err != nil {
			return err
		}
		if err := reportedModels(rep.AuthorModels); err != nil {
			return fmt.Errorf("code author: %w", err)
		}
		diff, err := d.WT.Diff(ctx, rep.Worktree)
		if err != nil {
			return err
		}
		if diff.Truncated {
			return errors.New("code diff exceeds the review size limit; split the task")
		}
		if err := s.Store.SaveCodeSnapshot(store.CodeSnapshot{
			TaskID: claim.TaskID, CodeVersion: rep.CodeVersion, IntakeVersion: claim.IntakeVersion,
			DesignVersion: claim.DesignVersion, AuthorModels: rep.AuthorModels, Patch: diff.Patch, VerifyOutput: rep.VerifyOutput,
		}); err != nil {
			return err
		}
	}
	if err := d.Pipe.Advance(claim.TaskID, pipeline.StateRunning, pipeline.StateReviewing); err != nil {
		return err
	}
	if req.ReviewModel == "" {
		return s.Store.FinishRequest(claim.TaskID, "code", "done", "")
	}
	return s.Store.FinishRequest(claim.TaskID, "review", "waiting", "")
}

// reviewFeedback returns what started a fix round: the user's request on the latest review and its findings.
func reviewFeedback(d Deps, claim store.Claim) (string, error) {
	if !claim.ReviewRequired {
		return "", nil
	}
	versions, err := d.Pipe.Versions(claim.TaskID)
	if err != nil {
		return "", err
	}
	var latest pipeline.VersionRow
	for _, v := range versions {
		if v.Stage == pipeline.StageReview && v.Version > latest.Version {
			latest = v
		}
	}
	if latest.ChangesComment == "" {
		return "", nil
	}
	return mustJSON(map[string]string{"requested_changes": latest.ChangesComment, "review": latest.Output}), nil
}
