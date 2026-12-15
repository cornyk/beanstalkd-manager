# Sourced by test.sh: full_tests runs everything that must pass before a commit
# or a release. A test that is skipped counts as a failure: the integration
# tests skip themselves when their servers are missing, and a release must not
# go out with tests that did not run.
# Usage: full_tests <function that runs its arguments with the test servers>
full_tests() {
  local run="$1" log out unformatted failed=0
  log="$(mktemp)"

  echo "== gofmt, go vet"
  unformatted="$("$ROOT/scripts/dev.sh" gofmt -l .)"
  if [ -n "$unformatted" ]; then echo "not formatted:"; echo "$unformatted"; failed=1; fi
  "$ROOT/scripts/dev.sh" go vet ./... || failed=1

  echo "== Go tests"
  mkdir -p "$ROOT/build/bin" # not in git
  if ! "$run" go test -v -count=1 -coverpkg=./... -coverprofile=build/bin/cover.out ./... >"$log" 2>&1; then
    cat "$log"
    failed=1
  fi
  grep -E '^(ok|FAIL)[[:space:]]|^--- FAIL' "$log" | sed -E 's/[[:space:]]+coverage: .*//' || true
  "$ROOT/scripts/dev.sh" go tool cover -func=build/bin/cover.out | sed -nE 's/^total:.*[[:space:]]([0-9.]+%)$/coverage: \1/p' || true
  rm -f "$ROOT/build/bin/cover.out"
  if grep -E '^[[:space:]]*--- SKIP' "$log"; then
    echo "error: the Go tests above were skipped"
    failed=1
  fi
  rm -f "$log" # no trap: the test servers have one

  echo "== UI tests"
  if ! out="$("$ROOT/scripts/test-frontend.sh" --test-reporter=tap 2>&1)"; then
    echo "$out"
    failed=1
  fi
  echo "$out" | grep -E '^# (tests|pass|fail|skipped|todo) ' || { echo "error: no UI test result"; failed=1; }
  if ! echo "$out" | grep -qE '^# tests [1-9]' || echo "$out" | grep -qE '^# (cancelled|skipped|todo) [1-9]'; then
    echo "error: UI tests are missing or were skipped"
    failed=1
  fi

  if [ "$failed" != 0 ]; then echo "FAILED: not ready for a commit or a release"; return 1; fi
  echo "All tests passed, none skipped."
}
