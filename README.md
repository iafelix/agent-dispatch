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
./start.sh --logs                # start, then follow the log (Ctrl-C leaves the server running)
./start.sh --foreground          # keep the server attached to this terminal
./stop.sh                        # stop the background server
```

The launcher needs Go, Node.js/npm, Git, Python 3, golangci-lint, and ShellCheck. It installs the locked web dependencies, runs the web lint, typecheck, tests and build, then Go vet, race tests, lint, ShellCheck and the launcher tests before building `./dispatch`. A failed check or build stops startup and leaves the previous binary intact. By default the server runs in the background with its PID in `data/dispatch.pid` and its log in `data/dispatch.log` (`tail -f data/dispatch.log` follows it later); the launcher refuses to start a second one and does not install a service. With `--foreground` it stays attached and Ctrl-C stops it.

Clean checkout builds check for newer signed releases using the existing `gh` CLI login. Their version is the highest reachable stable tag plus `+source.<commit>` (or `v0.0.0+source.<commit>` before the first release), so they never update to that baseline or an older release. Dirty checkouts build as `dev` and skip self-update to preserve local edits. Use `./start.sh --no-self-update` to opt out, or `SKIP_TESTS=1 ./start.sh` to explicitly skip tests, vet and lint while still building the UI and binary. The launcher never pulls Git changes or publishes a release. Before the first release, a failed release check warns and continues to serve locally.

For a manual build:

```bash
cd web && npm ci && npm run build   # builds the UI into internal/webui/dist
cd .. && go run ./cmd/dispatch serve # serves the API and the UI on http://127.0.0.1:7878
```

Open the address, paste the token from `data/api-token` once (it stays in that tab only), and use the approvals inbox, the task list and the stage view with its diff and the approve, request changes, edit and reject actions. The binary embeds whatever `internal/webui/dist` held when it was built, so rebuild the binary after `npm run build`. A fresh clone serves a page that says the UI is not built.

For development, run `go run ./cmd/dispatch serve` and `cd web && npm run dev`, then open http://localhost:5173. The dev server forwards `/api` to the server.

## Run a local task through the UI

1. Start with `./start.sh`, open the printed address, and authenticate with the local API token.
2. Open **New task → Manage repositories**. Register an existing checkout with its absolute path, local base branch, verification arguments as a JSON array (for example `["go","test","./..."]`), and configure the design, code, and review roles (name, avatar, model, and additional instructions). Preview and confirm the registration. Nothing is discovered or enabled automatically.
3. Registrations start observe-only. Explicitly select **Enable local agent runs**, preview, and confirm to allow approved tasks to edit their own worktrees. Tracker writes remain disabled.
4. Select the registration, enter a task title and description, and optionally override the design/code model and reviewer model. The reviewer must differ from every reported code-author model. Configured role names and effective models are shown in the preview before **Create local task**. Creation persists an intake gate; it does not start an agent.
5. Approve intake in **Approvals** to run Mimir's design with the Copilot CLI. Inspect or edit the design, then approve that exact version to run code in an isolated task worktree.
6. Inspect **Code changes**, the verification summary, and the run/token/AI-credit totals. Approve that code version to start Tyr's independent review of the verified diff, approved design, requirements, and test results.
7. Inspect the structured findings (severity, file, line, message) and reported models. Even an empty findings list requires a separate human decision. Nothing commits, pushes, opens a PR, merges, or writes to a tracker.

Repository controls remain editable in the UI, except while one of their tasks is running. Approvals and stage outputs also cannot change during an active stage, so its approved inputs stay pinned. Requesting design changes or editing intake triggers a new design only after fresh intake approval. Ordinary failures are displayed on the task; **Retry stage** is an explicit action and reuses any recorded worktree. After interrupted execution, inspect that worktree before retrying. Disabling a registration blocks new stages.

Go polls persisted work without spending agent tokens while approvals are pending. It runs one local stage at a time, with the existing ten-run task cap, ten-minute design/review timeouts, and thirty-minute code timeout. Verification arguments execute directly, never through a shell. Reported usage is shown separately from estimated fallback usage.

Review fails visibly if model identity is unavailable or overlaps any code attempt, including failed attempts whose edits were retained. Malformed findings are retried once within the same budget. The reviewer receives no tool access and runs outside the task checkout; this is defense in depth, not an OS sandbox. Go retains immutable verification/diff evidence separately from editable gate text and refuses review if the worktree changes. A review failure can be retried without rerunning code. Request changes on the latest review of a task that requires independent review starts a fix run in the existing worktree with your comment and the findings as untrusted input. The fix produces a new code version that needs approval before a new review runs; the three-round limit and the check against every code-author model still apply. If upstream inputs need changing, create a new task.

Publishing is off by default. Select **Allow publishing pull requests** on the registration, preview, and confirm. Once the latest code (and the review, when required) is approved, open **Pull request** on the task, edit the drafted title and description, and confirm. Dispatch pushes only the `task/` branch to `origin` with your own `git` credentials and opens the pull request with your own `gh`; the base branch is never written. A failed attempt can be retried and adopts a pull request that already exists for the branch. Merging and worktree cleanup remain manual.

Tasks created before independent review was introduced retain their legacy verification-only result. Create a new task to use the independent reviewer; existing approvals do not authorize a new agent run.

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
