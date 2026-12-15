package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"time"

	"github.com/iafelix/agent-dispatch/internal/api"
	"github.com/iafelix/agent-dispatch/internal/budget"
	"github.com/iafelix/agent-dispatch/internal/flow"
	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/publish"
	"github.com/iafelix/agent-dispatch/internal/runs"
	"github.com/iafelix/agent-dispatch/internal/scheduler"
	"github.com/iafelix/agent-dispatch/internal/webui"
	"github.com/iafelix/agent-dispatch/internal/worktree"
)

const (
	defaultAddr        = "127.0.0.1:7878"
	defaultTokenFile   = "data/api-token"
	defaultWorktrees   = "data/worktrees"
	readHeaderTimeout  = 5 * time.Second
	writeTimeout       = 30 * time.Second
	idleTimeout        = 60 * time.Second
	shutdownGraceDelay = 5 * time.Second
	eventRetention     = 7 * 24 * time.Hour
)

var runLocalWorker = (*flow.Service).Run

// serve runs the local HTTP API until the context ends.
func serve(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	dbPath := fs.String("db", defaultDB, "database path")
	addr := fs.String("addr", defaultAddr, "loopback address to listen on")
	wtRoot := fs.String("worktrees", defaultWorktrees, "directory holding task worktrees")
	tokenFile := fs.String("token-file", defaultTokenFile, "file holding the API token (created with mode 0600)")
	noSelfUpdate := fs.Bool("no-self-update", false, "skip the startup self-update check")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := api.ValidateLoopbackAddr(*addr); err != nil {
		return err
	}
	if !*noSelfUpdate {
		if err := updateBeforeServe(ctx, out); err != nil {
			return err
		}
	}
	if *tokenFile == defaultTokenFile {
		if err := ensureDefaultDir(*tokenFile); err != nil {
			return err
		}
	}
	token, err := api.LoadOrCreateToken(*tokenFile)
	if err != nil {
		return err
	}

	s, err := openStore(*dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()

	pipe := pipeline.New(s.DB)
	// Anything left running by a previous process cannot still be running.
	if _, err := runs.New(s.DB).MarkInterrupted(); err != nil {
		return err
	}
	if _, err := pipe.MarkInterrupted(); err != nil {
		return err
	}
	if _, err := pipe.PurgeEvents(eventRetention); err != nil {
		return err
	}
	if err := s.RecoverRequests(); err != nil {
		return err
	}

	ln, err := listenTCP("tcp", *addr)
	if err != nil {
		return err
	}
	server := api.New(pipe, token)
	server.LocalStore = s
	server.UI = webui.FS()
	manager := worktree.New(*wtRoot)
	server.Worktrees = manager
	ctx, stopServing := context.WithCancel(ctx)
	defer stopServing()
	server.Publisher = publish.New(ctx, s, pipe, manager)
	srv := &http.Server{
		Handler: server.Handler(),
		// Long-lived event streams must end before graceful shutdown can finish.
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: readHeaderTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
	_, _ = fmt.Fprintf(out, "listening on http://%s\ntoken file: %s (send it as a bearer token)\n", ln.Addr(), filepath.Clean(*tokenFile))

	workerCtx, stopWorker := context.WithCancel(ctx)
	defer stopWorker()
	records := runs.New(s.DB)
	worker := flow.Service{Store: s, Deps: flow.Deps{
		DB: s.DB, Pipe: pipe, Runs: records, WT: manager,
		Sched: scheduler.New(scheduler.Config{Command: "copilot", Workers: 1}, records, budget.New(records, budget.Limits{MaxRunsPerTask: defaultMaxRuns}), pipe),
	}}
	workerResult := make(chan error, 1)
	go func() {
		err := runLocalWorker(&worker, workerCtx, out)
		workerResult <- err
		if err != nil {
			stopServing()
		}
	}()
	// Shutdown runs when the context ends; Serve then returns ErrServerClosed and the
	// result of the shutdown is the result of the command.
	stopWatching := make(chan struct{})
	defer close(stopWatching)
	shutdownResult := make(chan error, 1)
	go func() {
		select {
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGraceDelay)
			defer cancel()
			shutdownResult <- srv.Shutdown(shutdownCtx)
		case <-stopWatching:
		}
	}()
	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		err = <-shutdownResult
	}
	stopWorker()
	stopServing()
	server.Publisher.Wait()
	return errors.Join(err, <-workerResult)
}

func updateBeforeServe(ctx context.Context, out io.Writer) error {
	latest, updated, err := checkForUpdate(ctx, version)
	if err != nil {
		_, writeErr := fmt.Fprintf(out, "warning: self-update check failed; continuing with %s: %v\n", version, err)
		return writeErr
	}
	if !updated {
		return nil
	}
	if _, err := fmt.Fprintf(out, "updated to %s; restarting\n", latest); err != nil {
		return err
	}
	return restartSelf()
}
