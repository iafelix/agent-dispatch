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

## Task lifecycle

`new` -> `ready` -> `running` -> `reviewing` -> `merged` -> `cleaned`, with `failed` and `blocked` as side states.

## Milestones

1. Skeleton: store, `task-start`, `status` CLI.
2. Engine runner and worktree lifecycle.
3. Gates and tracker sync.
4. Scheduler with limits and recovery.
5. React board.

## Open questions

- Role-based agents or one agent per task. Current proposal: one agent per task plus the review pass.

## Decisions

- Review runs as a separate pass on a different model than the author. It receives only the diff, the acceptance criteria and the test results. The task cannot reach `merged` until review and CI are green, enforced in `internal/gates`.
- The UI is the only control surface. Every step below is a task state, and each action is a button.
- Sizing: on import the app scores the task from deterministic signals (story points, acceptance criteria, linked repos or PRs, past failures) and shows the reason. The user can override the size.
- Planning: `large` tasks, or any task with "plan first" enabled, get a planner run. The plan is shown in an editor. The user can approve it, request changes with a comment, edit it directly, or reject it.
- Each plan revision is stored as a version with a diff, capped at three automatic revisions before the user must edit by hand.
- Approval is pinned to a plan version. The coding agent only runs on an approved version.
- Small tasks skip planning unless the user enables it. A normal task that hits its token cap or fails twice escalates to `large` and gets a plan before the retry.
