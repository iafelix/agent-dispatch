package api

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iafelix/agent-dispatch/internal/store"
)

func TestLocalIntakePreviewDoesNotWriteAndCreationRequiresRepositoryOptIn(t *testing.T) {
	f := newFixture(t)
	local := &store.Store{DB: f.db}
	server := New(f.pipe, testToken)
	server.LocalStore = local
	f.h = server.Handler()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	path := filepath.Join(t.TempDir(), "example")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	runLocalRegistrationTest(t, f, path)
}

func localFixture(t *testing.T) (*fixture, *store.Store, store.Repository) {
	t.Helper()
	f := newFixture(t)
	s := &store.Store{DB: f.db}
	repo, err := s.SaveRepository(store.Repository{Name: "local", Path: t.TempDir(), Base: "main", Verify: []string{"true"}, LocalRuns: true})
	if err != nil {
		t.Fatal(err)
	}
	server := New(f.pipe, testToken)
	server.LocalStore = s
	f.h = server.Handler()
	return f, s, repo
}

func TestLocalEndpointsRequireEnabledServiceAndAuthentication(t *testing.T) {
	for _, endpoint := range []struct{ method, path string }{
		{"GET", "/api/repos"}, {"POST", "/api/repos"}, {"PUT", "/api/repos/r1"},
		{"POST", "/api/tasks/preview"}, {"POST", "/api/tasks"},
		{"GET", "/api/tasks/t1/execution"}, {"POST", "/api/tasks/t1/retry"},
	} {
		f := newFixture(t)
		if rec := f.do(t, endpoint.method, endpoint.path, "{}", nil); rec.Code != 503 {
			t.Fatalf("%s: %d", endpoint.path, rec.Code)
		}
		if rec := f.do(t, endpoint.method, endpoint.path, "{}", func(r *http.Request) { r.Header.Del("Authorization") }); rec.Code != 401 {
			t.Fatalf("unauthenticated %s: %d", endpoint.path, rec.Code)
		}
	}
}

func TestLocalInputValidationAndExplicitRetry(t *testing.T) {
	f, s, repo := localFixture(t)
	for _, body := range []string{"{", `{"unexpected":true}`, `{"repo_id":"missing","title":"Example"}`, `{"title":""}`, `{"title":"` + strings.Repeat("x", 201) + `"}`} {
		rec := f.do(t, "POST", "/api/tasks/preview", body, nil)
		if rec.Code != 400 && rec.Code != 404 {
			t.Fatalf("invalid body: %d %s", rec.Code, rec.Body)
		}
	}
	if rec := f.do(t, "POST", "/api/repos", "{", nil); rec.Code != 400 {
		t.Fatalf("malformed registration: %d", rec.Code)
	}
	if rec := f.do(t, "POST", "/api/repos", `{}`, nil); rec.Code != 400 {
		t.Fatalf("invalid registration: %d", rec.Code)
	}
	if rec := f.do(t, "GET", "/api/repos", "", nil); rec.Code != 200 {
		t.Fatalf("registrations: %d", rec.Code)
	}
	if rec := f.do(t, "POST", "/api/tasks", "{}", nil); rec.Code != 400 {
		t.Fatalf("invalid create: %d", rec.Code)
	}
	if rec := f.do(t, "GET", "/api/tasks/missing/execution", "", nil); rec.Code != 404 {
		t.Fatalf("missing execution: %d", rec.Code)
	}
	if rec := f.do(t, "POST", "/api/tasks/missing/retry", "", nil); rec.Code != 409 {
		t.Fatalf("invalid retry: %d", rec.Code)
	}
	id, err := s.CreateRequest(store.TaskInput{RepoID: repo.ID, Title: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FinishRequest(id, "design", "failed", "agent failed"); err != nil {
		t.Fatal(err)
	}
	if rec := f.do(t, "POST", "/api/tasks/"+id+"/retry", "", nil); rec.Code != 200 {
		t.Fatalf("retry: %d %s", rec.Code, rec.Body)
	}
}

func TestLocalApprovalsCannotChangeDuringExecution(t *testing.T) {
	f, s, repo := localFixture(t)
	id, err := s.CreateRequest(store.TaskInput{RepoID: repo.ID, Title: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE task_requests SET status='running' WHERE task_id=?`, id); err != nil {
		t.Fatal(err)
	}
	rec := f.do(t, "POST", "/api/tasks/"+id+"/stages/intake/versions/1/approve", "", nil)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "a stage is executing") {
		t.Fatalf("live input changed: %d %s", rec.Code, rec.Body)
	}
}

func TestLocalHandlersSurfaceDatabaseFailures(t *testing.T) {
	f, s, repo := localFixture(t)
	id, err := s.CreateRequest(store.TaskInput{RepoID: repo.ID, Title: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`DROP TABLE runs`); err != nil {
		t.Fatal(err)
	}
	if rec := f.do(t, "GET", "/api/tasks/"+id+"/execution", "", nil); rec.Code != 500 {
		t.Fatalf("usage failure: %d", rec.Code)
	}
	if _, err := s.DB.Exec(`CREATE TRIGGER fail_create BEFORE INSERT ON tasks BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(store.TaskInput{RepoID: repo.ID, Title: "Another", ReviewModel: "review-model"})
	if rec := f.do(t, "POST", "/api/tasks", string(body), nil); rec.Code != 500 {
		t.Fatalf("creation failure: %d", rec.Code)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []struct{ method, path, body string }{
		{"GET", "/api/repos", ""}, {"GET", "/api/tasks/" + id + "/execution", ""}, {"POST", "/api/tasks/preview", string(body)},
	} {
		if rec := f.do(t, endpoint.method, endpoint.path, endpoint.body, nil); rec.Code != 500 {
			t.Fatalf("%s: %d", endpoint.path, rec.Code)
		}
	}
}
func runLocalRegistrationTest(t *testing.T, f *fixture, path string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", path}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
	body, _ := json.Marshal(store.Repository{Name: "example", Path: path, Base: "main", Verify: []string{"true"}})
	rec := f.do(t, "POST", "/api/repos", string(body), nil)
	if rec.Code != 200 {
		t.Fatalf("register: %d %s", rec.Code, rec.Body)
	}
	var repo store.Repository
	if err := json.Unmarshal(rec.Body.Bytes(), &repo); err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(store.TaskInput{RepoID: repo.ID, Title: "Example", Description: "Small change", ReviewModel: "review-model"})
	if rec := f.do(t, "POST", "/api/tasks/preview", string(input), nil); rec.Code != 400 {
		t.Fatalf("observe-only: %d %s", rec.Code, rec.Body)
	}

	repo.LocalRuns = true
	body, _ = json.Marshal(repo)
	if rec := f.do(t, "PUT", "/api/repos/"+repo.ID, string(body), nil); rec.Code != 200 {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(t, "POST", "/api/tasks/preview", string(input), nil); rec.Code != 200 {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body)
	}
	var requests int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM task_requests`).Scan(&requests); err != nil || requests != 0 {
		t.Fatalf("preview wrote a task: %d %v", requests, err)
	}
	rec = f.do(t, "POST", "/api/tasks", string(input), nil)
	if rec.Code != 201 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if rec := f.do(t, "GET", "/api/tasks/"+created.ID+"/execution", "", nil); rec.Code != 200 {
		t.Fatalf("execution: %d %s", rec.Code, rec.Body)
	}
}

func TestNewTasksRequireAReviewerAndPreviewResolvedModels(t *testing.T) {
	f, s, repo := localFixture(t)
	for _, reviewer := range []string{"", "Author-Model", strings.Repeat("x", 201)} {
		body, _ := json.Marshal(store.TaskInput{RepoID: repo.ID, Title: "Example", Model: "author-model", ReviewModel: reviewer})
		for _, path := range []string{"/api/tasks/preview", "/api/tasks"} {
			if rec := f.do(t, "POST", path, string(body), nil); rec.Code != 400 {
				t.Fatalf("invalid reviewer %q accepted: %d %s", reviewer, rec.Code, rec.Body)
			}
		}
	}
	repo.Roles.Design.Model, repo.Roles.Code.Model, repo.Roles.Review.Model = "design-model", "author-model", "review-model"
	if _, err := s.SaveRepository(repo); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(store.TaskInput{RepoID: repo.ID, Title: "Example"})
	rec := f.do(t, "POST", "/api/tasks/preview", string(body), nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"review_model":"review-model"`) ||
		!strings.Contains(rec.Body.String(), `"design_model":"design-model"`) ||
		!strings.Contains(rec.Body.String(), `"code_model":"author-model"`) ||
		!strings.Contains(rec.Body.String(), `"name":"Mimir"`) {
		t.Fatalf("model defaults missing: %d %s", rec.Code, rec.Body)
	}
}

func TestLocalTaskDetailsIncludeConfiguredRoleMetadata(t *testing.T) {
	f, s, repo := localFixture(t)
	repo.Roles.Design.Name = "Planner"
	repo.Roles.Design.Avatar = "freya"
	if _, err := s.SaveRepository(repo); err != nil {
		t.Fatal(err)
	}
	id, err := s.CreateRequest(store.TaskInput{RepoID: repo.ID, Title: "Example", ReviewModel: "review-model"})
	if err != nil {
		t.Fatal(err)
	}
	rec := f.do(t, "GET", "/api/tasks/"+id, "", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"name":"Planner"`) || !strings.Contains(rec.Body.String(), `"avatar":"freya"`) || !strings.Contains(rec.Body.String(), `"roles"`) {
		t.Fatalf("configured roles missing from task details: %d %s", rec.Code, rec.Body)
	}
}
