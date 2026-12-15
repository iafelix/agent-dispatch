package api

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/iafelix/agent-dispatch/internal/diff"
	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/store"
	"github.com/iafelix/agent-dispatch/internal/worktree"
)

// Built at run time so the file holds no token-like literal for secret scanners.
var testToken = strings.Repeat("t0k3", 8)

type fixture struct {
	db   *sql.DB
	h    http.Handler
	pipe *pipeline.Pipeline
	task string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.DB.Exec(`INSERT INTO repos(id, name) VALUES('r1','example-org/example-repo')`); err != nil {
		t.Fatal(err)
	}
	p := pipeline.New(st.DB)
	task, err := p.CreateTask("r1", "Add example feature")
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{db: st.DB, h: New(p, testToken).Handler(), pipe: p, task: task}
}

func (f *fixture) do(t *testing.T, method, path, body string, mod func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Authorization", "Bearer "+testToken)
	if mod != nil {
		mod(req)
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec
}

func TestRequestsWithoutAValidTokenAreRefused(t *testing.T) {
	f := newFixture(t)
	for name, mod := range map[string]func(*http.Request){
		"missing":      func(r *http.Request) { r.Header.Del("Authorization") },
		"wrong":        func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") },
		"wrong scheme": func(r *http.Request) { r.Header.Set("Authorization", "Basic "+testToken) },
		"empty bearer": func(r *http.Request) { r.Header.Set("Authorization", "Bearer ") },
		"query param":  func(r *http.Request) { r.Header.Del("Authorization"); r.URL.RawQuery = "token=" + testToken },
	} {
		if rec := f.do(t, "GET", "/api/tasks", "", mod); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d", name, rec.Code)
		}
	}
	if rec := f.do(t, "GET", "/api/tasks", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("valid token: status = %d", rec.Code)
	}
}

func TestUnknownHostsAreRefusedToBlockDNSRebinding(t *testing.T) {
	f := newFixture(t)
	for _, host := range []string{"evil.example.com", "127.0.0.1.evil.example.com", "192.168.1.5:8080", ""} {
		rec := f.do(t, "GET", "/api/tasks", "", func(r *http.Request) { r.Host = host })
		if rec.Code != http.StatusForbidden {
			t.Errorf("host %q: status = %d", host, rec.Code)
		}
	}
	for _, host := range []string{"localhost:8080", "127.0.0.1:1", "[::1]:8080", "localhost"} {
		if rec := f.do(t, "GET", "/api/tasks", "", func(r *http.Request) { r.Host = host }); rec.Code != http.StatusOK {
			t.Errorf("host %q: status = %d", host, rec.Code)
		}
	}
}

func TestCrossOriginRequestsAreRefused(t *testing.T) {
	f := newFixture(t)
	cross := func(r *http.Request) { r.Header.Set("Origin", "https://evil.example.com") }
	if rec := f.do(t, "GET", "/api/tasks", "", cross); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin status = %d", rec.Code)
	}
	same := func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:8080") }
	if rec := f.do(t, "GET", "/api/tasks", "", same); rec.Code != http.StatusOK {
		t.Fatalf("same-origin status = %d", rec.Code)
	}
}

func TestResponsesCarrySecurityHeadersAndNoCORS(t *testing.T) {
	rec := newFixture(t).do(t, "GET", "/api/tasks", "", nil)
	h := rec.Header()
	if h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" ||
		h.Get("Content-Security-Policy") != "default-src 'none'" || h.Get("Content-Type") != "application/json" {
		t.Fatalf("headers = %v", h)
	}
	if h.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("no CORS header may be sent")
	}
}

func TestListTasks(t *testing.T) {
	f := newFixture(t)
	rec := f.do(t, "GET", "/api/tasks", "", nil)
	var got []pipeline.TaskRow
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got) != 1 || got[0].ID != f.task {
		t.Fatalf("body = %s, err = %v", rec.Body, err)
	}
}

func TestListTasksIsAnEmptyArrayNotNull(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "d.db"))
	defer st.Close()
	h := New(pipeline.New(st.DB), testToken).Handler()
	req := httptest.NewRequest("GET", "/api/tasks", nil)
	req.Host = "localhost"
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("body = %q", rec.Body)
	}
}

func TestGetTaskReturnsTheTaskAndItsVersions(t *testing.T) {
	f := newFixture(t)
	f.pipe.AddVersionBy(f.task, pipeline.StageIntake, pipeline.ActorUser, `{"goal":"x"}`)
	rec := f.do(t, "GET", "/api/tasks/"+f.task, "", nil)
	var got struct {
		Task     pipeline.TaskRow      `json:"task"`
		Versions []pipeline.VersionRow `json:"versions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Task.ID != f.task || len(got.Versions) != 1 {
		t.Fatalf("body = %s, err = %v", rec.Body, err)
	}
	if got.Versions[0].Actor != pipeline.ActorUser {
		t.Fatalf("version actor = %q", got.Versions[0].Actor)
	}
	if rec := f.do(t, "GET", "/api/tasks/ghost", "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown task status = %d", rec.Code)
	}
}

func TestGetTaskReportsMissingLocalRepositoryMetadata(t *testing.T) {
	f := newFixture(t)
	server := New(f.pipe, testToken)
	server.LocalStore = &store.Store{DB: f.db}
	f.h = server.Handler()
	rec := f.do(t, "GET", "/api/tasks/"+f.task, "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing repository metadata: %d %s", rec.Code, rec.Body)
	}
}

func TestVersionActorIsAvailableInTheApprovalsAPI(t *testing.T) {
	f := newFixture(t)
	f.pipe.AddVersionBy(f.task, pipeline.StageDesign, pipeline.ActorMimir, `{}`)
	var got []pipeline.VersionRow
	if err := json.Unmarshal(f.do(t, "GET", "/api/approvals", "", nil).Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Actor != pipeline.ActorMimir {
		t.Fatalf("approvals = %+v", got)
	}
}

func TestApprovalsInboxAndApprove(t *testing.T) {
	f := newFixture(t)
	v, _ := f.pipe.AddVersion(f.task, pipeline.StageIntake, `{}`)
	var inbox []pipeline.VersionRow
	json.Unmarshal(f.do(t, "GET", "/api/approvals", "", nil).Body.Bytes(), &inbox)
	if len(inbox) != 1 || inbox[0].TaskID != f.task {
		t.Fatalf("inbox = %+v", inbox)
	}
	path := "/api/tasks/" + f.task + "/stages/intake/versions/" + itoa(v) + "/approve"
	if rec := f.do(t, "POST", path, "", nil); rec.Code != http.StatusOK {
		t.Fatalf("approve status = %d: %s", rec.Code, rec.Body)
	}
	json.Unmarshal(f.do(t, "GET", "/api/approvals", "", nil).Body.Bytes(), &inbox)
	if len(inbox) != 0 {
		t.Fatalf("inbox after approve = %+v", inbox)
	}
	if rec := f.do(t, "POST", path, "", nil); rec.Code != http.StatusOK && rec.Code != http.StatusConflict {
		t.Fatalf("second approve status = %d", rec.Code)
	}
}

func TestApproveConflictsAndBadInput(t *testing.T) {
	f := newFixture(t)
	v1, _ := f.pipe.AddVersion(f.task, pipeline.StageIntake, `{}`)
	f.pipe.AddVersion(f.task, pipeline.StageIntake, `{"edited":true}`)
	base := "/api/tasks/" + f.task + "/stages/"
	for name, c := range map[string]struct {
		path string
		want int
	}{
		"old version":    {base + "intake/versions/" + itoa(v1) + "/approve", http.StatusConflict},
		"unknown stage":  {base + "bogus/versions/1/approve", http.StatusBadRequest},
		"bad version":    {base + "intake/versions/abc/approve", http.StatusBadRequest},
		"zero version":   {base + "intake/versions/0/approve", http.StatusBadRequest},
		"unknown task":   {"/api/tasks/ghost/stages/intake/versions/1/approve", http.StatusConflict},
		"missing method": {base + "intake/versions/1/approve", http.StatusMethodNotAllowed},
	} {
		method := "POST"
		if name == "missing method" {
			method = "GET"
		}
		if rec := f.do(t, method, c.path, "", nil); rec.Code != c.want {
			t.Errorf("%s: status = %d, want %d (%s)", name, rec.Code, c.want, rec.Body)
		}
	}
}

func TestApproveRefusesAStaleVersion(t *testing.T) {
	f := newFixture(t)
	vi, _ := f.pipe.AddVersion(f.task, pipeline.StageIntake, `{}`)
	f.pipe.Approve(f.task, pipeline.StageIntake, vi, "me")
	vd, _ := f.pipe.AddVersion(f.task, pipeline.StageDesign, `{}`)
	f.pipe.AddVersion(f.task, pipeline.StageIntake, `{"edited":true}`)
	rec := f.do(t, "POST", "/api/tasks/"+f.task+"/stages/design/versions/"+itoa(vd)+"/approve", "", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "stale") {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
}

func TestOversizedBodiesAreRefused(t *testing.T) {
	f := newFixture(t)
	v, _ := f.pipe.AddVersion(f.task, pipeline.StageIntake, `{}`)
	big := strings.Repeat("x", maxBodyBytes+10)
	rec := f.do(t, "POST", "/api/tasks/"+f.task+"/stages/intake/versions/"+itoa(v)+"/approve", big, nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestUnknownRoutesAre404(t *testing.T) {
	if rec := newFixture(t).do(t, "GET", "/api/nothing", "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestLoadOrCreateToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	first, err := LoadOrCreateToken(path)
	if err != nil || len(first) < 32 {
		t.Fatalf("token = %q, err = %v", first, err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", info.Mode().Perm())
	}
	second, err := LoadOrCreateToken(path)
	if err != nil || second != first {
		t.Fatalf("second = %q, err = %v", second, err)
	}
}

func TestLoadOrCreateTokenRefusesUnsafeFiles(t *testing.T) {
	dir := t.TempDir()
	loose := filepath.Join(dir, "loose")
	if err := os.WriteFile(loose, []byte(testToken), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateToken(loose); err == nil {
		t.Fatal("a group- or world-readable token file must be refused")
	}
	short := filepath.Join(dir, "short")
	if err := os.WriteFile(short, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateToken(short); err == nil {
		t.Fatal("a short token must be refused")
	}
}

func TestValidateLoopbackAddr(t *testing.T) {
	for _, ok := range []string{"127.0.0.1:8080", "localhost:0", "[::1]:9000"} {
		if err := ValidateLoopbackAddr(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"0.0.0.0:8080", ":8080", "192.168.1.5:80", "example.com:80", "localhost", "127.0.0.1:notaport"} {
		if err := ValidateLoopbackAddr(bad); err == nil {
			t.Errorf("%s: expected error", bad)
		}
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

func (f *fixture) action(t *testing.T, stage string, version int, action, body string) *httptest.ResponseRecorder {
	t.Helper()
	return f.do(t, "POST", "/api/tasks/"+f.task+"/stages/"+stage+"/versions/"+itoa(version)+"/"+action, body, nil)
}

func TestRejectEndpoint(t *testing.T) {
	f := newFixture(t)
	v, _ := f.pipe.AddVersion(f.task, pipeline.StageIntake, `{}`)
	if rec := f.action(t, "intake", v, "reject", `{"reason":"  "}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty reason: %d", rec.Code)
	}
	if rec := f.action(t, "intake", v, "reject", `not json`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad body: %d", rec.Code)
	}
	if rec := f.action(t, "intake", v, "reject", `{"reason":"out of scope","extra":1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", rec.Code)
	}
	if rec := f.action(t, "intake", v, "reject", `{"reason":"out of scope"}`); rec.Code != http.StatusOK {
		t.Fatalf("reject: %d %s", rec.Code, rec.Body)
	}
	if rec := f.action(t, "intake", v, "approve", ""); rec.Code != http.StatusConflict {
		t.Fatalf("approve after reject: %d", rec.Code)
	}
	if rec := f.action(t, "intake", v, "reject", `{"reason":"again"}`); rec.Code != http.StatusConflict {
		t.Fatalf("second reject: %d", rec.Code)
	}
	if st, _ := f.pipe.State(f.task); st != pipeline.StateBlocked {
		t.Fatalf("state = %s", st)
	}
}

func TestRequestChangesEndpointAndTheRevisionCap(t *testing.T) {
	f := newFixture(t)
	for i := 0; i < pipeline.MaxRevisions; i++ {
		v, _ := f.pipe.AddVersion(f.task, pipeline.StageDesign, `{}`)
		if rec := f.action(t, "design", v, "request-changes", `{"comment":"again"}`); rec.Code != http.StatusOK {
			t.Fatalf("round %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	v, _ := f.pipe.AddVersion(f.task, pipeline.StageDesign, `{}`)
	rec := f.action(t, "design", v, "request-changes", `{"comment":"again"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "by hand") {
		t.Fatalf("over the cap: %d %s", rec.Code, rec.Body)
	}
	if rec := f.action(t, "design", v, "request-changes", `{}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing comment: %d", rec.Code)
	}
}

func TestEditEndpointCreatesANewVersion(t *testing.T) {
	f := newFixture(t)
	v, _ := f.pipe.AddVersion(f.task, pipeline.StageIntake, `{"a":1}`)
	rec := f.action(t, "intake", v, "edit", `{"output":{"a":2}}`)
	var got struct {
		Version int `json:"version"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Version != v+1 {
		t.Fatalf("edit: %d %s", rec.Code, rec.Body)
	}
	rows, _ := f.pipe.Versions(f.task)
	if rows[1].Output != `{"a":2}` || rows[1].EditedBy == "" {
		t.Fatalf("rows = %+v", rows)
	}
	if rec := f.action(t, "intake", v, "edit", `{"output":{"a":3}}`); rec.Code != http.StatusConflict {
		t.Fatalf("editing an old version: %d", rec.Code)
	}
	if rec := f.action(t, "intake", got.Version, "edit", `{"output":"not an object"}`); rec.Code != http.StatusOK {
		t.Fatalf("any JSON value is allowed: %d", rec.Code)
	}
	if rec := f.action(t, "intake", got.Version+1, "edit", `{}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing output: %d", rec.Code)
	}
}

func TestActionBodiesAreCapped(t *testing.T) {
	f := newFixture(t)
	v, _ := f.pipe.AddVersion(f.task, pipeline.StageIntake, `{}`)
	big := `{"reason":"` + strings.Repeat("x", maxBodyBytes) + `"}`
	if rec := f.action(t, "intake", v, "reject", big); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d", rec.Code)
	}
}

// stream opens /api/events on a real server and returns a channel of raw lines.
func (f *fixture) stream(t *testing.T, lastID string, s *Server) (<-chan string, func()) {
	t.Helper()
	srv := httptest.NewServer(s.Handler())
	req, _ := http.NewRequest("GET", srv.URL+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	ctx, cancel := context.WithCancel(context.Background())
	resp, err := http.DefaultClient.Do(req.WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("status = %d, type = %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	return lines, func() { cancel(); resp.Body.Close(); srv.Close() }
}

func waitFor(t *testing.T, lines <-chan string, prefix string) string {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatalf("stream closed while waiting for %q", prefix)
			}
			if strings.HasPrefix(l, prefix) {
				return l
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %q", prefix)
		}
	}
}

func fastServer(f *fixture) *Server {
	s := New(f.pipe, testToken)
	s.PollInterval = 20 * time.Millisecond
	s.Heartbeat = 60 * time.Millisecond
	return s
}

func TestEventsRequireAToken(t *testing.T) {
	f := newFixture(t)
	rec := f.do(t, "GET", "/api/events", "", func(r *http.Request) { r.Header.Del("Authorization") })
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestEventsStreamNewChangesWithoutOutput(t *testing.T) {
	f := newFixture(t)
	lines, closeStream := f.stream(t, "", fastServer(f))
	defer closeStream()
	waitFor(t, lines, ": connected")
	f.pipe.AddVersion(f.task, pipeline.StageIntake, `{"secret":"do-not-leak"}`)
	waitFor(t, lines, "event: version.created")
	data := waitFor(t, lines, "data: ")
	if !strings.Contains(data, f.task) || strings.Contains(data, "do-not-leak") {
		t.Fatalf("data = %s", data)
	}
}

func TestEventsDoNotReplayHistoryWithoutLastEventID(t *testing.T) {
	f := newFixture(t) // creating the task already logged an event
	lines, closeStream := f.stream(t, "", fastServer(f))
	defer closeStream()
	waitFor(t, lines, ": connected")
	f.pipe.AddVersion(f.task, pipeline.StageIntake, `{}`)
	first := waitFor(t, lines, "event: ")
	if first != "event: version.created" {
		t.Fatalf("replayed old history: %s", first)
	}
}

func TestEventsResumeFromLastEventID(t *testing.T) {
	f := newFixture(t)
	f.pipe.AddVersion(f.task, pipeline.StageIntake, `{}`)
	evs, _ := f.pipe.EventsSince(0, 100)
	lines, closeStream := f.stream(t, strconv.FormatInt(evs[len(evs)-2].ID, 10), fastServer(f))
	defer closeStream()
	waitFor(t, lines, "id: "+strconv.FormatInt(evs[len(evs)-1].ID, 10))
}

func TestEventsSendHeartbeats(t *testing.T) {
	f := newFixture(t)
	lines, closeStream := f.stream(t, "", fastServer(f))
	defer closeStream()
	waitFor(t, lines, ": ping")
}

func TestEventsRejectABadLastEventID(t *testing.T) {
	f := newFixture(t)
	rec := f.do(t, "GET", "/api/events", "", func(r *http.Request) { r.Header.Set("Last-Event-ID", "abc") })
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
}

func closedFixture(t *testing.T) *fixture {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	p := pipeline.New(st.DB)
	f := &fixture{h: New(p, testToken).Handler(), pipe: p, task: "t1"}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestDatabaseFailureIsA500WithoutDetails(t *testing.T) {
	f := closedFixture(t)
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/tasks", ""},
		{"GET", "/api/tasks/t1", ""},
		{"GET", "/api/tasks/t1/diff", ""},
		{"GET", "/api/approvals", ""},
		{"GET", "/api/events", ""},
		{"POST", "/api/tasks/t1/stages/intake/versions/1/approve", ""},
		{"POST", "/api/tasks/t1/stages/intake/versions/1/reject", `{"reason":"x"}`},
		{"POST", "/api/tasks/t1/stages/intake/versions/1/request-changes", `{"comment":"x"}`},
		{"POST", "/api/tasks/t1/stages/intake/versions/1/edit", `{"output":{}}`},
	} {
		rec := f.do(t, c.method, c.path, c.body, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("%s %s: status = %d", c.method, c.path, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "sql") || strings.Contains(rec.Body.String(), "closed") {
			t.Errorf("%s %s leaks internals: %s", c.method, c.path, rec.Body)
		}
	}
}

func TestActionsRejectBadJSONBodies(t *testing.T) {
	f := newFixture(t)
	v, _ := f.pipe.AddVersion(f.task, pipeline.StageIntake, `{}`)
	for _, action := range []string{"reject", "request-changes", "edit"} {
		if rec := f.action(t, "intake", v, action, `not json`); rec.Code != http.StatusBadRequest {
			t.Errorf("%s with a bad body: %d", action, rec.Code)
		}
		if rec := f.action(t, "intake", v, action, `{"unknown":1}`); rec.Code != http.StatusBadRequest {
			t.Errorf("%s with an unknown field: %d", action, rec.Code)
		}
		if rec := f.action(t, "bogus", v, action, `{}`); rec.Code != http.StatusBadRequest {
			t.Errorf("%s with a bad stage: %d", action, rec.Code)
		}
	}
	if rec := f.action(t, "intake", v, "request-changes", `{"comment":" "}`); rec.Code != http.StatusBadRequest {
		t.Errorf("blank comment: %d", rec.Code)
	}
}

func TestResolvedAndStaleActionsAreConflicts(t *testing.T) {
	f := newFixture(t)
	v, _ := f.pipe.AddVersion(f.task, pipeline.StageIntake, `{}`)
	f.action(t, "intake", v, "request-changes", `{"comment":"fix"}`)
	for action, body := range map[string]string{"reject": `{"reason":"x"}`, "request-changes": `{"comment":"x"}`} {
		if rec := f.action(t, "intake", v, action, body); rec.Code != http.StatusConflict {
			t.Errorf("%s on a version already sent back: %d", action, rec.Code)
		}
	}
}

func TestGetTaskWithoutVersionsHasAnEmptyList(t *testing.T) {
	f := newFixture(t)
	rec := f.do(t, "GET", "/api/tasks/"+f.task, "", nil)
	if !strings.Contains(rec.Body.String(), `"versions":[]`) {
		t.Fatalf("body = %s", rec.Body)
	}
}

func TestApprovalsAreAnEmptyArrayNotNull(t *testing.T) {
	rec := newFixture(t).do(t, "GET", "/api/approvals", "", nil)
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("body = %q", rec.Body)
	}
}

func TestLoadOrCreateTokenReportsFileSystemErrors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "afile")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateToken(filepath.Join(file, "token")); err == nil {
		t.Error("a path below a regular file must fail")
	}
	if _, err := LoadOrCreateToken(filepath.Join(dir, "missing-dir", "token")); err == nil {
		t.Error("a missing directory must fail")
	}
	sub := filepath.Join(dir, "adir")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateToken(sub); err == nil {
		t.Error("a directory is not a token file")
	}
}

func TestGetTaskReportsAFailureReadingVersions(t *testing.T) {
	f := newFixture(t)
	if _, err := f.db.Exec(`ALTER TABLE stage_versions RENAME TO stage_versions_hidden`); err != nil {
		t.Fatal(err)
	}
	if rec := f.do(t, "GET", "/api/tasks/"+f.task, "", nil); rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestFinishMapsInvalidInputToBadRequest(t *testing.T) {
	rec := httptest.NewRecorder()
	finish(rec, fmt.Errorf("%w: a detail", pipeline.ErrInvalidInput), nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "a detail") {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
}

func TestLoadOrCreateTokenReportsARandomSourceFailure(t *testing.T) {
	old := randRead
	randRead = func([]byte) (int, error) { return 0, errors.New("no entropy") }
	t.Cleanup(func() { randRead = old })
	path := filepath.Join(t.TempDir(), "token")
	if _, err := LoadOrCreateToken(path); err == nil {
		t.Fatal("expected error")
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("no token file may be left behind")
	}
}

// bareWriter is a ResponseWriter that cannot flush, like a proxy that buffers responses.
type bareWriter struct{ header http.Header }

func (b *bareWriter) Header() http.Header         { return b.header }
func (b *bareWriter) Write(p []byte) (int, error) { return len(p), nil }
func (b *bareWriter) WriteHeader(int)             {}

func TestEventsNeedAWriterThatCanFlush(t *testing.T) {
	f := newFixture(t)
	s := New(f.pipe, testToken)
	req := httptest.NewRequest("GET", "/api/events", nil)
	w := &bareWriter{header: http.Header{}}
	s.events(w, req)
}

// breakingWriter accepts the headers and then fails every write, like a client that went away.
type breakingWriter struct {
	header http.Header
	writes int
}

func (b *breakingWriter) Header() http.Header { return b.header }
func (b *breakingWriter) WriteHeader(int)     {}
func (b *breakingWriter) Flush()              {}
func (b *breakingWriter) Write(p []byte) (int, error) {
	b.writes++
	if b.writes > 1 {
		return 0, errors.New("broken pipe")
	}
	return len(p), nil
}

func TestEventsStopWhenTheClientStopsReading(t *testing.T) {
	f := newFixture(t)
	s := fastServer(f)
	w := &breakingWriter{header: http.Header{}}
	req := httptest.NewRequest("GET", "/api/events", nil).WithContext(context.Background())
	req.Header.Set("Last-Event-ID", "0")
	done := make(chan struct{})
	go func() { s.events(w, req); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream kept running after a failed write")
	}
}

func TestEventsStopWhenTheDatabaseFails(t *testing.T) {
	f := newFixture(t)
	s := fastServer(f)
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/events", nil)
	if _, err := f.db.Exec(`ALTER TABLE events RENAME TO events_hidden`); err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Last-Event-ID", "0")
	done := make(chan struct{})
	go func() { s.events(w, req); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream kept running after a database failure")
	}
}

func (f *fixture) diff(t *testing.T, stage string, version int) *httptest.ResponseRecorder {
	t.Helper()
	return f.do(t, "GET", "/api/tasks/"+f.task+"/stages/"+stage+"/versions/"+itoa(version)+"/diff", "", nil)
}

type diffBody struct {
	From    int       `json:"from"`
	To      int       `json:"to"`
	Added   int       `json:"added"`
	Removed int       `json:"removed"`
	Ops     []diff.Op `json:"ops"`
}

func TestDiffAgainstThePreviousVersion(t *testing.T) {
	f := newFixture(t)
	f.pipe.AddVersion(f.task, pipeline.StageIntake, `{"goal":"a","size":1}`)
	v2, _ := f.pipe.AddVersion(f.task, pipeline.StageIntake, `{"goal":"b","size":1}`)
	rec := f.diff(t, "intake", v2)
	var got diffBody
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if got.From != 1 || got.To != 2 || got.Added != 1 || got.Removed != 1 {
		t.Fatalf("diff = %+v", got)
	}
	var changed []string
	for _, op := range got.Ops {
		if op.Kind != diff.Equal {
			changed = append(changed, string(op.Kind)+op.Text)
		}
	}
	if strings.Join(changed, "|") != `del  "goal": "a",|add  "goal": "b",` {
		t.Fatalf("changed lines = %q", changed)
	}
}

func TestDiffOfTheFirstVersionIsAllAdditions(t *testing.T) {
	f := newFixture(t)
	v, _ := f.pipe.AddVersion(f.task, pipeline.StageIntake, `{"goal":"a"}`)
	var got diffBody
	json.Unmarshal(f.diff(t, "intake", v).Body.Bytes(), &got)
	if got.From != 0 || got.Removed != 0 || got.Added != len(got.Ops) || got.Added == 0 {
		t.Fatalf("diff = %+v", got)
	}
}

func TestDiffErrors(t *testing.T) {
	f := newFixture(t)
	f.pipe.AddVersion(f.task, pipeline.StageIntake, `{}`)
	if rec := f.diff(t, "intake", 9); rec.Code != http.StatusNotFound {
		t.Errorf("unknown version: %d", rec.Code)
	}
	if rec := f.diff(t, "bogus", 1); rec.Code != http.StatusBadRequest {
		t.Errorf("bad stage: %d", rec.Code)
	}
	if rec := f.do(t, "GET", "/api/tasks/ghost/stages/intake/versions/1/diff", "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown task: %d", rec.Code)
	}
	if rec := f.do(t, "POST", "/api/tasks/"+f.task+"/stages/intake/versions/1/diff", "", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("wrong method: %d", rec.Code)
	}
}

func TestDiffRefusesOutputsTooLargeToCompare(t *testing.T) {
	f := newFixture(t)
	items := make([]string, diff.MaxLines+1)
	big, _ := json.Marshal(items)
	v, _ := f.pipe.AddVersion(f.task, pipeline.StageIntake, string(big))
	rec := f.diff(t, "intake", v)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "too large") {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
}

func TestDiffReportsADatabaseFailure(t *testing.T) {
	f := newFixture(t)
	v, _ := f.pipe.AddVersion(f.task, pipeline.StageIntake, `{}`)
	f.db.Exec(`ALTER TABLE stage_versions RENAME TO hidden`)
	if rec := f.diff(t, "intake", v); rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestDiffReportsAFailureReadingThePreviousVersion(t *testing.T) {
	f := newFixture(t)
	f.pipe.AddVersion(f.task, pipeline.StageIntake, `{}`)
	v2, _ := f.pipe.AddVersion(f.task, pipeline.StageIntake, `{"a":1}`)
	f.db.Exec(`DELETE FROM stage_versions WHERE version = 1`)
	if rec := f.diff(t, "intake", v2); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestDiffShowsStoredTextThatIsNotJSONUnchanged(t *testing.T) {
	f := newFixture(t)
	// The pipeline validates outputs, so this row can only come from a manual edit of the database.
	if _, err := f.db.Exec(`INSERT INTO stage_versions(task_id, stage, version, output) VALUES (?, 'intake', 1, 'not json')`, f.task); err != nil {
		t.Fatal(err)
	}
	var got diffBody
	rec := f.diff(t, "intake", 1)
	if json.Unmarshal(rec.Body.Bytes(), &got) != nil || len(got.Ops) != 1 || got.Ops[0].Text != "not json" {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
}

func uiFixture(t *testing.T) (http.Handler, *Server) {
	t.Helper()
	f := newFixture(t)
	s := New(f.pipe, testToken)
	s.UI = fstest.MapFS{
		"index.html":    {Data: []byte("<!doctype html><title>ui</title>")},
		"assets/app.js": {Data: []byte("console.log('app')")},
	}
	return s.Handler(), s
}

func getUI(h http.Handler, method, path, host string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestUIIsServedWithoutATokenAndWithAStrictPolicy(t *testing.T) {
	h, _ := uiFixture(t)
	rec := getUI(h, "GET", "/", "127.0.0.1:7878")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<title>ui</title>") {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src 'self'", "style-src 'self'", "connect-src 'self'", "frame-ancestors 'none'", "base-uri 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("policy %q is missing %q", csp, want)
		}
	}
	if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") || strings.Contains(csp, "*") {
		t.Errorf("policy is too loose: %q", csp)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
		rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("headers = %v", rec.Header())
	}
}

func TestUIAssetsAreServed(t *testing.T) {
	h, _ := uiFixture(t)
	rec := getUI(h, "GET", "/assets/app.js", "localhost:7878")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "console.log") {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec.Header().Get("Content-Security-Policy") == "" {
		t.Error("assets carry the policy too")
	}
	if getUI(h, "HEAD", "/", "localhost").Code != http.StatusOK {
		t.Error("HEAD must work")
	}
}

func TestUIRefusesUnknownHostsAndMethodsAndPaths(t *testing.T) {
	h, _ := uiFixture(t)
	if rec := getUI(h, "GET", "/", "evil.example.com"); rec.Code != http.StatusForbidden {
		t.Errorf("foreign host: %d", rec.Code)
	}
	rec := getUI(h, "POST", "/", "127.0.0.1")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST: %d, Allow = %q", rec.Code, rec.Header().Get("Allow"))
	}
	if rec := getUI(h, "GET", "/missing.js", "127.0.0.1"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown path: %d", rec.Code)
	}
}

func TestAPIStillNeedsATokenNextToTheUI(t *testing.T) {
	h, _ := uiFixture(t)
	if rec := getUI(h, "GET", "/api/tasks", "127.0.0.1"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestUIExplainsWhenItIsNotBuilt(t *testing.T) {
	f := newFixture(t)
	s := New(f.pipe, testToken)
	s.UI = fstest.MapFS{".gitkeep": {Data: nil}}
	rec := getUI(s.Handler(), "GET", "/", "127.0.0.1")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "npm run build") {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
}

func TestNoUIMeansNothingIsServedOutsideTheAPI(t *testing.T) {
	f := newFixture(t)
	if rec := getUI(New(f.pipe, testToken).Handler(), "GET", "/", "127.0.0.1"); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
}

type fakeDiffer struct {
	result worktree.DiffResult
	err    error
	path   string
}

func (f *fakeDiffer) Diff(_ context.Context, path string) (worktree.DiffResult, error) {
	f.path = path
	return f.result, f.err
}

func codeDiffFixture(t *testing.T, d Differ) *fixture {
	t.Helper()
	f := newFixture(t)
	s := New(f.pipe, testToken)
	s.Worktrees = d
	f.h = s.Handler()
	if err := f.pipe.SetWorktree(f.task, "task/abc", "/data/worktrees/abc"); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestTaskCodeDiff(t *testing.T) {
	d := &fakeDiffer{result: worktree.DiffResult{Files: []string{"a.go"}, Patch: "diff --git a/a.go b/a.go\n", Truncated: true}}
	f := codeDiffFixture(t, d)
	rec := f.do(t, "GET", "/api/tasks/"+f.task+"/diff", "", nil)
	var got struct {
		Branch    string   `json:"branch"`
		Files     []string `json:"files"`
		Patch     string   `json:"patch"`
		Truncated bool     `json:"truncated"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if got.Branch != "task/abc" || got.Files[0] != "a.go" || !got.Truncated || !strings.HasPrefix(got.Patch, "diff --git") {
		t.Fatalf("got = %+v", got)
	}
	if d.path != "/data/worktrees/abc" {
		t.Fatalf("the server must pass its own recorded path, got %q", d.path)
	}
	if strings.Contains(rec.Body.String(), "/data/worktrees") {
		t.Fatal("the worktree path must not be sent to the client")
	}
}

func TestTaskCodeDiffErrors(t *testing.T) {
	f := codeDiffFixture(t, &fakeDiffer{})
	if rec := f.do(t, "GET", "/api/tasks/ghost/diff", "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown task: %d", rec.Code)
	}
	plain := newFixture(t)
	s := New(plain.pipe, testToken)
	s.Worktrees = &fakeDiffer{}
	plain.h = s.Handler()
	if rec := plain.do(t, "GET", "/api/tasks/"+plain.task+"/diff", "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("task without a worktree: %d", rec.Code)
	}
	noDiffer := newFixture(t)
	noDiffer.pipe.SetWorktree(noDiffer.task, "b", "/p")
	if rec := noDiffer.do(t, "GET", "/api/tasks/"+noDiffer.task+"/diff", "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("no diff support configured: %d", rec.Code)
	}
	failing := codeDiffFixture(t, &fakeDiffer{err: errors.New("git exploded: /secret/path")})
	rec := failing.do(t, "GET", "/api/tasks/"+failing.task+"/diff", "", nil)
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "secret") {
		t.Errorf("a diff failure is a 500 without details: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(t, "POST", "/api/tasks/"+f.task+"/diff", "", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("wrong method: %d", rec.Code)
	}
}
