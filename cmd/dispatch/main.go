// Command dispatch is the agent-dispatch binary.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"syscall"

	"github.com/iafelix/agent-dispatch/internal/pipeline"
	"github.com/iafelix/agent-dispatch/internal/store"
	"github.com/iafelix/agent-dispatch/internal/updater"
)

const (
	defaultDB   = "data/dispatch.db"
	dataDirMode = 0o700
)

// version is set at release time with -ldflags "-X main.version=<tag>".
var version = "dev"

// exit is a variable so a test can run main without ending the test process.
var exit = os.Exit

var checkForUpdate = updater.CheckAndUpdate
var restartSelf = restart
var executablePath = os.Executable
var execProcess = syscall.Exec
var listenTCP = net.Listen

func restart() error {
	executable, err := executablePath()
	if err != nil {
		return fmt.Errorf("locate updated executable: %w", err)
	}
	return execProcess(executable, os.Args, os.Environ())
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: dispatch status|backup|try|serve|version [--db path] [destination]")
	}
	switch args[0] {
	case "version":
		_, err := fmt.Fprintln(out, "dispatch", version)
		return err
	case "try":
		return try(args[1:], out)
	case "serve":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return serve(ctx, args[1:], out)
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	dbPath := fs.String("db", defaultDB, "database path")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	switch args[0] {
	case "status":
		return status(*dbPath, out)
	case "backup":
		return backup(*dbPath, fs.Arg(0), out)
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

// openStore opens the database, creating the default data directory on first use.
// An explicit path is never created, so a typo fails instead of making new folders.
func ensureDefaultDir(path string) error {
	return os.MkdirAll(filepath.Dir(path), dataDirMode)
}

func openStore(path string) (*store.Store, error) {
	if path == defaultDB {
		if err := ensureDefaultDir(path); err != nil {
			return nil, err
		}
	}
	return store.Open(path)
}

func status(dbPath string, out io.Writer) error {
	s, err := openStore(dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	counts, err := pipeline.New(s.DB).CountByState()
	if err != nil {
		return err
	}
	total := 0
	states := make([]string, 0, len(counts))
	for st, n := range counts {
		total += n
		states = append(states, string(st))
	}
	sort.Strings(states)
	fmt.Fprintf(out, "tasks: %d\n", total)
	for _, st := range states {
		fmt.Fprintf(out, "  %s: %d\n", st, counts[pipeline.State(st)])
	}
	return nil
}

func backup(dbPath, dest string, out io.Writer) error {
	if dest == "" {
		return errors.New("backup needs a destination path")
	}
	s, err := openStore(dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	if err := s.Backup(dest); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "backup written to", dest)
	return err
}
