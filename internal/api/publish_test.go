package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/iafelix/agent-dispatch/internal/publish"
	"github.com/iafelix/agent-dispatch/internal/store"
	"github.com/iafelix/agent-dispatch/internal/worktree"
)

func TestPublishEndpointsNeedAuthenticationAndAPublisher(t *testing.T) {
	f := newFixture(t)
	for _, method := range []string{"GET", "POST"} {
		if rec := f.do(t, method, "/api/tasks/t1/publish", "{}", nil); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s without a publisher: %d", method, rec.Code)
		}
		if rec := f.do(t, method, "/api/tasks/t1/publish", "{}", func(r *http.Request) { r.Header.Del("Authorization") }); rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s: %d", method, rec.Code)
		}
	}
}

func TestPublishRefusesUnknownTasksDisabledRepositoriesAndBadBodies(t *testing.T) {
	f, s, repo := localFixture(t)
	server := New(f.pipe, testToken)
	server.LocalStore = s
	server.Publisher = publish.New(context.Background(), s, f.pipe, worktree.New(t.TempDir()))
	f.h = server.Handler()
	id, err := s.CreateRequest(store.TaskInput{RepoID: repo.ID, Title: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	if rec := f.do(t, "GET", "/api/tasks/missing/publish", "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown task preview: %d", rec.Code)
	}
	if rec := f.do(t, "GET", "/api/tasks/"+id+"/publish", "", nil); rec.Code != http.StatusConflict {
		t.Fatalf("disabled preview: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(t, "POST", "/api/tasks/"+id+"/publish", `{"code_version":1,"title":"T","body":"B"}`, nil); rec.Code != http.StatusConflict {
		t.Fatalf("disabled publish: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(t, "POST", "/api/tasks/"+id+"/publish", `{`, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad body: %d", rec.Code)
	}
}

func TestFinishPublishMapsEachOutcome(t *testing.T) {
	for _, c := range []struct {
		err  error
		want int
	}{
		{nil, http.StatusAccepted},
		{publish.ErrNotReady, http.StatusConflict},
		{store.ErrConflict, http.StatusConflict},
		{store.ErrInvalidInput, http.StatusBadRequest},
		{errors.New("boom"), http.StatusInternalServerError},
	} {
		rec := httptest.NewRecorder()
		finishPublish(rec, c.err, http.StatusAccepted, map[string]string{})
		if rec.Code != c.want {
			t.Fatalf("%v: %d, want %d", c.err, rec.Code, c.want)
		}
	}
}
