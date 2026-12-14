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
	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/runs"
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

// serve runs the local HTTP API until the context ends.
func serve(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	dbPath := fs.String("db", defaultDB, "database path")
	addr := fs.String("addr", defaultAddr, "loopback address to listen on")
	wtRoot := fs.String("worktrees", defaultWorktrees, "directory holding task worktrees")
	tokenFile := fs.String("token-file", defaultTokenFile, "file holding the API token (created with mode 0600)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := api.ValidateLoopbackAddr(*addr); err != nil {
		return err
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

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	server := api.New(pipe, token)
	server.UI = webui.FS()
	server.Worktrees = worktree.New(*wtRoot)
	srv := &http.Server{
		Handler:           server.Handler(),
		ReadHeaderTimeout: readHeaderTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
	_, _ = fmt.Fprintf(out, "listening on http://%s\ntoken file: %s (send it as a bearer token)\n", ln.Addr(), filepath.Clean(*tokenFile))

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
	return err
}
