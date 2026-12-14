# Agent notes

Desktop manager for beanstalkd job queues. Go + Wails v2 backend, plain
HTML/CSS/JS frontend (Alpine.js, no build step). See README.md for the user view and
CONTRIBUTING.md for the PR checklist.

## Commands (verified)

| Task | Command |
|------|---------|
| Unit tests | `scripts/dev.sh go test ./...` |
| All tests incl. integration (Docker: beanstalkd + SSH jump host) | `scripts/test.sh` (or `scripts/test.sh ./internal/x/ -run Name`) |
| Vet / format | `scripts/dev.sh go vet ./...`, `scripts/dev.sh gofmt -l .` |
| Linux + Windows packages | `scripts/build.sh` (on Linux, via Docker): Linux amd64/arm64 binaries and .deb, Windows amd64/arm64 |
| macOS packages | `scripts/build.sh darwin` (macOS only) or the GitHub Actions workflow |
| GUI screenshots on Xvfb | `scripts/build.sh linux && scripts/gui-smoke.sh <dir> [scripts/gui-steps/readme.sh]` |
| Third-party notices | `scripts/gen-notices.sh` |

`scripts/dev.sh` runs commands in the `bsm-dev` image (Go 1.27, Wails CLI, GTK/WebKit2GTK 4.1)
and sets `-tags=webkit2_41`. linux/arm64 is cross-compiled in `bsm-dev-arm64`
(`build/docker/Dockerfile.arm64`). Test servers come from `build/docker/test`
(Alpine beanstalkd 1.13 + OpenSSH; `PerSourcePenalties no`, or the wrong-password
tests make sshd refuse the following connections).

## Layout

- `main.go` – Wails setup; `app.go` config, connections, host keys; `queue.go` overview,
  job listing and changes; `ops.go` long operations (clear, export, import) with
  progress events; `console.go` the protocol console; `errors.go` user-facing errors;
  `settings.go` theme/language.
- `internal/beanstalk` – protocol client. `Conn` is single-user; `Pool` hands out
  connections and resets them to `use default`. Pipelined `StatsJobs`/`PeekMany`,
  `Scan` (IDs downwards), `NewestID` (estimate, never writes), `Replace` (edit/move
  keeping state via `reserve-job`).
- `internal/tunnel` – SSH jump host (x/crypto/ssh), known_hosts, keep-alive, reconnect.
- `internal/payload` – body format detection and rendering (JSON-like text).
- `internal/config` – strict YAML parsing; `edit.go` rewrites single entries of the
  node tree (keeps comments, never returns passwords).
- `internal/i18n` – backend messages; `frontend/i18n.js` – UI strings. Keep zh-CN,
  zh-TW and en in sync; tests check keys and argument counts (also for `tr(err, key, …)`).
- `frontend/` – `index.html`, `app.js` (one Alpine component), `format.js`
  (highlighting, durations, byte helpers), `icons.js`, `style.css`.

## Conventions

- Code comments in English. User-visible text always through i18n.
- Nothing may write to a server unless the user asked for that change (the user
  rejected a probe put for finding the newest ID).
- Passwords never reach the frontend (`ConnInfo` and `config.Form` carry none).
- Errors shown to users go through `friendly`/`jobError`/`tr` in `errors.go`.
