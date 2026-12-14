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

## Web UI

```bash
go run ./cmd/dispatch serve     # the API, with its token in data/api-token
cd web && npm ci && npm run dev # the UI on http://localhost:5173, proxying /api to the server
```

Open the UI, paste the token once (it stays in that tab only), and use the approvals inbox, the task list and the stage view with its diff and the approve, request changes, edit and reject actions. The UI is not embedded in the binary yet.

## Check your changes

```bash
gofmt -l .
go vet ./...
golangci-lint run ./...
go test -race ./...
```

To run everything CI runs before you push, install the hook once with `lefthook install`, or run `lefthook run pre-push --force` by hand.
