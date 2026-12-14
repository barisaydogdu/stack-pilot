#!/usr/bin/env bash
set -eu
children=()
stop() {
  trap - EXIT INT TERM
  if (( ${#children[@]} )); then
    kill -TERM "${children[@]}" 2>/dev/null || true
    wait || true
  fi
}
trap stop EXIT
trap 'exit 0' INT TERM
./bin/stackpilot &
children+=("$!")
(cd web && exec node node_modules/vite/bin/vite.js) &
children+=("$!")
wait -n
