#!/usr/bin/env bash
set -eu
stop() {
  trap - EXIT INT TERM
  # Only signal jobs that are still ours, even if Vite exited long ago.
  local pid
  for pid in $(jobs -pr); do
    kill -TERM "$pid" 2>/dev/null || true
  done
  wait || true
}
trap stop EXIT
trap 'exit 0' INT TERM
./bin/stackpilot &
backend=$!
(cd web && exec node node_modules/vite/bin/vite.js) &
# Vite may be restarted independently. Only backend exit ends the session.
wait "$backend"
