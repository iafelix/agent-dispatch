# agent-dispatch design

A lean Go service with a React UI that runs AI agent tasks in parallel, tracks them, and keeps the deterministic work out of the model to save tokens.

## Goals

- Parallel tasks without losing track.
- Low cost: Go does polling, state, scheduling, retries, worktrees and gates. Tokens go only to agent work.
- Persistence: all state in SQLite and in the trackers, so any run can resume.

## Non-goals

- A general agent framework.
- A custom issue tracker. ADO, GitHub and GitLab remain the source of truth.

## Architecture

- `cmd/dispatch`: single static binary with an embedded React UI.
- `internal/store`: SQLite. Tables: tasks, runs, events, costs.
- `internal/engine`: runs an agent CLI headless (`copilot`, `claude`, `codex`) with a role prompt, model and skills. Records request, response and exit code per attempt.
- `internal/worktree`: creates a worktree and branch per task, removes both after merge.
- `internal/gates`: review, CI, Sonar and "never act on ADO Features", enforced in code.
- `internal/sync`: `gh`, `az` and `glab` write the tracker comment and card state.
- `internal/scheduler`: worker pool with a global concurrency and cost limit, retries and crash recovery.
- `web/`: React board with live logs, cost per task and approve/retry actions.

## Work request pipeline

A work request is the unit the user submits. Tasks come out of it. Every stage ends in an approval gate, and nothing moves on without it.

1. Intake: the user describes the work or points at an existing ADO card or issue. The orchestrator drafts goals, scope and a task breakdown with size, order and dependencies. Gate.
2. Task creation: per request the user chooses new ADO User Stories (never Features), attach to existing cards, or local only. The UI previews exactly what will be written, and nothing reaches ADO before approval. Gate.
3. Architect: writes the design per task, or per request when tasks are tightly linked. Gate.
4. Code: one agent per task on the approved design version, in its own worktree. Independent tasks run in parallel. Optional gate before opening a PR.
5. Review: a separate model checks the diff against the design and the acceptance criteria. Gate.
6. Merge and tracker sync: Go updates card state and the tracker comment, then cleans up the worktree. Merge always needs approval.

## Task lifecycle

`new` -> `ready` -> `running` -> `reviewing` -> `merged` -> `cleaned`, with `failed` and `blocked` as side states.

## Milestones

1. Store, `task-start` and `status` CLI.
2. Engine runner and worktree lifecycle.
3. Minimal UI over a local HTTP and SSE API: task list, size and plan view with approve, request changes and edit, live logs, review result.
4. Sizing and the plan approval flow.
5. Gates, review pass and tracker sync.
6. Scheduler limits, recovery and cost tracking.
7. UI polish.

## Decisions

- One agent per task, plus the separate review pass. A `large` task gets a planner pass first.
- Review runs as a separate pass on a different model than the author. It receives only the diff, the acceptance criteria and the test results. The task cannot reach `merged` until review and CI are green, enforced in `internal/gates`.
- The UI is the only control surface. Every step below is a task state, and each action is a button.
- Sizing: on import the app scores the task from deterministic signals (story points, acceptance criteria, linked repos or PRs, past failures) and shows the reason. The user can override the size.
- Planning: `large` tasks, or any task with "plan first" enabled, get a planner run. The plan is shown in an editor. The user can approve it, request changes with a comment, edit it directly, or reject it.
- Each plan revision is stored as a version with a diff, capped at three automatic revisions before the user must edit by hand.
- Approval is pinned to a plan version. The coding agent only runs on an approved version.
- Small tasks skip planning unless the user enables it. A normal task that hits its token cap or fails twice escalates to `large` and gets a plan before the retry.
- Go is the only orchestrator. Agents never call or message each other: each takes a prompt and returns a structured result.
- Handoffs are state transitions in SQLite. Go builds each prompt from stored data (card, approved plan version, diff, test summary, review findings) and starts the next run. Prompts stay small: the diff, a test summary and the first failing lines, never whole files or full logs.
- Agent output that Go consumes, such as review findings, uses a fixed JSON format (severity, file, line, message). Go validates it and retries once if it is malformed.
- The HTTP API binds to localhost only and requires a token. Logs stream over server-sent events. The UI is a client of that API.
- Every stage output is stored as a version with a diff. An approval is pinned to a version, and an agent only runs on an approved version.
- Gate strictness is configurable per stage: always ask (default) or auto-approve when the stage output is clean. Models are configurable per stage. Each gate shows tokens used so far and a projected cost for the next stage.
- Intake and architect are planning stages per work request, not extra agents on every task. Small tasks skip the architect stage unless it is enabled.
