#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"

step() { printf '\n==> %s\n' "$1"; }
die() { printf 'error: %s\n' "$1" >&2; exit 1; }
require() { command -v "$1" >/dev/null 2>&1 || die "$1 is required. $2"; }

case "${SKIP_TESTS:-0}" in
  0|1) ;;
  *) die "SKIP_TESTS must be 0 or 1." ;;
esac

step "preflight"
require go "Install the Go version specified in go.mod."
require npm "Install the Node.js version specified in web/.nvmrc."
require git "Install Git."
if [ "${SKIP_TESTS:-0}" != "1" ]; then
  require golangci-lint "Install golangci-lint, or explicitly use SKIP_TESTS=1."
  require shellcheck "Install ShellCheck, or explicitly use SKIP_TESTS=1."
  require python3 "Install Python 3, or explicitly use SKIP_TESTS=1."
fi
if ! command -v gh >/dev/null 2>&1; then
  printf 'warning: gh is unavailable; signed self-update checks will warn and continue.\n'
fi

version=dev
if [ -z "$(git status --porcelain --untracked-files=normal)" ]; then
  baseline=v0.0.0
  tags=$(git tag --merged HEAD --sort=-version:refname)
  while IFS= read -r tag; do
    if [[ "$tag" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
      baseline=$tag
      break
    fi
  done <<< "$tags"
  version="$baseline+source.$(git rev-parse --short=12 HEAD)"
else
  printf 'warning: checkout has local changes; self-update disabled for this build.\n'
fi

step "web dependencies, checks, and build"
(
  cd web
  npm ci
  if [ "${SKIP_TESTS:-0}" != "1" ]; then
    npm run lint
    npm run typecheck
    npm test
  fi
  npm run build
)

if [ "${SKIP_TESTS:-0}" = "1" ]; then
  printf 'warning: SKIP_TESTS=1; skipping tests, vet, and lint.\n'
else
  step "Go and launcher checks"
  go vet ./...
  go test -race ./...
  golangci-lint run ./...
  shellcheck start.sh
  python3 -m unittest discover -s scripts -p 'test_*.py'
fi

step "build dispatch ($version)"
# Keep the previous executable intact if the build fails.
binary=$(mktemp ./.dispatch.XXXXXX)
trap 'rm -f "$binary"' EXIT
go build -ldflags "-X main.version=$version" -o "$binary" ./cmd/dispatch
chmod 755 "$binary"
mv -f "$binary" ./dispatch
trap - EXIT

step "start server (Ctrl-C to stop)"
exec ./dispatch serve "$@"
