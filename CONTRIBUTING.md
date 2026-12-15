# Contributing

Thanks for helping! Bug reports, translations and pull requests are all welcome.
Issues and pull requests may be written in English or Chinese.

## Before you start

- For anything bigger than a small fix, please open an issue first so we can agree
  on the approach.
- Keep the project small: it is a focused desktop tool with no frontend build step
  and few dependencies. New dependencies need a good reason.

## Development setup

You need Go 1.27+ and the Wails CLI (`go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.2`),
or just Docker: `scripts/dev.sh <command>` runs any command in a container with the
full toolchain.

```sh
wails dev                          # run the app with live reload
scripts/test.sh                    # everything: format, vet, all Go and UI tests (needs Docker)
scripts/test.sh ./internal/beanstalk/ -run Scan   # some packages / tests only
scripts/dev.sh go test ./...       # Go unit tests only
scripts/test-frontend.sh           # UI tests only (Node.js 22+ or Docker, no npm packages)
```

On Linux, add `-tags webkit2_41` to `go` and `wails` commands (the Docker helper
already does).

Without arguments `scripts/test.sh` also fails when a test was *skipped*: integration
tests skip themselves when their server is missing. The UI tests in `test/frontend` run
the scripts of `frontend/` without a browser, with a fake backend and clock, and check
every Alpine expression in `index.html`.

`scripts/test.sh` starts beanstalkd and an OpenSSH server (the jump host) on a
private Docker network; beanstalkd is only reachable on that network, so the tunnel
tests really go through SSH. To try the app against sample data, run
`go run ./tools/seed <host:port>`; `scripts/gui-smoke.sh` does that for its screenshots.

## Pull request checklist

- `scripts/test.sh` (without arguments) passes.
- Bug fixes and new behavior come with tests, in Go or in `test/frontend`.
- **Every user-visible string is translated** into `zh-CN`, `zh-TW` and `en`:
  backend messages in `internal/i18n/i18n.go`, UI strings in `frontend/i18n.js`.
  `go test ./internal/i18n` checks that keys exist and that each call passes the
  right number of arguments.
- Nothing in the app may change a server without the user asking for it: listing,
  refreshing and estimating must stay read-only.
- UI changes work in light and dark themes and at the minimum window size
  (900×520). Screenshots in the PR description help a lot.
- Code comments are in English.
- If you changed dependencies, run `scripts/gen-notices.sh` to refresh
  `THIRD_PARTY_NOTICES.txt`.
- Add a line to the "Unreleased" section of `CHANGELOG.md`.

## Releasing

1. Update `productVersion` in `wails.json` and move the "Unreleased" changelog
   entries under the new version.
2. Run `scripts/test.sh` without arguments on the commit to release. All tests must run
   and pass; none may be skipped, disabled or left for later.
3. Tag the commit `vX.Y.Z` and push the tag. The workflow runs the same full tests
   again, and only then builds all packages and creates the GitHub release.
