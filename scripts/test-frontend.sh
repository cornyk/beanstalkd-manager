#!/usr/bin/env bash
# Run the tests of the UI logic (test/frontend). They need Node.js 22 or newer
# and no npm packages; without it they run in a container.
# Usage: scripts/test-frontend.sh [node --test flags]
#   e.g. scripts/test-frontend.sh --test-name-pattern console
#        scripts/test-frontend.sh --experimental-test-coverage
set -euo pipefail
cd "$(dirname "$0")/.."
node=(node)
if [ "$(node -p 'process.versions.node.split(".")[0]' 2>/dev/null || echo 0)" -lt 22 ]; then
  node=(docker run --rm -u "$(id -u):$(id -g)" -v "$PWD":/src:ro -w /src node:22-alpine node)
fi
exec "${node[@]}" --test "$@" 'test/frontend/*.test.js'
