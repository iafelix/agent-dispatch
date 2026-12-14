# Security policy

## Reporting a vulnerability

Do not open a public issue. Use GitHub private vulnerability reporting on this repository (Security tab, "Report a vulnerability"). Include steps to reproduce and the affected version or commit.

## Threat model summary

- Card text, diffs, comments and agent output are untrusted input and can carry prompt injection.
- Agents run as subprocesses with a stripped environment and no tracker credentials.
- Tracker writes happen only from Go, after a previewed approval.
- The HTTP API binds to localhost and requires a token.
- Secrets are never stored in the database, config files, logs or prompts.

## Automated checks

CI runs govulncheck, Trivy (dependencies and misconfiguration), gitleaks over the full history and Semgrep on every pull request. Dependabot opens one pull request per dependency update.
