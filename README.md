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

From a checkout, build, check, and start everything with one command:

```bash
./start.sh
./start.sh --addr 127.0.0.1:7898  # forward any dispatch serve flags
```

The launcher needs Go, Node.js/npm, Git, Python 3, golangci-lint, and ShellCheck. It installs the locked web dependencies, runs the web lint, typecheck, tests and build, then Go vet, race tests, lint, ShellCheck and the launcher tests before building `./dispatch`. A failed check or build stops startup and leaves the previous binary intact. The server runs in the foreground; use Ctrl-C to stop it. It does not stop an existing server or install a background service.

Clean checkout builds check for newer signed releases using the existing `gh` CLI login. Their version is the highest reachable stable tag plus `+source.<commit>` (or `v0.0.0+source.<commit>` before the first release), so they never update to that baseline or an older release. Dirty checkouts build as `dev` and skip self-update to preserve local edits. Use `./start.sh --no-self-update` to opt out, or `SKIP_TESTS=1 ./start.sh` to explicitly skip tests, vet and lint while still building the UI and binary. The launcher never pulls Git changes or publishes a release. Before the first release, a failed release check warns and continues to serve locally.

For a manual build:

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

Pushing a tag such as `v0.1.0` runs `.github/workflows/release.yml`. Before publishing, the workflow derives the expected version from conventional commits since the prior tag and verifies the pushed tag. `feat` bumps minor, `fix`/`perf` bump patch, and breaking changes bump major; a `Release-As: vX.Y.Z` commit trailer explicitly overrides the calculation. `Important: <text>` trailers appear in a separate release-notes section. The workflow builds the UI, cross-compiles static binaries for Linux and macOS (amd64 and arm64) with the tag as the version, creates an SPDX 2.3 SBOM for each binary, and publishes the binaries, SBOMs, `SHA256SUMS`, and Sigstore signature bundles as a GitHub release. `dispatch version` prints the embedded version; a local build prints `dev`.

Verify a downloaded binary and its SBOM with Cosign, using the matching `.sigstore.json` bundle:

```bash
cosign verify-blob dispatch-linux-amd64 \
  --bundle dispatch-linux-amd64.sigstore.json \
  --certificate-identity-regexp '^https://github.com/iafelix/agent-dispatch/.github/workflows/release.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
cosign verify-blob dispatch-linux-amd64.spdx.json \
  --bundle dispatch-linux-amd64.spdx.json.sigstore.json \
  --certificate-identity-regexp '^https://github.com/iafelix/agent-dispatch/.github/workflows/release.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

`workflow_dispatch` runs the same build, SBOM generation, signing and verification steps without publishing a release.

Release builds and clean source builds from `./start.sh` check for a newer signed release when `dispatch serve` starts. The updater uses the existing `gh` CLI login, verifies the binary's Sigstore bundle against the release workflow identity, replaces the executable, and restarts it. If the check or installation fails, the current version continues to start with a warning. Use `dispatch serve --no-self-update` to skip the check. Development builds (`version: dev`, including `go run` and dirty checkouts) do not check for updates.
