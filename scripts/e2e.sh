#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")/../web"
export STACKPILOT_PORT=19473
exec node node_modules/vite/bin/vite.js
