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

### Current local UI execution

The implemented local slice starts with a user-written intake, always runs design, and then runs code on the approved design. Repository registration and task creation both have UI previews and explicit confirmation. Registrations live in `repos.config`; their local-run permission is off by default and independent of tracker-write permission. Path, local base branch, author/reviewer model defaults, verification argument array, and local-run permission are editable in the UI. Git validation and verification invoke argument arrays directly, not shell strings.

Migration `0007_local_requests.sql` stores the execution cursor in `task_requests`. Go atomically claims a waiting stage only against fresh approved intake/design versions and an enabled registration, commits, then invokes the existing scheduler without holding a database lock. The claim pins the original task repository and input versions. During execution, approval/output mutations and changes to that repository's configuration are refused. Revised intake or requested design changes cause a fresh design after intake approval.

The server runs one stage at a time with the existing run-count cap and stage timeouts. Failed stages stay visible until explicit retry; interrupted requests are recovered on boot, and recorded worktrees are retained and reused. Fatal worker or persistence errors stop the server visibly. Task execution events refresh the UI, which shows reported tokens and credits and labels estimated usage.

Migration `0008_independent_review.sql` extends the cursor with a review stage, pins the approved code version, and preserves existing requests without scheduling additional runs. New UI requests require a reviewer model and cannot remove that requirement by editing intake. The author may use the CLI default: independence is checked against reported model identities, not merely requested model names. Run records retain reported models, and code evidence includes every code attempt because retries preserve their edits. Missing identities or any reviewer/author overlap fail visibly without accepting review output.

After verification succeeds, Go stores immutable diff/test/model evidence keyed to the code output version, separately from editable stage text. The user approves code to start Tyr. Go verifies the worktree still matches the evidence, supplies only the diff, approved design, requirements, and bounded verification results, and requests a reasoning-only run in an empty temporary directory with tools and custom instructions disabled. Existing credential filtering and process limits remain in force; these CLI controls are not an OS/network sandbox. Go validates a summary and at most 100 severity/file/line/message findings, rejects files outside the diff, and retries malformed output once under the same budget. It rechecks the diff before storing an unapproved review result with input versions and reported model provenance. Findings render as text in the UI.

Review retries keep the verified code and do not rerun it. Request changes on the latest review of a task with a required reviewer starts a fix run on the retained worktree, feeding the comment and findings as untrusted input. The new code version needs approval before the next review, and the reviewer must still differ from every code-author model across rounds. Changed upstream inputs require a new task. Legacy requests keep their system-generated verification summary. 
Publishing is opt-in per registration (`publish`, off by default) and is not an agent run: Go uses the user's own `git` and `gh`, and agents never receive push or tracker credentials. The preview and the confirmation are pinned to the latest approved code version, and the review must also be approved when one is required. Go refuses to publish when the worktree differs from the verified snapshot, when the branch is not a `task/` branch, or when another publication is running or done. Only the task branch is pushed to `origin`; the registration's base branch is never written. The user edits the drafted title and description, and the claim and its outbox entry (`pr.create`) commit in one transaction. Publishing runs in the background because pre-push hooks can take minutes, and the result arrives as a `task.publication` event. A failed attempt can be retried: it skips the commit when nothing is uncommitted, repeats the push, and adopts a pull request that already exists for the branch. Merges, tracker writes, and automatic worktree cleanup remain later stages.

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
- Live updates come from a change log written by database triggers, so every process that changes the database is covered. Entries hold ids only, never stage output or logs, and are kept for seven days. The `/api/events` stream tails the log, and a client resumes with `Last-Event-ID`. It announces changes; the client refetches through the authenticated endpoints. Live agent output lines are not captured yet, because the engine returns output when a run ends.
- HTTP request contexts inherit the server lifetime. Ctrl+C or a fatal local-worker error cancels open event streams before graceful shutdown waits for handlers, so an open browser does not consume the shutdown deadline.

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

A known class of bug: placeholder text such as `{id}` in agent output gets rendered as a broken link or badge. Agent text is untrusted. The UI renders agent output as plain Markdown and never auto-links placeholders such as `{id}`, `<id>` or `:id`. Links come only from structured fields.

## Failure handling

- Agent CLI start failures retry automatically with backoff.
- Tracker API failures surface the HTTP status and body in the UI, not an opaque error, and the stage stays in its current state.
- A dry-run mode uses a fake engine to test gates, recovery and the UI without spending tokens.

## Security

- Agent input is untrusted: cards, issues, repo files and web content can carry prompt injection. An agent is treated as an unprivileged process.
- Agents hold no tracker or push credentials. Go performs every tracker write, push and PR creation after approval, using the user's `gh`, `az` and `glab` sessions. The agent environment is an allowlist with no tokens, and the engine gets a tool and command allowlist with network access denied by default.
- Each run gets a minimal environment, its own worktree, a timeout, a process-group kill and CPU and disk limits. Tests and agent-written code run with the same limits, in a container when available. Today the engine enforces an environment allowlist, a CPU-time cap and a cap on the size of any single file a run writes (the shell counts file blocks of 512 or 1024 bytes, so the cap can be lower than asked, never higher). The Copilot adapter always denies `git push`, `gh`, `az`, `glab`, `curl` and `wget` through deny rules (deny wins over every allow), never passes an allow-all flag, and runs with prompts off so anything not allowed is refused; each stage adds only its own allow rules. This reduces network access but is not a network sandbox, so network denial and a total disk quota are not enforced yet and need a container.
- The HTTP API binds to localhost only and requires a token sent as a bearer header, never a wildcard CORS policy. It checks `Host` and `Origin` to block DNS rebinding and CSRF. The token file has `0600` permissions. Logs stream over server-sent events.
- Nothing stores secrets in SQLite. Logs and stored prompts are redacted on write for tokens, emails and other personal data. A retention period and a `purge` command remove old runs.
- Identity: before any commit, Go checks the repo's git identity against a per-repo allowed identity and refuses a mismatch, so a personal repo never gets a work identity.
- Stage outputs from agents are untrusted data. They are validated against schemas and never executed or interpolated into commands.

## Roles and theming

Roles
- The active workflow has per-repository design, code, and review role settings: display name, avatar, model, and additional prompt instructions. The New task repository manager edits and previews them. Legacy repository model settings seed these roles when loading older registrations.
- Go keeps stage assignments, tool allowlists, permission boundaries, and approval gates fixed. Role names and avatars change presentation; role models and additional instructions are applied to that stage's run. A task may override the design/code model together and override its reviewer model.
- The planned Norse team is:
  - Odin (CTO): orchestrates, sizes and plans, and owns the task until it is merged.
  - Freya (product manager): intake, requirements, acceptance criteria and the ADO card drafts.
  - Mimir (architect): design per task.
  - Thor (backend) and Loki (frontend): code.
  - Tyr (QA): tests and review.
  - Saga (technical writer): documentation.
  - Brokkr (DevOps): CI, pipeline and release changes, and the merge watch.
  - Heimdall (security): optional risk gate.
  - Fenrir (CEO): a human-facing summary role for priorities, budget and the pending-approvals digest. It never touches code or trackers.
- Heimdall is an optional gate that Go triggers from deterministic risk signals: auth, exec or shell, network, file permissions and dependency changes. It is never an agent-to-agent call.
- Stage prompts are assembled by Go. Repository instructions are supplemental text editable in the UI and cannot grant tools or change the approval workflow.
- Only the Mimir design role, the generic code role, and Tyr review role currently run. The other roles above are planned and their artwork is available, but their behavior is not wired into the task pipeline yet.

Theming
- The UI uses design tokens as CSS variables (colors, radius, type, spacing) and a theme is one CSS file plus an avatar set. The default `norse` theme is an adapted version of an existing theme, rewritten against this UI's own markup.
- The emblem (`emblem.png`) is the brand mark for the header and the login screen. The favicon is the three-triangle mark from the emblem, redrawn as a simple SVG.
- The inbox and stage view show each output's persisted actor using the role name and avatar configured for its repository. Design, code, and review outputs retain stable actor IDs; intake is user-provided and legacy verification summaries remain system-generated. Outputs with no actor remain labeled Unknown rather than guessing.
- Assets are small, optimized and embedded in the binary. Before bundling, confirm each avatar and emblem is owned or licensed for publication, and record the source in `assets/README.md`. Generated images are used only if their terms allow it. Assets carry neutral file names.
- Themes are never able to hide approval controls or change their meaning: a test checks that gates stay visible and contrast stays above the accessibility minimum.

## Stage output schemas

Every stage output that Go consumes is JSON with a versioned schema: intake (goals, scope, tasks with size, order, dependencies and files), design (decisions, files touched, test plan), code (summary, files changed, test results) and review (severity, file, line, message). Go validates each one and retries once if malformed. Declared "files touched" are a hint only: overlap is re-checked from the real diff, and git conflicts are the final arbiter.

## Staleness and invalidation

- Editing or re-approving a stage output marks every later stage that used the old version `stale` and cancels its in-flight runs.
- A stale stage cannot be approved or merged. The UI shows which version it was built on and offers Rerun on the new version.
- Approval and cancellation are compare-and-set on the version number in one SQLite transaction, so two actions never race.

## Side effects and idempotency

- Every external write (tracker card or comment, push, PR creation, worktree removal) goes through an outbox table with an idempotency key, written in the same transaction as the state change.
- Recovery reconciles before retrying: it looks up the remote object by key (a marker in the card or PR body, or the branch name) and adopts it instead of creating a duplicate.
- Cleanup is PR-type-aware: it removes the branch and worktree for task PRs, and never deletes branches involved in promotion PRs.

## Repository config

Per-repository settings live in the store and are edited through UI controls, not a separate configuration file. Local execution stores the registered checkout, base branch, workflow roles, verification arguments, and explicit permissions to run agents and publish pull requests. Later tracker settings cover project, branch flow, allowed git identity, required CI checks, merge method, and a Sonar project key. Every task and run carries a repo ID from the first migration, so multi-repo work needs no schema change later.

## Cost and usage accuracy

- Milestone 2 starts with a spike that checks what token and cost data each engine CLI reports. Where it reports none, budgets fall back to estimates plus hard limits on wall-clock time and call count, and the UI labels the numbers as estimates.
- Spike result for the Copilot CLI (1.0.125, one trivial headless run): `--usage-output-file <path>` writes final usage JSON with AI credits, premium requests, and input, output, cache and reasoning tokens per model and per agent, so Go reads usage from that file instead of parsing the event stream. `--max-ai-credits` is a hard per-session cap, with a minimum of 30 credits. `--output-format json` streams JSONL events and ends with a `result` event that carries exit code, session ID, premium requests and durations. `--secret-env-vars` removes named variables from shell and MCP environments. Not yet checked: whether the cap stops a run mid-turn or only between turns, and the exact shape when a run fails or is cancelled.
- Claude and Codex CLIs are not installed on this machine, so their usage reporting is unverified and stays an open check. Until then they use the estimate fallback above.
- Rate limits and quota exhaustion are detected, trigger backoff, and pause new runs. A configured fallback model is used only after approval. A daily spend alert and a global pause and emergency stop are always available.

## Merge-time behavior

- Go polls CI and waits for the required checks.
- Comments from review bots and quality gates (Sonar, Greptile) are summarized into a fix stage that needs approval.
- If the base branch moved, Go rebases and reruns review and CI before merging.
- Rebase conflicts stop the task and ask the user.
- Branch flow comes from the repo config.

## Data handling

- SQLite runs in WAL mode with one writer, a busy timeout and foreign keys on.
- Migrations are numbered and forward-only, with an automatic backup before each one.
- `dispatch backup` and `dispatch restore` are tested. Config has a version and migrates with the binary.

## Operations and observability

- Structured logs with run IDs, a `/healthz` endpoint, local metrics (runs, failures, cost, approval latency) and a per-run trace view.
- Releases: semantic versions, signed binaries, an SBOM, `dispatch --version` and a documented upgrade path.
- Cancel and pause for a single task and for everything.

## Tracker model

A common task model (id, repo, title, state, size, tracker reference) maps to ADO, GitHub and GitLab states in one table per tracker. Tracker-specific fields live in an extension column. The standing ADO rules apply only to the ADO mapper.

## UI quality

Keyboard-driven approvals, accessibility checks in CI, a Playwright smoke test, and large diffs and logs rendered with virtualization so the page never freezes.

## Success metrics and decision point

Compared against a plain skills-and-subagents workflow on the same tasks: cost per task, time to approval, failure and rework rate, and the share of tasks that finish without manual repair. Milestone 2.5 runs one real task end to end through a stub UI. If it is not clearly better or cheaper, stop before building the rest.

## Open checks

- Confirm that the Copilot, Claude and Codex CLI terms allow headless use under the account in use, especially a work license.
- Check the license of any code considered for reuse before copying it.
- Decide whether Sonar is used for this repository, and at what cost.

## Engineering baseline

Adopted from two reference projects: a Go and SQLite review daemon (strict invariants, layered security CI, conventional commits) and a TypeScript control plane (PR template, issue templates, definition of done, dependency policy). The files exist from the first commit, so no rule is retrofitted later.

- `AGENTS.md`: hard invariants, engineering rules, public repository hygiene, verification and definition of done.
- `CONTRIBUTING.md`: workflow, branch names, conventional commits, pull request rules, security reporting.
- `SECURITY.md`: private vulnerability reporting and a threat model summary.
- `.github/PULL_REQUEST_TEMPLATE.md`: summary, linked work, what changed, verification, invariants and risks, not touched, model used, checklist.
- `.github/ISSUE_TEMPLATE/`: bug report and feature request forms, blank issues disabled.
- `.github/workflows/ci.yml`: Go format, vet, lint, test, module drift and govulncheck; web lint, typecheck, test and build; Trivy; gitleaks over the full history; Semgrep; a spell check with `typos` in US English (`_typos.toml`). Actions are pinned by commit SHA, permissions are read-only, and Go and web jobs skip until `go.mod` or `web/package.json` exist.
- `.github/workflows/pr-checklist.yml`: fails a pull request while a checklist box in its description is unticked or the checklist is missing. It is a required check on `main`, and Dependabot pull requests are exempt.
- `.github/dependabot.yml`: weekly, one pull request per update, for Go modules, npm and GitHub Actions.
- `.gitignore`: build output, local data and worktrees, per-instance config, secrets, web artifacts, and local agent state (`handoff/`, `.omc/`, `AGENTS.local.md`). CI fails if a private path was ever tracked.
- `.github/CODEOWNERS`, `.golangci.yml` (bug-catching linters only) and `.gitleaks.toml` (default rules, allowlist only for proven false positives).

Still to add when there is code to protect:

- Branch protection on `main`: required status checks, required review, signed commits, no force push, no deletion.
- The tag release workflow derives semantic versions and notes from conventional commits, supports `Release-As:` and `Important:` trailers, and publishes signed binaries, SPDX SBOMs and checksums.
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
- CI and the local pre-push hook fail below 100% total Go coverage, with the threshold in `ci.yml` and `lefthook.yml`. A branch that a test cannot reach is a design smell: restructure it (for example one error check for a whole sequence, or a variable seam for a failure the system never produces) instead of excluding it.
- The threshold is never lowered and files are never excluded just to pass. Even `main` and the signal handling are covered, through an exit seam and a signal sent to the test process.
- Failure paths are tested by injecting the failure: a closed database, a trigger that refuses one statement so earlier steps in a transaction have succeeded, a renamed table, a variable swapped for a failing function. A test must check the behavior (the error surfaces, the transaction rolls back), not only execute the line.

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
- `internal/outbox`: idempotent external writes and reconciliation.
- `internal/security`: redaction, identity checks, allowlists and request checks.
- `internal/api`: HTTP and SSE API.
- `web/`: React UI.

## Task lifecycle

`new` -> `sized` -> `planned` -> `designed` -> `running` -> `reviewing` -> `merged` -> `cleaned`, with `blocked`, `interrupted` and `failed` as side states. Every forward transition out of a planning or review stage needs an approval.

## Milestones

0. Engineering baseline: contributing and agent rules, templates, CI, security scans, dependency updates.
1. Store (WAL, numbered migrations, backup), versioned stage records with staleness rules, the outbox, the state machine, repo config and a `status` CLI.
2. Engine runner, worktree lifecycle, budgets and recovery. Starts with the usage-reporting spike and the sandbox and limits.

2.5. Decision point: one real task end to end through a stub UI, measured against the current manual workflow.
3. Minimal UI over the HTTP and SSE API: task list, pending approvals inbox, stage view with diff, approve, request changes, edit, reject, live logs.
3.5. Role configuration and the theme layer with the default theme and avatars.

4. Intake and sizing.
5. Task creation against ADO, GitHub and GitLab with preview and approval.
6. Architect stage and file-overlap handling.
7. Code stage with parallel scheduling and context packs.
8. Review stage, gates, standing rules and bot-comment fix loop.
9. Tracker sync and merge flow.
10. Notifications, audit views, evaluation metrics and templates.
11. Multi-repo work requests, release workflow, signed binaries and SBOM.

## Backlog

- Evaluation loop: how often each stage's output is edited or rejected, per model.
- Per-repo and per-work-type templates for breakdowns and designs.
- Optional cheap-model sizing check.
- Provider fallback and quota-aware scheduling.
- Self-update.
