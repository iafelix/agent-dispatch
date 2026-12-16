#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"

pidfile=data/dispatch.pid
[ -f "$pidfile" ] || { echo "dispatch is not running (no $pidfile)."; exit 0; }
pid=$(cat "$pidfile")
command_line=
if [[ "$pid" =~ ^[0-9]+$ ]]; then
  command_line=$(ps -p "$pid" -o command= 2>/dev/null || true)
fi
if [[ "$command_line" != *dispatch*serve* ]]; then
  rm -f "$pidfile"
  echo "dispatch is not running (stale $pidfile removed)."
  exit 0
fi
kill "$pid"
for _ in $(seq 1 50); do
  if ! kill -0 "$pid" 2>/dev/null; then
    rm -f "$pidfile"
    echo "dispatch stopped (PID $pid)."
    exit 0
  fi
  sleep 0.2
done
echo "error: dispatch (PID $pid) did not stop within 10s." >&2
exit 1
