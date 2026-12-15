// Package api is the local HTTP API. It binds to loopback, needs a bearer
// token, and refuses unexpected Host and Origin headers.
package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/iafelix/agent-dispatch/internal/diff"
	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/publish"
	"github.com/iafelix/agent-dispatch/internal/store"
	"github.com/iafelix/agent-dispatch/internal/worktree"
)

const (
	maxBodyBytes  = 1 << 20
	minTokenChars = 32
	tokenBytes    = 32
	tokenFileMode = 0o600
	approverName  = "local user"

	defaultPollInterval = 500 * time.Millisecond
	defaultHeartbeat    = 15 * time.Second
	eventBatch          = 100
)

var loopbackHosts = map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true}

// randRead is a variable so a test can force the failure of the system random source.
var randRead = rand.Read

// Differ returns the changes a task made in its worktree.
type Differ interface {
	Diff(ctx context.Context, path string) (worktree.DiffResult, error)
}

// Server serves the API over a pipeline.
type Server struct {
	pipe  *pipeline.Pipeline
	token string
	// LocalStore enables explicit repository registration and local task execution.
	LocalStore *store.Store
	// Worktrees produces the code diff of a task. When nil, task diffs are not available.
	Worktrees Differ
	// Publisher pushes approved task branches and opens pull requests. When nil, publishing is unavailable.
	Publisher *publish.Publisher
	// UI is the built web UI. When nil, nothing is served outside /api.
	UI fs.FS
	// PollInterval is how often the event stream looks for new changes.
	PollInterval time.Duration
	// Heartbeat is how often an idle event stream sends a comment to keep the connection open.
	Heartbeat time.Duration
}

// New returns a Server that accepts requests carrying the given bearer token.
func New(p *pipeline.Pipeline, token string) *Server {
	return &Server{pipe: p, token: token, PollInterval: defaultPollInterval, Heartbeat: defaultHeartbeat}
}

// Handler returns the API handler with Host, Origin and token checks applied.
func (s *Server) Handler() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/tasks", s.listTasks)
	api.HandleFunc("POST /api/tasks/preview", s.previewTask)
	api.HandleFunc("POST /api/tasks", s.createTask)
	api.HandleFunc("GET /api/repos", s.listRepositories)
	api.HandleFunc("POST /api/repos", s.saveRepository)
	api.HandleFunc("PUT /api/repos/{id}", s.saveRepository)
	api.HandleFunc("GET /api/tasks/{id}/execution", s.taskExecution)
	api.HandleFunc("POST /api/tasks/{id}/retry", s.retryTask)
	api.HandleFunc("GET /api/tasks/{id}/publish", s.previewPublish)
	api.HandleFunc("POST /api/tasks/{id}/publish", s.publish)
	api.HandleFunc("GET /api/tasks/{id}", s.getTask)
	api.HandleFunc("GET /api/approvals", s.listApprovals)
	api.HandleFunc("GET /api/tasks/{id}/diff", s.taskDiff)
	api.HandleFunc("GET /api/events", s.events)
	api.HandleFunc("GET /api/tasks/{id}/stages/{stage}/versions/{version}/diff", s.versionDiff)
	api.HandleFunc("POST /api/tasks/{id}/stages/{stage}/versions/{version}/approve", s.approve)
	api.HandleFunc("POST /api/tasks/{id}/stages/{stage}/versions/{version}/reject", s.reject)
	api.HandleFunc("POST /api/tasks/{id}/stages/{stage}/versions/{version}/request-changes", s.requestChanges)
	api.HandleFunc("POST /api/tasks/{id}/stages/{stage}/versions/{version}/edit", s.edit)
	root := http.NewServeMux()
	root.Handle("/api/", s.guard(api))
	root.Handle("/", s.static())
	return root
}

// guard runs the checks in order: Host (DNS rebinding), Origin (CSRF), then the token.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'")
		h.Set("Content-Type", "application/json")
		if !loopbackHost(r.Host) {
			fail(w, http.StatusForbidden, "host not allowed")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && !sameOrigin(origin, r.Host) {
			fail(w, http.StatusForbidden, "origin not allowed")
			return
		}
		if !s.authorized(r) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			fail(w, http.StatusUnauthorized, "missing or invalid token")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		next.ServeHTTP(w, r)
	})
}

func (s *Server) authorized(r *http.Request) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) == 1
}

func loopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	return loopbackHosts[strings.Trim(host, "[]")]
}

func sameOrigin(origin, host string) bool {
	u, err := url.Parse(origin)
	return err == nil && u.Host == host && (u.Scheme == "http" || u.Scheme == "https")
}

func (s *Server) listTasks(w http.ResponseWriter, _ *http.Request) {
	tasks, err := s.pipe.ListTasks()
	if err != nil {
		serverError(w, err)
		return
	}
	if tasks == nil {
		tasks = []pipeline.TaskRow{}
	}
	reply(w, http.StatusOK, tasks)
}

func (s *Server) getTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	tasks, err := s.pipe.ListTasks()
	if err != nil {
		serverError(w, err)
		return
	}
	for _, t := range tasks {
		if t.ID != id {
			continue
		}
		versions, err := s.pipe.Versions(id)
		if err != nil {
			serverError(w, err)
			return
		}
		if versions == nil {
			versions = []pipeline.VersionRow{}
		}
		result := map[string]any{"task": t, "versions": versions}
		if s.LocalStore != nil {
			repo, err := s.LocalStore.Repository(t.RepoID)
			if err != nil {
				finishLocal(w, err, nil)
				return
			}
			result["roles"] = repo.Roles
		}
		reply(w, http.StatusOK, result)
		return
	}
	fail(w, http.StatusNotFound, "task not found")
}

func (s *Server) listApprovals(w http.ResponseWriter, _ *http.Request) {
	pending, err := s.pipe.Pending()
	if err != nil {
		serverError(w, err)
		return
	}
	if pending == nil {
		pending = []pipeline.VersionRow{}
	}
	reply(w, http.StatusOK, pending)
}

// taskDiff returns what a task changed in its worktree. The server uses the path it recorded itself
// and never sends it to the client.
func (s *Server) taskDiff(w http.ResponseWriter, r *http.Request) {
	branch, path, err := s.pipe.Worktree(r.PathValue("id"))
	if err != nil || s.Worktrees == nil {
		if err == nil {
			err = pipeline.ErrNotFound
		}
		finish(w, err, nil)
		return
	}
	res, err := s.Worktrees.Diff(r.Context(), path)
	if err != nil {
		serverError(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"branch": branch, "files": res.Files, "patch": res.Patch, "truncated": res.Truncated})
}

// versionDiff compares a stage output with the previous version of the same stage, line by
// line on the indented JSON. The first version is compared with nothing.
func (s *Server) versionDiff(w http.ResponseWriter, r *http.Request) {
	stage, version, ok := target(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	current, err := s.pipe.GetVersion(id, stage, version)
	if err != nil {
		finish(w, err, nil)
		return
	}
	previous := ""
	if version > 1 {
		prev, err := s.pipe.GetVersion(id, stage, version-1)
		if err != nil {
			finish(w, err, nil)
			return
		}
		previous = indent(prev.Output)
	}
	ops, err := diff.Lines(previous, indent(current.Output))
	if err != nil {
		finish(w, err, nil)
		return
	}
	added, removed := diff.Counts(ops)
	reply(w, http.StatusOK, map[string]any{"stage": stage, "from": max(version-1, 0), "to": version, "added": added, "removed": removed, "ops": ops})
}

// indent pretty-prints stored JSON so a change shows on its own line. Stored outputs are
// validated on the way in, so Indent only fails for data written another way; it then
// returns the text unchanged.
func indent(raw string) string {
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(raw), "", "  "); err != nil {
		return raw
	}
	return out.String()
}

func (s *Server) approve(w http.ResponseWriter, r *http.Request) {
	stage, version, ok := target(w, r)
	if !ok {
		return
	}
	// The body is not used, but an oversized one is refused before any state changes.
	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		bodyError(w, err)
		return
	}
	finish(w, s.pipe.Approve(r.PathValue("id"), stage, version, approverName), map[string]string{"status": "approved"})
}

func (s *Server) reject(w http.ResponseWriter, r *http.Request) {
	stage, version, ok := target(w, r)
	if !ok {
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if !decode(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Reason) == "" {
		fail(w, http.StatusBadRequest, "a reason is required")
		return
	}
	finish(w, s.pipe.Reject(r.PathValue("id"), stage, version, approverName, body.Reason), map[string]string{"status": "rejected"})
}

func (s *Server) requestChanges(w http.ResponseWriter, r *http.Request) {
	stage, version, ok := target(w, r)
	if !ok {
		return
	}
	var body struct {
		Comment string `json:"comment"`
	}
	if !decode(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Comment) == "" {
		fail(w, http.StatusBadRequest, "a comment is required")
		return
	}
	finish(w, s.pipe.RequestChanges(r.PathValue("id"), stage, version, approverName, body.Comment), map[string]string{"status": "changes requested"})
}

func (s *Server) edit(w http.ResponseWriter, r *http.Request) {
	stage, version, ok := target(w, r)
	if !ok {
		return
	}
	var body struct {
		Output json.RawMessage `json:"output"`
	}
	if !decode(w, r, &body) {
		return
	}
	if len(body.Output) == 0 {
		fail(w, http.StatusBadRequest, "an output is required")
		return
	}
	v, err := s.pipe.Edit(r.PathValue("id"), stage, version, approverName, string(body.Output))
	finish(w, err, map[string]int{"version": v})
}

// target reads the stage and version from the path, answering 400 when they are invalid.
func target(w http.ResponseWriter, r *http.Request) (pipeline.Stage, int, bool) {
	stage, ok := parseStage(r.PathValue("stage"))
	version, err := strconv.Atoi(r.PathValue("version"))
	if !ok || err != nil || version < 1 {
		fail(w, http.StatusBadRequest, "invalid stage or version")
		return "", 0, false
	}
	return stage, version, true
}

// finish maps a pipeline result to a response. Business conflicts are 409.
func finish(w http.ResponseWriter, err error, ok any) {
	switch {
	case err == nil:
		reply(w, http.StatusOK, ok)
	case errors.Is(err, pipeline.ErrStale):
		fail(w, http.StatusConflict, "the version is stale; rerun the stage")
	case errors.Is(err, pipeline.ErrResolved):
		fail(w, http.StatusConflict, "the version was already rejected or sent back")
	case errors.Is(err, pipeline.ErrRevisionCap):
		fail(w, http.StatusConflict, "the revision cap is reached; edit the output by hand")
	case errors.Is(err, pipeline.ErrConflict):
		fail(w, http.StatusConflict, "the version is not the latest or does not exist")
	case errors.Is(err, pipeline.ErrExecuting):
		fail(w, http.StatusConflict, "a stage is executing; wait for it to finish before changing approvals or outputs")
	case errors.Is(err, pipeline.ErrNotFound):
		fail(w, http.StatusNotFound, "not found")
	case errors.Is(err, diff.ErrTooLarge):
		fail(w, http.StatusUnprocessableEntity, "the versions are too large to compare")
	case errors.Is(err, pipeline.ErrInvalidInput):
		fail(w, http.StatusBadRequest, err.Error())
	default:
		serverError(w, err)
	}
}

// decode reads a JSON body with no unknown fields. On failure it has written the response.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		bodyError(w, err)
		return false
	}
	return true
}

func bodyError(w http.ResponseWriter, err error) {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		fail(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	fail(w, http.StatusBadRequest, "invalid request body")
}

func parseStage(s string) (pipeline.Stage, bool) {
	for _, st := range []pipeline.Stage{pipeline.StageIntake, pipeline.StageDesign, pipeline.StageCode, pipeline.StageReview} {
		if string(st) == s {
			return st, true
		}
	}
	return "", false
}

func reply(w http.ResponseWriter, status int, v any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	reply(w, status, map[string]string{"error": msg})
}

// serverError hides internals from the client.
func serverError(w http.ResponseWriter, _ error) {
	fail(w, http.StatusInternalServerError, "internal error")
}

// LoadOrCreateToken reads the token file, or creates it with a random token.
// It refuses a file other users can read, and a token that is too short.
func LoadOrCreateToken(path string) (string, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		buf := make([]byte, tokenBytes)
		if _, err := randRead(buf); err != nil {
			return "", err
		}
		token := hex.EncodeToString(buf)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, tokenFileMode)
		if err != nil {
			return "", err
		}
		_, writeErr := f.WriteString(token)
		return token, errors.Join(writeErr, f.Close())
	}
	if err != nil {
		return "", err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("api: token file %s must not be readable by others (mode %v)", path, info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(data))
	if len(token) < minTokenChars {
		return "", fmt.Errorf("api: token in %s is shorter than %d characters", path, minTokenChars)
	}
	return token, nil
}

// ValidateLoopbackAddr accepts only a host:port that listens on loopback.
func ValidateLoopbackAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("api: %q must be host:port: %w", addr, err)
	}
	if _, err := strconv.Atoi(port); err != nil {
		return fmt.Errorf("api: invalid port in %q", addr)
	}
	if !loopbackHosts[host] {
		return fmt.Errorf("api: %q is not a loopback address; the API listens on localhost only", addr)
	}
	return nil
}

// events streams the change log as server-sent events. Each event carries ids only, so
// the client refetches what it needs through the authenticated endpoints. A client can
// resume with Last-Event-ID; without it the stream starts from now.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	last, ok := s.startingEvent(w, r)
	if !ok {
		return
	}
	// The server's write timeout must not cut a long-lived stream.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	flusher, canFlush := w.(http.Flusher)
	if !canFlush {
		serverError(w, errors.New("streaming is not supported"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, ": connected\n\n")
	flusher.Flush()

	poll := time.NewTicker(s.PollInterval)
	defer poll.Stop()
	beat := time.NewTicker(s.Heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-beat.C:
			_, _ = io.WriteString(w, ": ping\n\n")
			flusher.Flush()
		case <-poll.C:
			evs, err := s.pipe.EventsSince(last, eventBatch)
			if err != nil {
				return
			}
			for _, e := range evs {
				payload, _ := json.Marshal(map[string]string{"task_id": e.TaskID, "ref": e.Ref, "at": e.At})
				if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", e.ID, e.Kind, payload); err != nil {
					return
				}
				last = e.ID
			}
			if len(evs) > 0 {
				flusher.Flush()
			}
		}
	}
}

func (s *Server) startingEvent(w http.ResponseWriter, r *http.Request) (int64, bool) {
	if v := r.Header.Get("Last-Event-ID"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id < 0 {
			fail(w, http.StatusBadRequest, "invalid Last-Event-ID")
			return 0, false
		}
		return id, true
	}
	id, err := s.pipe.LastEventID()
	if err != nil {
		serverError(w, err)
		return 0, false
	}
	return id, true
}

// uiPolicy lets the page load only its own script and style files and talk only to its own origin.
// Nothing inline is allowed, which is why the UI uses class names and no inline styles.
const uiPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; " +
	"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// static serves the built UI. It checks the Host header like the API, but needs no token, because
// the page has to load before the user can paste one.
func (s *Server) static() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", uiPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		switch {
		case !loopbackHost(r.Host):
			http.Error(w, "host not allowed", http.StatusForbidden)
		case r.Method != http.MethodGet && r.Method != http.MethodHead:
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		case s.UI == nil:
			http.NotFound(w, r)
		case !hasIndex(s.UI):
			http.Error(w, "The web UI is not built. Run `npm run build` in web/, then rebuild the binary.", http.StatusServiceUnavailable)
		default:
			if r.URL.Path == "/" {
				h.Set("Cache-Control", "no-store")
			}
			http.FileServerFS(s.UI).ServeHTTP(w, r)
		}
	})
}

func hasIndex(ui fs.FS) bool {
	_, err := fs.Stat(ui, "index.html")
	return err == nil
}
