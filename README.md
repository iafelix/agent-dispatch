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
cd web && npm ci && npm run build   # builds the UI into internal/webui/dist
cd .. && go run ./cmd/dispatch serve # serves the API and the UI on http://127.0.0.1:7878
```

Open the address, paste the token from `data/api-token` once (it stays in that tab only), and use the approvals inbox, the task list and the stage view with its diff and the approve, request changes, edit and reject actions. The binary embeds whatever `internal/webui/dist` held when it was built, so rebuild the binary after `npm run build`. A fresh clone serves a page that says the UI is not built.

For development, run `go run ./cmd/dispatch serve` and `cd web && npm run dev`, then open http://localhost:5173. The dev server forwards `/api` to the server.

## Check your changes

```bash
gofmt -l .
go vet ./...
golangci-lint run ./...
go test -race ./...
```

To run everything CI runs before you push, install the hook once with `lefthook install`, or run `lefthook run pre-push --force` by hand.

## Releases

Pushing a tag such as `v0.1.0` runs `.github/workflows/release.yml`. It builds the UI, cross-compiles static binaries for Linux and macOS (amd64 and arm64) with the tag as the version, and publishes them with a `SHA256SUMS` file as a GitHub release. `dispatch version` prints the embedded version; a local build prints `dev`.
