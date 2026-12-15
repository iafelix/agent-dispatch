# Contributing to agent-dispatch

By contributing you agree your changes ship under the [MIT license](LICENSE).

## Getting started

Prerequisites: Go, Node.js and the `gh`, `az` and `glab` CLIs for the integrations you use.

```bash
go test ./...
```

The full suite must be green before you send a change. Read [AGENTS.md](AGENTS.md) for the hard invariants and engineering rules, and [DESIGN.md](DESIGN.md) for the architecture.

## Development workflow

- Write the failing test first, make it pass, then move on. One slice at a time.
- Store tests use in-memory SQLite. Engine tests use a fake executable. No test reaches the network or a real agent.
- New state goes through `internal/store` with a numbered migration.
- Keep files small and cohesive.
- Web tests use two `vmThreads` workers to reuse jsdom without sharing per-file test state. The test setup supplies Node's `ReadableStream` when the VM does not expose it.

Before you push, install the hook once per clone. It runs the same checks as CI (format, vet, lint, race tests with the coverage gate, govulncheck, ShellCheck for tracked shell scripts, secret scan, private-path and identity checks, Trivy, Semgrep and a spell check in US English), so a red CI is found on your machine. It needs `lefthook`, `golangci-lint`, `shellcheck`, `gitleaks`, `trivy`, `semgrep` and `typos` installed.

```bash
lefthook install
lefthook run pre-push --force   # run it by hand
```

The quick manual subset:

```bash
gofmt -l .
go vet ./...
golangci-lint run ./...
go test ./...
```

## Branches

Use a descriptive branch name such as `feat/plan-approval-gate`. Never push to `main` directly.

## Commits

Conventional commits. Release notes are generated from the subjects.

```
<type>(<scope>)!: <summary>
```

- **type**: `feat`, `fix`, `perf`, `refactor`, `docs`, `test`, `chore`, `ci`.
- **scope**, optional: the package or surface, for example `store`, `pipeline`, `web`.
- **`!`**, optional: marks a breaking change.
- **summary**: imperative, lower case, no trailing period. Say what the change does, not which files it touches.

Commits made through the GitHub API use the GraphQL `createCommitOnBranch` mutation, so they are signed.

## Pull requests

- Fill in every section of the pull request template.
- Tick every checklist box. The `PR checklist` check fails while a box is open or the checklist is missing. If a box does not apply, say why next to it and tick it.
- One concern per pull request. A separate bug, refactor or cleanup found along the way goes in its own pull request, even when it is small. Open the follow-up pull request and link it instead of folding it in.
- Keep each commit focused. Do not bundle an unrelated refactor into a fix. A real bug found next to your change goes in a separate commit.
- State the assumption when the request is ambiguous, and list what you deliberately did not touch.
- Call out any hard invariant the change comes near.
- Required CI checks and the review must pass before merge.
- Never include screenshots or images.
- In text that reaches external systems, write `ADO <number>`, never `AB#<number>`.

## Security

- Do not open a public issue for a vulnerability. Follow [SECURITY.md](SECURITY.md).
- Never commit secrets. CI scans the whole history with gitleaks.

## Reporting bugs and requesting features

Open an issue with the matching template. Redact usernames, paths, tokens and task content from any logs you paste.
