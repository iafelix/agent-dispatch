package api

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/iafelix/agent-dispatch/internal/flow"
	"github.com/iafelix/agent-dispatch/internal/runs"
	"github.com/iafelix/agent-dispatch/internal/store"
)

const (
	maxTaskTitle       = 200
	maxTaskDescription = 16000
	maxModelName       = 200
)

func (s *Server) localEnabled(w http.ResponseWriter) bool {
	if s.LocalStore == nil {
		fail(w, http.StatusServiceUnavailable, "local task execution is unavailable")
		return false
	}
	return true
}

func (s *Server) listRepositories(w http.ResponseWriter, _ *http.Request) {
	if !s.localEnabled(w) {
		return
	}
	repos, err := s.LocalStore.Repositories()
	if repos == nil {
		repos = []store.Repository{}
	}
	finishLocal(w, err, repos)
}

func (s *Server) saveRepository(w http.ResponseWriter, r *http.Request) {
	if !s.localEnabled(w) {
		return
	}
	var repo store.Repository
	if !decode(w, r, &repo) {
		return
	}
	repo.ID = r.PathValue("id")
	checked, err := flow.ValidateRepository(r.Context(), repo)
	if err != nil {
		finishLocal(w, err, nil)
		return
	}
	saved, err := s.LocalStore.SaveRepository(checked)
	finishLocal(w, err, saved)
}

func (s *Server) taskInput(w http.ResponseWriter, r *http.Request) (store.TaskInput, store.Repository, bool) {
	var input store.TaskInput
	if !s.localEnabled(w) || !decode(w, r, &input) {
		return input, store.Repository{}, false
	}
	input.Title, input.Description, input.Model = strings.TrimSpace(input.Title), strings.TrimSpace(input.Description), strings.TrimSpace(input.Model)
	input.DesignModel, input.CodeModel = strings.TrimSpace(input.DesignModel), strings.TrimSpace(input.CodeModel)
	if input.Title == "" || len(input.Title) > maxTaskTitle || len(input.Description) > maxTaskDescription ||
		len(input.Model) > maxModelName || len(input.DesignModel) > maxModelName || len(input.CodeModel) > maxModelName {
		fail(w, http.StatusBadRequest, "title is required; title, description, or model exceeds its size limit")
		return input, store.Repository{}, false
	}
	repo, err := s.LocalStore.Repository(input.RepoID)
	if err != nil {
		finishLocal(w, err, nil)
		return input, repo, false
	}
	if !repo.LocalRuns {
		fail(w, http.StatusBadRequest, "enable local agent runs for this registered repository first")
		return input, repo, false
	}
	if input.Model != "" {
		input.DesignModel, input.CodeModel = input.Model, input.Model
	} else {
		if input.DesignModel == "" {
			input.DesignModel = repo.Roles.Design.Model
		}
		if input.CodeModel == "" {
			input.CodeModel = repo.Roles.Code.Model
		}
	}
	input.ReviewModel = strings.TrimSpace(input.ReviewModel)
	if input.ReviewModel == "" {
		input.ReviewModel = repo.Roles.Review.Model
	}
	if input.ReviewModel == "" || len(input.ReviewModel) > maxModelName ||
		strings.EqualFold(input.CodeModel, input.ReviewModel) {
		fail(w, http.StatusBadRequest, "a reviewer model different from the author is required; model names must not exceed 200 bytes")
		return input, repo, false
	}
	return input, repo, true
}

func (s *Server) previewTask(w http.ResponseWriter, r *http.Request) {
	input, repo, ok := s.taskInput(w, r)
	if ok {
		reply(w, http.StatusOK, map[string]any{"input": input, "repository": repo})
	}
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	input, _, ok := s.taskInput(w, r)
	if !ok {
		return
	}
	id, err := s.LocalStore.CreateRequest(input)
	if err != nil {
		finishLocal(w, err, nil)
		return
	}
	reply(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *Server) taskExecution(w http.ResponseWriter, r *http.Request) {
	if !s.localEnabled(w) {
		return
	}
	execution, err := s.LocalStore.Execution(r.PathValue("id"))
	if err != nil {
		finishLocal(w, err, nil)
		return
	}
	totals, err := runs.New(s.LocalStore.DB).TaskTotals(r.PathValue("id"))
	if err != nil {
		finishLocal(w, err, nil)
		return
	}
	reply(w, http.StatusOK, map[string]any{"execution": execution, "totals": totals})
}

func (s *Server) retryTask(w http.ResponseWriter, r *http.Request) {
	if !s.localEnabled(w) {
		return
	}
	finishLocal(w, s.LocalStore.RetryRequest(r.PathValue("id")), map[string]string{"status": "waiting"})
}

func finishLocal(w http.ResponseWriter, err error, result any) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		fail(w, http.StatusNotFound, "registered repository or local task not found")
	case errors.Is(err, store.ErrInvalidInput):
		fail(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, store.ErrConflict):
		fail(w, http.StatusConflict, "a live execution or repository conflict prevents this change")
	default:
		if err != nil {
			log.Printf("local task API: %v", err)
		}
		finish(w, err, result)
	}
}
