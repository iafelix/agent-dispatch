## Thinking path

<!-- Trace from the project goal to this change, one short line per step, each following from the one before. End with the benefit. -->

> -
> -

## Linked work

<!-- `Fixes #123`, `Refs #123`, or `ADO: [<number>](https://dev.azure.com/<org>/<project>/_workitems/edit/<number>)`. If there is no issue, describe the problem here. Do not reference private issues in a public repository. -->

-

## Related work searched

<!-- Duplicate or related issues and pull requests you found and how this one differs, or "none found". -->

-

## What changed

<!-- One bullet per logical unit. -->

-

## Verification

<!-- Commands you ran and their results. For a fix, say how the failing test looked before the change. Say what you skipped and why. -->

-

## Invariants and risks

<!-- Name any hard invariant from AGENTS.md this change comes near. Mention migrations, breaking changes and behavior shifts, or write "Low risk". -->

-

## Not touched

<!-- What you deliberately left alone, and any assumption you made. -->

-

## Model used

<!-- Provider, exact model and version, context size and any extra capability, or "none". Do not guess values the runtime did not report. -->

-

## Checklist

<!-- Tick every box. The `PR checklist` check fails while one is open. CI results are enforced by the required checks, so there is no box for them. -->

- [ ] The thinking path traces from the project goal to this change
- [ ] Related issues and pull requests were searched and linked
- [ ] Tests were written first and pass
- [ ] `gofmt`, `go vet`, `golangci-lint` and `go test ./...` pass
- [ ] Contracts are synchronized across store, API and UI
- [ ] Docs are updated when behavior or commands changed
- [ ] This pull request has one concern; unrelated fixes are in their own pull request
- [ ] The branch name describes the change and has no private identifiers
- [ ] No secrets, private identifiers or screenshots in this change
- [ ] Review comments are addressed, or there are none
