#!/usr/bin/env bash
# Run the tests: unit tests plus integration tests against a real beanstalkd,
# reached directly and through an SSH jump host (see scripts/lib-testserver.sh).
# Usage: scripts/test.sh                              everything that must pass before a commit or a
#                                                     release: format, vet, all Go and UI tests;
#                                                     skipped tests count as failures
#        scripts/test.sh [packages] <go test flags>   Go tests only (default packages: ./...)
set -euo pipefail
full=0; [ $# -gt 0 ] || full=1
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck source=scripts/lib-testserver.sh
source "$ROOT/scripts/lib-testserver.sh"

# Packages first (./...), then flags.
if [ "${1:-}" = "" ] || [ "${1#./}" = "$1" ]; then set -- ./... "$@"; fi

KEYS="$ROOT/build/testkeys"
start_test_servers bsm-test-net bsm-test "$KEYS"

with_servers() {
  BSM_DOCKER_ARGS="--network bsm-test-net -e BSM_TEST_BEANSTALKD=$BS_ADDR -e BSM_TEST_SSH=$SSH_ADDR \
  -e BSM_TEST_SSH_USER=$SSH_USER -e BSM_TEST_SSH_PASSWORD=$SSH_PASSWORD -e BSM_TEST_SSH_KEY=/src/build/testkeys/id_ed25519" \
    "$ROOT/scripts/dev.sh" "$@"
}
if [ "$full" = 1 ]; then
  # shellcheck source=scripts/lib-fulltest.sh
  source "$ROOT/scripts/lib-fulltest.sh"
  full_tests with_servers
else
  with_servers go test "$@"
fi
