#!/usr/bin/env bash
# GUI smoke test: starts beanstalkd (filled with sample jobs) and an SSH jump
# host, runs the Linux build on a virtual display (Xvfb) and takes screenshots.
# Usage: scripts/gui-smoke.sh <output dir> [steps script]
#   The steps script runs inside the container (bash) and can use:
#   launch <theme> <lang> | shot <name> [delay] | quit | x <xdotool args>
#   Without it, one screenshot per theme (light/dark) × language is taken.
# Requires `scripts/build.sh linux` first.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT="$(mkdir -p "${1:?usage: gui-smoke.sh <output dir> [steps]}" && cd "$1" && pwd)"
STEPS="${2:-}"
bins=("$ROOT"/dist/bsm-*-linux-amd64)
BIN="${bins[-1]}"
[ -x "$BIN" ] || { echo "no Linux build in dist/; run scripts/build.sh linux first" >&2; exit 1; }
# shellcheck source=scripts/lib-testserver.sh
source "$ROOT/scripts/lib-testserver.sh"
NET=bsm-gui-net
start_test_servers "$NET" bsm-gui "$ROOT/build/testkeys"

# Sample jobs, plus a "worker" that keeps three jobs reserved while the test runs.
BSM_DOCKER_ARGS="--network $NET -d --name bsm-gui-worker" "$ROOT/scripts/dev.sh" go run ./tools/seed -hold 1800 "$BS_ADDR" >/dev/null
for _ in $(seq 120); do docker logs bsm-gui-worker 2>&1 | grep -q holding && break; sleep 1; done
docker logs bsm-gui-worker 2>&1 | grep -q holding || { docker logs bsm-gui-worker >&2; exit 1; }

host="${BS_ADDR%:*}"
mkdir -p "$OUT/cfg"
rm -f "$OUT/cfg/known_hosts"
cat > "$OUT/cfg/config.yaml" <<YAML
# Test connections (throw-away Docker network)
connections:
  - name: Local
    host: $host
  - name: Production (jump host)
    host: $host
    ssh:
      host: ${SSH_ADDR%:*}
      user: $SSH_USER
      password: $SSH_PASSWORD
  - name: Production (read-only)
    host: $host
    read_only: true
  - name: Staging (offline)
    host: $host
    port: 1
YAML

if [ -n "$STEPS" ]; then cp "$STEPS" "$OUT/steps.sh"; else
cat > "$OUT/steps.sh" <<'STEPS'
for theme in light dark; do
  for lang in zh-CN zh-TW en; do
    launch "$theme" "$lang"
    x mousemove 120 104 click 1
    sleep 1.5
    x mousemove 420 300 click 1   # the "orders" tube
    sleep 1
    x mousemove 700 330 click 1   # first job
    shot "$theme-$lang" 2
    quit
  done
done
STEPS
fi

docker run --rm --network "$NET" -u "$(id -u):$(id -g)" -e HOME=/tmp \
  -e BSM_CONFIG=/out/cfg/config.yaml -e WEBKIT_DISABLE_COMPOSITING_MODE=1 \
  -v "$OUT":/out -v "$BIN":/app/bsm:ro bsm-guitest:latest bash -c '
    Xvfb :99 -screen 0 1280x800x24 >/dev/null 2>&1 &
    export DISPLAY=:99; sleep 1
    APP=
    launch() {  # launch <theme> <lang>
      printf "{\"theme\":\"%s\",\"language\":\"%s\"}" "$1" "$2" > /out/cfg/settings.json
      /app/bsm >>/out/app.log 2>&1 & APP=$!
      sleep 5
    }
    quit() { kill $APP 2>/dev/null; wait $APP 2>/dev/null; APP=; }
    shot() { sleep "${2:-1.5}"; import -window root "/out/$1.png"; }
    x() { xdotool "$@"; }
    source /out/steps.sh
    [ -n "$APP" ] && quit
    true
  '
ls "$OUT"/*.png
