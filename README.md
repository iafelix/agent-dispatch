# agent-dispatch
Lean Go/React dispatcher for parallel AI agent tasks (worktrees, gates, tracker sync)

## Status

Early development. The store, the task state machine with approvals, and the outbox exist (milestone 1). The engine runner, API and UI do not yet. See `DESIGN.md` for the plan and `CONTRIBUTING.md` before opening a pull request.

## Try it

```bash
go run ./cmd/dispatch status                 # task counts by state
go run ./cmd/dispatch backup data/backup.db  # consistent copy of the database
```

The database defaults to `data/dispatch.db`; pass `--db <path>` to change it.

## Check your changes

```bash
gofmt -l .
go vet ./...
golangci-lint run ./...
go test -race ./...
```

To run everything CI runs before you push, install the hook once with `lefthook install`, or run `lefthook run pre-push --force` by hand.
