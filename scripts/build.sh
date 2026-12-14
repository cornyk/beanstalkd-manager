#!/usr/bin/env bash
# Build release packages into dist/.
#   scripts/build.sh               on macOS: darwin + windows; on Linux: linux + linux-arm64 + windows
#   scripts/build.sh linux         linux/amd64 binary and .deb (Docker dev image)
#   scripts/build.sh linux-arm64   linux/arm64 binary and .deb (Docker cross-compilation image)
#   scripts/build.sh windows       windows/amd64 and windows/arm64 .exe (Docker; local wails on macOS)
#   scripts/build.sh darwin        darwin/amd64 and darwin/arm64 .app zips (must run on macOS)
#   scripts/build.sh all           everything (needs macOS for darwin)
# The Linux builds link WebKit2GTK 4.1; arm64 is cross-compiled with an
# aarch64 toolchain. Windows needs no cgo and is cross-compiled. macOS needs
# the Apple SDK and must build on a Mac.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
VERSION="$(sed -n 's/.*"productVersion": *"\([^"]*\)".*/\1/p' wails.json)"
PRODUCT="$(sed -n 's/.*"productName": *"\([^"]*\)".*/\1/p' wails.json)"
DIST="$ROOT/dist"
mkdir -p "$DIST"
OS="$(uname -s)"
FLAGS=(-trimpath -skipbindings -ldflags "-s -w")

wails_local() { command -v wails >/dev/null || { echo "wails not found; install it with: go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.2" >&2; exit 1; }; wails "$@"; }
wails_docker() { "$ROOT/scripts/dev.sh" wails "$@"; }
in_arm64_image() {
  BSM_DEV_IMAGE=bsm-dev-arm64:latest BSM_DEV_DOCKERFILE="$ROOT/build/docker/Dockerfile.arm64" "$ROOT/scripts/dev.sh" "$@"
}

build_linux() {
  # webkit2_41: link WebKit2GTK 4.1, available on Debian 12+, Ubuntu 22.04+ and Fedora.
  wails_docker build -platform linux/amd64 -tags webkit2_41 "${FLAGS[@]}" -o bsm-linux
  cp build/bin/bsm-linux "$DIST/bsm-$VERSION-linux-amd64"
  "$ROOT/scripts/dev.sh" scripts/package-deb.sh amd64 "dist/bsm-$VERSION-linux-amd64" dist
}

build_linux_arm64() {
  # The Wails CLI does not cross-compile Linux targets; `wails build` amounts to
  # this go build for a project without a frontend build step.
  in_arm64_image go build -tags desktop,production,webkit2_41 -trimpath -ldflags "-s -w" -o build/bin/bsm-linux-arm64 .
  cp build/bin/bsm-linux-arm64 "$DIST/bsm-$VERSION-linux-arm64"
  "$ROOT/scripts/dev.sh" scripts/package-deb.sh arm64 "dist/bsm-$VERSION-linux-arm64" dist
}

build_windows() {
  if [ "$OS" = Darwin ]; then w=wails_local; else w=wails_docker; fi
  for arch in amd64 arm64; do
    $w build -platform "windows/$arch" "${FLAGS[@]}" -o "bsm-$arch.exe"
    cp "build/bin/bsm-$arch.exe" "$DIST/bsm-$VERSION-windows-$arch.exe"
  done
}

build_darwin() {
  [ "$OS" = Darwin ] || { echo "macOS packages must be built on macOS" >&2; exit 1; }
  for arch in amd64 arm64; do
    rm -rf build/bin/*.app
    wails_local build -platform "darwin/$arch" "${FLAGS[@]}"
    apps=(build/bin/*.app)
    # Wails names the bundle after the project ("beanstalkd-manager.app"); the
    # Dock and Finder show the bundle's file name, so use the product name.
    app="build/bin/$PRODUCT.app"
    [ "${apps[0]}" = "$app" ] || mv "${apps[0]}" "$app"
    ditto -c -k --keepParent "$app" "$DIST/bsm-$VERSION-darwin-$arch.zip"
  done
}

target="${1:-default}"
case "$target" in
  linux) build_linux ;;
  linux-arm64) build_linux_arm64 ;;
  windows) build_windows ;;
  darwin) build_darwin ;;
  default) if [ "$OS" = Darwin ]; then build_darwin; build_windows; else build_linux; build_linux_arm64; build_windows; fi ;;
  all) build_darwin; build_windows; build_linux; build_linux_arm64 ;;
  *) echo "unknown target: $target (use linux, linux-arm64, windows, darwin or all)" >&2; exit 1 ;;
esac
ls -lh "$DIST"
