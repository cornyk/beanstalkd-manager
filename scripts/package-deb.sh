#!/usr/bin/env bash
# Package a Linux build as a .deb (Debian 12+, Ubuntu 22.04+ and derivatives).
# Usage: scripts/package-deb.sh <amd64|arm64> <binary> <output dir>
# Needs only dpkg-deb; scripts/build.sh runs it inside the dev image.
#
# The package installs the program as /usr/bin/beanstalkd-manager with a
# menu entry and icons, and declares its libraries as dependencies so that
# `apt install ./beanstalkd-manager_<version>_<arch>.deb` pulls in WebKitGTK.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ARCH="${1:?usage: package-deb.sh <amd64|arm64> <binary> <output dir>}"
BIN="${2:?binary missing}"
OUT="${3:?output dir missing}"
case "$ARCH" in amd64 | arm64) ;; *) echo "unsupported architecture: $ARCH" >&2; exit 1 ;; esac

NAME=beanstalkd-manager
VERSION="$(sed -n 's/.*"productVersion": *"\([^"]*\)".*/\1/p' "$ROOT/wails.json")"
STAGE="$(mktemp -d)"
trap 'rm -rf "$STAGE"' EXIT
chmod 755 "$STAGE" # mktemp creates 0700; this becomes the package's "/" entry

install -Dm755 "$BIN" "$STAGE/usr/bin/$NAME"
install -Dm644 "$ROOT/build/linux/$NAME.desktop" "$STAGE/usr/share/applications/$NAME.desktop"
for size in 48 128 256 512; do
  install -Dm644 "$ROOT/build/linux/icons/$size.png" "$STAGE/usr/share/icons/hicolor/${size}x${size}/apps/$NAME.png"
done
install -Dm644 "$ROOT/docs/icon.svg" "$STAGE/usr/share/icons/hicolor/scalable/apps/$NAME.svg"

DOC="$STAGE/usr/share/doc/$NAME"
install -Dm644 "$ROOT/THIRD_PARTY_NOTICES.txt" "$DOC/THIRD_PARTY_NOTICES.txt"
{
  cat <<EOF
Format: https://www.debian.org/doc/packaging-manuals/copyright-format/1.0/
Upstream-Name: Beanstalkd Manager

Files: *
Copyright: The Beanstalkd Manager Authors
License: MIT
 Third-party components and their licenses are listed in
 /usr/share/doc/$NAME/THIRD_PARTY_NOTICES.txt.

License: MIT
EOF
  # The license text, indented as a Debian copyright paragraph ("." for blank lines).
  sed -e 's/^$/./' -e 's/^/ /' "$ROOT/LICENSE"
} > "$DOC/copyright"
chmod 644 "$DOC/copyright"

# libc 2.34 is the newest symbol version the binary uses (checked with objdump -T).
# Ubuntu 24.04 renamed GLib and GTK for the 64-bit time_t transition ("t64"),
# hence the alternatives.
mkdir -p "$STAGE/DEBIAN"
cat > "$STAGE/DEBIAN/control" <<EOF
Package: $NAME
Version: $VERSION
Architecture: $ARCH
Maintainer: The Beanstalkd Manager Authors <noreply@beanstalkd-manager.invalid>
Installed-Size: $(du -sk --apparent-size --exclude=DEBIAN "$STAGE" | cut -f1)
Depends: libc6 (>= 2.34), libglib2.0-0t64 | libglib2.0-0, libgtk-3-0t64 | libgtk-3-0, libwebkit2gtk-4.1-0, libjavascriptcoregtk-4.1-0, libsoup-3.0-0
Section: net
Priority: optional
Description: Desktop manager for beanstalkd job queues
 Inspect tubes and jobs, put, edit, move, kick, bury and delete jobs, and run
 protocol commands in a console, directly or through an SSH jump host.
 Job bodies in JSON, Laravel, PHP serialize, MessagePack, XML and other
 formats are decoded. The interface is available in English, Simplified
 Chinese and Traditional Chinese.
EOF

mkdir -p "$OUT"
DEB="$OUT/${NAME}_${VERSION}_${ARCH}.deb"
dpkg-deb --root-owner-group -Zxz --build "$STAGE" "$DEB" >/dev/null
echo "$DEB"
