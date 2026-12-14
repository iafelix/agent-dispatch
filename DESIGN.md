# agent-dispatch design

A Go service with an embedded React UI that runs AI agent work in parallel, tracks it, and requires the user's approval at every stage. Go does all deterministic work, so tokens are spent only on agent reasoning.

## Goals

- Parallel work without losing track.
- Low cost: Go owns polling, state, scheduling, handoffs, retries, worktrees, gates and tracker sync.
- Persistence: all state lives in SQLite and in the trackers, so any run can resume.
- Human control: nothing moves to the next stage without approval.
- Work entirely through the UI.

## Non-goals

- A general agent framework.
- A custom issue tracker. ADO, GitHub and GitLab stay the source of truth.
- Agents calling or messaging each other.

## Principles

- Go is the only orchestrator. Each agent takes a prompt and returns a structured result.
- Handoffs are state transitions in SQLite. Go builds each prompt from stored data.
- Every stage output is a stored version with a diff. An approval is pinned to a version, and an agent only runs on an approved version.
- Rules are enforced in code as gates, not as prompt text.
- Secrets come from the existing CLIs (`gh`, `az`, `glab`) and are never stored in SQLite.

## Work request pipeline

A work request is the unit the user submits. Tasks come out of it. Every stage ends in an approval gate.

1. **Intake.** The user describes the work or points at an existing ADO card or issue. The orchestrator drafts goals, scope and a task breakdown with size, order, dependencies and the files each task will touch. Gate.
2. **Task creation.** Per request the user chooses: new ADO User Stories (never Features), attach to existing cards, or local only. The UI previews exactly what will be written, and nothing reaches a tracker before approval. Gate.
3. **Architect.** Writes the design per task, or per request when tasks are tightly linked. Gate.
4. **Code.** One agent per task on the approved design version, in its own worktree. Independent tasks run in parallel. Optional gate before opening a PR.
5. **Review.** A separate model, different from the author, checks the diff against the design and the acceptance criteria. Gate.
6. **Merge and tracker sync.** Go updates card state and the tracker comment, then removes the worktree and branch. Merge always needs approval.

Small tasks skip the architect stage unless it is enabled. A `large` task gets a planner pass first.

## Sizing

- On import, Go scores the task from deterministic signals: story points, acceptance criteria count, linked repos or PRs, text cues, and past failures on similar cards.
- The UI shows the score with its reason, for example "8 points, 3 repos". The user can override it.
- A normal task that hits its token cap or fails twice escalates to `large` and gets a plan before the retry.
- An optional cheap-model check for borderline scores is added only if the rules misclassify too often.

## Gates and approvals

- Every stage output is stored as a version. The UI shows a diff against the previous version.
- Actions on a gate: approve, request changes with a comment, edit directly, reject.
- Automatic revisions are capped at three, then the user must edit by hand.
- Strictness is configurable per stage: always ask (default) or auto-approve when the output is clean.
- Each gate shows tokens used so far, the remaining budget and a projected cost for the next stage.
- A pending approvals inbox lists everything waiting on the user, ordered by age.
- Notifications (desktop or webhook) fire when a gate is waiting.

## Review

- Runs on a different model than the author.
- Input is only the diff, the design, the acceptance criteria and the test results.
- Output uses a fixed JSON format (severity, file, line, message). Go validates it and retries once if it is malformed.
- A task cannot reach `merged` until review and CI are green, enforced in `internal/gates`.

## Handoffs and prompts

- Go builds each prompt from stored data: the card, the approved version of the previous stage, the diff, a test summary and the first failing lines. Never whole files or full logs.
- A context pack per task (file tree, relevant files, conventions from `AGENTS.md` and `CONTRIBUTING.md`) is built in Go and cached per commit, so retries and reviews reuse it.

## Parallel work

- One worktree and branch per task.
- The architect declares the files each task will touch. Go warns on overlap and runs overlapping tasks in sequence, or rebases before review.
- A worker pool enforces a global concurrency limit.

## Cost control

- Hard token caps per task and per day, checked in Go before each run.
- Models are configurable per stage: strong for intake, architect and review, cheaper for routine coding.
- Retry once with the error attached, then mark the task `blocked` and notify the user.

## Persistence and recovery

- All state in SQLite: tasks, versions, runs, events, costs, approvals.
- On startup, runs left in `running` are marked `interrupted`. The worktree is kept and the UI offers Resume or Restart.
- Run records keep the prompt, output, model, exit code, cost and the approver of each version, for audit and debugging.

## Standing rules enforced in code

- Never act on ADO `Feature` work items; only `User Story` and `Test Case`.
- ADO cards follow the team conventions: Markdown Description and Acceptance Criteria, area path copied from the reference card, test owner, a single PR rollout tracker comment edited in place.
- In commits, PR descriptions and other external text use `ADO <number>`, never `AB#<number>`.
- All code, comments, commits, PR text and docs in en_US.
- Commits created through the GitHub API use GraphQL `createCommitOnBranch` so they are signed.
- Git over SSH. No password or HTTPS credential flows.
- Worktrees and their branches are removed once merged and verified clean and pushed.
- Promotion PRs never delete the involved branches. Branch flow for `as-*` repos is development, staging, main; docs and helm-chart repos are exceptions.
- No screenshots or images in PR or MR descriptions or comments.

## Rendering safety

Lessons from the Paperclip `{id}` badge bug: agent text is untrusted. The UI renders agent output as plain Markdown and never auto-links placeholders such as `{id}`, `<id>` or `:id`. Links come only from structured fields.

## Failure handling

- Agent CLI start failures retry automatically with backoff.
- Tracker API failures surface the HTTP status and body in the UI, not an opaque error, and the stage stays in its current state.
- A dry-run mode uses a fake engine to test gates, recovery and the UI without spending tokens.

## Security

- The HTTP API binds to localhost only and requires a token. Logs stream over server-sent events.
- Agents run with the user's existing CLI credentials. Nothing stores secrets.
- Each run gets a minimal environment and its own worktree.

## Engineering baseline

Adopted from two reference projects: a Go and SQLite review daemon (strict invariants, layered security CI, conventional commits) and a TypeScript control plane (PR template, issue templates, definition of done, dependency policy). The files exist from the first commit, so no rule is retrofitted later.

- `AGENTS.md`: hard invariants, engineering rules, public repository hygiene, verification and definition of done.
- `CONTRIBUTING.md`: workflow, branch names, conventional commits, pull request rules, security reporting.
- `SECURITY.md`: private vulnerability reporting and a threat model summary.
- `.github/PULL_REQUEST_TEMPLATE.md`: summary, linked work, what changed, verification, invariants and risks, not touched, model used, checklist.
- `.github/ISSUE_TEMPLATE/`: bug report and feature request forms, blank issues disabled.
- `.github/workflows/ci.yml`: Go format, vet, lint, test, module drift and govulncheck; web lint, typecheck, test and build; Trivy; gitleaks over the full history; Semgrep. Actions are pinned by commit SHA, permissions are read-only, and Go and web jobs skip until `go.mod` or `web/package.json` exist.
- `.github/dependabot.yml`: weekly, one pull request per update, for Go modules, npm and GitHub Actions.
- `.gitignore`: build output, local data and worktrees, per-instance config, secrets, web artifacts, and local agent state (`handoff/`, `.omc/`, `AGENTS.local.md`). CI fails if a private path was ever tracked.
- `.github/CODEOWNERS`, `.golangci.yml` (bug-catching linters only) and `.gitleaks.toml` (default rules, allowlist only for proven false positives).

Still to add when there is code to protect:

- Branch protection on `main`: required status checks, required review, signed commits, no force push, no deletion.
- A release workflow that derives the version and the notes from conventional commits, with `Release-As:` and `Important:` trailers.
- A CI job that runs the suite under a strict git configuration, since the app drives git worktrees.
- Per-user cache isolation for tests, so a test never touches the live data directory.
- A pull request body check in CI that enforces the template sections.
- A Sonar quality gate and Markdown lint and link checks in CI.
- A PR review bot (for example Greptile or a Sonar quality gate) as a required check once the repository has real changes.

## Quality, tests and documentation

Tests
- Test first. Unit tests for the store, state machine, sizing, gates, budget and prompt building. Store tests use in-memory SQLite. Engine tests use a fake executable. Tracker tests use recorded fixtures. No test reaches the network or a real agent.
- Integration tests run the whole pipeline with the fake engine (dry-run mode): intake, gates, versioned approvals, parallel tasks, crash recovery and cleanup.
- Contract tests keep the Go API types and the web client in sync.
- Security regression tests: the agent environment holds no credentials, tracker writes never come from an agent, agent text never auto-links placeholders, and the API refuses requests without a token.
- Web: component tests for the approval and diff views, and a small end-to-end run against the fake engine.
- The race detector runs in CI. Tests that touch the data directory set an isolated cache path, so a test never writes next to the live app.

Coverage
- CI fails below 80% total Go coverage, with the threshold in one place. New code is held to a higher bar: 95% on new lines and branches once a Sonar quality gate is wired in. Gaps are found by intersecting the coverage profile with the diff.
- The threshold is never lowered and files are never excluded just to pass. Wiring that cannot be unit tested, such as the bootstrap file, may stay uncovered if the total still passes.

Documentation
- `README.md`: what it is, quickstart, prerequisites and a `doctor` command that checks the CLIs, the database and the port, printing the fix for every failure.
- `docs/DEVELOPING.md`: setup, commands and the everyday workflow only.
- `docs/ARCHITECTURE.md`: the stage pipeline and state machine, with `DESIGN.md` as the decision record.
- `docs/API.md`: generated from the API definitions, with a CI check that fails when it drifts.
- `docs/OPERATIONS.md`: backup and restore, recovery of interrupted runs, budgets and notifications.
- A change that alters behavior or commands updates the matching doc in the same pull request. Docs are English only, with short sentences and no screenshots.
- CI will lint Markdown and check links once `docs/` exists.

## Architecture

- `cmd/dispatch`: single static binary with an embedded React UI.
- `internal/store`: SQLite.
- `internal/pipeline`: stages, versions, approvals and the state machine.
- `internal/sizing`: scoring and escalation.
- `internal/engine`: runs an agent CLI headless (`copilot`, `claude`, `codex`) with a role prompt, model and skills.
- `internal/context`: context packs and prompt building.
- `internal/worktree`: worktree and branch lifecycle.
- `internal/gates`: review, CI, Sonar and standing rules.
- `internal/sync`: `gh`, `az` and `glab` for tracker comments and card state.
- `internal/scheduler`: worker pool, limits, retries and recovery.
- `internal/budget`: token caps and cost accounting.
- `internal/notify`: desktop and webhook notices.
- `internal/api`: HTTP and SSE API.
- `web/`: React UI.

## Task lifecycle

`new` -> `sized` -> `planned` -> `designed` -> `running` -> `reviewing` -> `merged` -> `cleaned`, with `blocked`, `interrupted` and `failed` as side states. Every forward transition out of a planning or review stage needs an approval.

## Milestones

0. Engineering baseline: contributing and agent rules, templates, CI, security scans, dependency updates.
1. Store, versioned stage records, the state machine and a `status` CLI.
2. Engine runner, worktree lifecycle, budgets and recovery.
3. Minimal UI over the HTTP and SSE API: task list, pending approvals inbox, stage view with diff, approve, request changes, edit, reject, live logs.
4. Intake and sizing.
5. Task creation against ADO, GitHub and GitLab with preview and approval.
6. Architect stage and file-overlap handling.
7. Code stage with parallel scheduling and context packs.
8. Review stage, gates and standing rules.
9. Tracker sync and merge flow.
10. Notifications, audit views, evaluation metrics and templates.
11. Multi-repo work requests.

## Backlog

- Evaluation loop: how often each stage's output is edited or rejected, per model.
- Per-repo and per-work-type templates for breakdowns and designs.
- Optional cheap-model sizing check.
