#!/bin/bash
# v2 of prepare-version.sh for versions with account confinement (8b503ff+).
# Exports the routed and the shared-network terminal commands that the
# version's own Go code builds, with the command replaced by R3SENTINEL.
# Usage: prepare-version-v2.sh <worktree> <routed-id> <shared-id> <out-routed.txt> <out-shared.txt>
# Leaves the worktree as it found it.
set -euo pipefail
root=$(cd "$1" && pwd) H=$(cd "$(dirname "$0")" && pwd)
id=$2 shared=$3 out=$(realpath -m "$4") sout=$(realpath -m "$5")
helper=$root/internal/workbench/zz_r3_links_wrap_dump_v2_test.go
web=$root/internal/workbench/web
made_helper= made_web=
[ -e "$helper" ] || { cp "$H/zz_r3_links_wrap_dump_v2_test.go.txt" "$helper"; made_helper=1; }
if ! ls "$web"/* >/dev/null 2>&1; then mkdir -p "$web"; echo '<!doctype html>' > "$web/index.html"; made_web=1; fi
trap '[ -z "$made_helper" ] || rm -f "$helper"; [ -z "$made_web" ] || rm -f "$web/index.html"; rmdir "$web" 2>/dev/null || :' EXIT
(cd "$root" && R3_WRAP_ID=$id R3_WRAP_SHARED_ID=$shared R3_WRAP_CMD=R3SENTINEL R3_WRAP_OUT="$out" R3_WRAP_SHARED_OUT="$sout" \
  go test -count=1 -run '^TestR3LinksDumpConfinedCommands$' ./internal/workbench >/dev/null)
grep -q R3SENTINEL "$out"; grep -q R3SENTINEL "$sout"
echo "routed $(sha256sum "$out" | cut -d' ' -f1) shared $(sha256sum "$sout" | cut -d' ' -f1) from $(git -C "$root" rev-parse HEAD)"
