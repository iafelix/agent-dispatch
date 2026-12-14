# AGENTS.md

Read this before you edit. These rules apply to every agent and every human contributor.

## Read first

1. `DESIGN.md` for the architecture, the pipeline and the decisions.
2. `CONTRIBUTING.md` for the workflow, commit format and pull request rules.

## Hard invariants

Breaking one is a security or data regression. If a change touches one, say so in the pull request.

- **Go is the only orchestrator.** Agents never call or message each other. Each takes a prompt and returns a structured result.
- **Agents are untrusted subprocesses.** Card text, diffs, comments and agent output are hostile input (prompt injection).
  - Strip `GH_TOKEN`, `GITHUB_TOKEN`, `AZURE_DEVOPS_EXT_PAT` and any other credential from the agent environment.
  - A tool allowlist is defense in depth, never the only barrier.
- **Tracker writes go through the `gh`, `az` and `glab` CLIs from Go, never from an agent.** Agents emit structured results and Go writes.
- **Nothing moves to the next stage without approval.** An approval is pinned to a stage output version, and an agent only runs on an approved version.
- **Tracker writes need a preview and an approval** before anything reaches ADO, GitHub or GitLab.
- **Never act on ADO `Feature` work items.** Only `User Story` and `Test Case`.
- **Never write to a branch or repository the user did not register.** Repositories are opt-in, and nothing is enabled by default.
- **Never auto-merge.** Merge always needs approval, and review and CI must be green first.
- **Dry-run first.** A new repository starts observe-only until the user enables writes.
- **Never hold a database lock while a subprocess or network call runs.** Claim and commit fast, release, then invoke.
- **The store is the source of truth.** New state goes through `internal/store` with a numbered migration applied on boot, never ad-hoc files.
- **Secrets come from the CLIs.** Never store a secret in SQLite, a config file, a log or a prompt.
- **Render agent text as plain Markdown.** Never auto-link placeholders such as `{id}`, `<id>` or `:id`. Links come from structured fields only.
- **The HTTP API binds to localhost and requires a token.**
- **Every setting is editable in the UI.** A new setting ships with its control, and the UI never tells the user to edit a file. Boot paths needed before the store opens are the only exception.

## Engineering rules

- **Test first.** Write the failing test, make it pass, keep `go test ./...` green. For a bug, prove the fix red and green: reproduce, write a failing test, fix, confirm the test passes, repeat the reproduction.
- **No test reaches the network or a real agent.** Store tests use in-memory SQLite. Engine tests use a fake executable. Tracker tests use recorded fixtures.
- **Simplicity over structure.** No interface with one implementation, no factory for one product, no config knob for a value that never changes.
- **One concern per pull request.** A bug, refactor or cleanup found along the way goes in its own pull request. Split the change before opening the pull request, not after review.
- **Scope discipline.** Change only what the task needs. No drive-by refactors, renames or reformatting. Do not delete code that only looks unused, and say so in the pull request.
- **Match the codebase.** Small files, small functions, early returns, named constants. Fail fast and loud. No catch-all error swallowing.
- **Comments explain business intent or a non-obvious decision**, never what the code plainly says.
- **English (en_US) only**: UI text, prompts, code, comments, commits, pull request text and docs.
- **UI.** Inline outline SVG icons, never emojis. No external scripts, links or inline styles, because the CSP blocks them. Keep one-line hints under settings.
- **Keep contracts synchronized.** A schema or API change updates the store, the API types, the Go handlers and the UI client together.

## Public repository hygiene

Treat this repository as public, even while it is private.

- Never name a real private organization, repository, work item or pull request in a commit, description, comment or fixture.
- Never copy real identifiers (function, type or file names, error strings) from a private codebase. Invent neutral names such as `DoWork` or `example-org/example-repo`.
- Never include screenshots or images in pull request descriptions or comments. They can contain sensitive data.

## Verification before hand-off

```bash
gofmt -l .
go vet ./...
golangci-lint run ./...
go test ./...
```

`lefthook run pre-push --force` runs every check CI runs, including the secret, dependency and static scans. Run it before you push; the installed pre-push hook does the same.

For `web/`, run the package's lint, typecheck, test and build scripts. Never claim done without evidence: run the commands and report the result. If a step was skipped, say so.

## Definition of done

1. Behavior matches the task and preserves the invariants above.
2. Local verification and required CI pass on the final revision.
3. Contracts are synchronized across store, API and UI.
4. Docs are updated when behavior or commands change.
5. The pull request follows the template with every section filled in, including Model Used.
