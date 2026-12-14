# agent-dispatch
Lean Go/React dispatcher for parallel AI agent tasks (worktrees, gates, tracker sync)

## Status

Early development. The store, the task state machine with approvals, and the outbox exist (milestone 1). The engine runner, API and UI do not yet. See `DESIGN.md` for the plan and `CONTRIBUTING.md` before opening a pull request.

## Try it

```bash
go run ./cmd/dispatch status                 # task counts by state
go run ./cmd/dispatch backup data/backup.db  # consistent copy of the database
go run ./cmd/dispatch serve                  # local API on 127.0.0.1:7878, token in data/api-token
```

The database defaults to `data/dispatch.db`; pass `--db <path>` to change it.

## Check your changes

```bash
gofmt -l .
go vet ./...
golangci-lint run ./...
go test -race ./...
```
