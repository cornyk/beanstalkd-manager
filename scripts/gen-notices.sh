#!/usr/bin/env bash
# Regenerate THIRD_PARTY_NOTICES.txt from the Go modules linked into the app
# on any supported OS
# plus the vendored frontend libraries. Run after changing dependencies.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# The script below runs inside the container, so it must not expand on the host.
# shellcheck disable=SC2016
"$ROOT/scripts/dev.sh" sh -c '
set -eu
out=THIRD_PARTY_NOTICES.txt
{
  echo "Third-party software notices"
  echo "============================"
  echo
  echo "Beanstalkd Manager includes the third-party software listed below."
  echo "Each component is distributed under its own license, reproduced here."
  echo
  echo "--------------------------------------------------------------------------------"
  echo "Alpine.js 3.17.5 (frontend/vendor/alpine.min.js)"
  echo "https://github.com/alpinejs/alpine"
  echo "--------------------------------------------------------------------------------"
  cat frontend/vendor/alpine.LICENSE
  echo
  for goos in linux windows darwin; do
    GOOS=$goos CGO_ENABLED=1 go list -tags desktop,production -deps -f "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}" .
  done | sort -u |
  while read -r path version dir; do
    [ -n "$dir" ] || continue
    lic=$(ls "$dir" | grep -iE "^(licen[cs]e|copying)(\.(md|txt))?$" | head -1 || true)
    echo "--------------------------------------------------------------------------------"
    echo "$path $version"
    echo "--------------------------------------------------------------------------------"
    if [ -n "$lic" ]; then cat "$dir/$lic"; else echo "(no license file found in module)"; fi
    for n in NOTICE NOTICE.txt NOTICE.md; do
      if [ -f "$dir/$n" ]; then echo; echo "NOTICE:"; cat "$dir/$n"; fi
    done
    echo
  done
} > "$out"
grep -c "^--------" "$out" | awk "{print \$1/2 \" components\"}"
grep -B1 -A1 "no license file" "$out" || true
'
