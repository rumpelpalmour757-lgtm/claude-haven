#!/usr/bin/env bash
# Runs the full-disk lock/logout checks (R3, PRs #9 and #13) on Linux.
# A 2 MiB tmpfs is mounted in a private mount namespace, so nothing outside
# this command sees it. Needs root or CAP_SYS_ADMIN in a user namespace
# (falls back to `unshare -Urm`). Fictitious data only.
#
# Usage: tests/r3-pr9-pr13/run-go-full-disk.sh [fixture-output-dir] [extra go test args]
set -euo pipefail
repo=$(cd "$(dirname "$0")/../.." && pwd)
out=${1:-}
shift || true
inner='set -e; d=$(mktemp -d); mount -t tmpfs -o size=2m,mode=0700 r3-full "$d"; trap "umount \"$d\"; rmdir \"$d\"" EXIT; cd "$R3_REPO"; R3_FULL_FS_DIR="$d" go test -count=1 -run "TestR3" -v "$@" ./internal/workbench/'
if [ "$(id -u)" = 0 ]; then
  R3_REPO="$repo" R3_FIXTURE_OUT="$out" unshare -m bash -c "$inner" r3 "$@"
else
  R3_REPO="$repo" R3_FIXTURE_OUT="$out" unshare -Urm bash -c "$inner" r3 "$@"
fi
