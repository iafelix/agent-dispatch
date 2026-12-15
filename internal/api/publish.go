package api

import (
	"errors"
	"net/http"

	"github.com/iafelix/agent-dispatch/internal/publish"
	"github.com/iafelix/agent-dispatch/internal/store"
)

type publishRequest struct {
	CodeVersion int    `json:"code_version"`
	Title       string `json:"title"`
	Body        string `json:"body"`
}

func (s *Server) publishEnabled(w http.ResponseWriter) bool {
	if s.Publisher == nil {
		fail(w, http.StatusServiceUnavailable, "publishing is unavailable")
		return false
	}
	return true
}

func (s *Server) previewPublish(w http.ResponseWriter, r *http.Request) {
	if !s.publishEnabled(w) {
		return
	}
	preview, err := s.Publisher.Preview(r.Context(), r.PathValue("id"))
	finishPublish(w, err, http.StatusOK, preview)
}

func (s *Server) publish(w http.ResponseWriter, r *http.Request) {
	if !s.publishEnabled(w) {
		return
	}
	var req publishRequest
	if !decode(w, r, &req) {
		return
	}
	pub, err := s.Publisher.Publish(r.Context(), r.PathValue("id"), req.CodeVersion, req.Title, req.Body)
	finishPublish(w, err, http.StatusAccepted, pub)
}

func finishPublish(w http.ResponseWriter, err error, status int, result any) {
	switch {
	case err == nil:
		reply(w, status, result)
	case errors.Is(err, publish.ErrNotReady):
		fail(w, http.StatusConflict, err.Error())
	case errors.Is(err, store.ErrConflict):
		fail(w, http.StatusConflict, "this task is already publishing or published")
	default:
		finishLocal(w, err, result)
	}
}
