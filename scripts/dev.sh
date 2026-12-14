#!/usr/bin/env bash
# Run a command inside the development image (Go + Wails CLI + GTK/WebKit headers).
# Use this when Go is not installed on the host, e.g.: scripts/dev.sh go test ./...
# Extra `docker run` flags can be passed through BSM_DOCKER_ARGS.
# BSM_DEV_IMAGE / BSM_DEV_DOCKERFILE select another image, e.g. the linux/arm64
# cross-compilation image (see scripts/build.sh).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
IMAGE="${BSM_DEV_IMAGE:-bsm-dev:latest}"
DOCKERFILE="${BSM_DEV_DOCKERFILE:-$ROOT/build/docker/Dockerfile.dev}"
UID_GID="$(id -u):$(id -g)"

if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  docker build -t "$IMAGE" -f "$DOCKERFILE" "$ROOT/build/docker"
fi

# The Go cache volume is created root-owned; hand it to the current user once so the
# build can run unprivileged (also needed on fresh CI machines).
docker run --rm -v bsm-gocache:/cache "$IMAGE" sh -c \
  "mkdir -p /cache/build /cache/mod && [ \"\$(stat -c %u:%g /cache/mod)\" = '$UID_GID' ] || chown -R '$UID_GID' /cache"

# shellcheck disable=SC2086 # BSM_DOCKER_ARGS is intentionally word-split
exec docker run --rm ${BSM_DOCKER_ARGS:-} \
  -u "$UID_GID" -e HOME=/tmp -e GOCACHE=/cache/build -e GOMODCACHE=/cache/mod -e "GOFLAGS=-buildvcs=false -tags=webkit2_41" \
  -v bsm-gocache:/cache -v "$ROOT":/src -w /src "$IMAGE" "$@"
