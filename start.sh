#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"

step() { printf '\n==> %s\n' "$1"; }
die() { printf 'error: %s\n' "$1" >&2; exit 1; }
require() { command -v "$1" >/dev/null 2>&1 || die "$1 is required. $2"; }

pidfile=data/dispatch.pid
logfile=data/dispatch.log
foreground=0
follow=0
serve_args=()
for arg in "$@"; do
  case "$arg" in
    --foreground) foreground=1 ;;
    --logs) follow=1 ;;
    *) serve_args+=("$arg") ;;
  esac
done
if [ "$foreground" = 1 ] && [ "$follow" = 1 ]; then
  die "--foreground and --logs cannot be combined; the foreground server already prints its logs."
fi

# A recycled PID must not be mistaken for a running server.
running_pid() {
  local pid
  [ -f "$pidfile" ] || return 1
  pid=$(cat "$pidfile")
  [[ "$pid" =~ ^[0-9]+$ ]] || return 1
  case "$(ps -p "$pid" -o command= 2>/dev/null)" in
    *dispatch*serve*) printf '%s' "$pid" ;;
    *) return 1 ;;
  esac
}

if [ "$foreground" != 1 ] && pid=$(running_pid); then
  die "dispatch is already running (PID $pid). Stop it with ./stop.sh."
fi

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
  shellcheck start.sh stop.sh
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

if [ "$foreground" = 1 ]; then
  step "start server (Ctrl-C to stop)"
  exec ./dispatch serve ${serve_args[@]+"${serve_args[@]}"}
fi

step "start server in background"
mkdir -p data
nohup ./dispatch serve ${serve_args[@]+"${serve_args[@]}"} >>"$logfile" 2>&1 </dev/null &
pid=$!
disown "$pid" 2>/dev/null || true
printf '%s\n' "$pid" > "$pidfile"
sleep 1
if ! kill -0 "$pid" 2>/dev/null; then
  rm -f "$pidfile"
  tail -n 20 "$logfile" >&2
  die "dispatch exited during startup. See $logfile."
fi
printf 'dispatch is running (PID %s). Logs: %s. Stop: ./stop.sh\n' "$pid" "$logfile"
if [ "$follow" = 1 ]; then
  exec tail -n 20 -f "$logfile"
fi
