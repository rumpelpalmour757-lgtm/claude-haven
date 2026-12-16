#!/bin/bash
# Exports the routed terminal wrapper that a version's own Go code builds
# (wrapAccountNamespace), with the command replaced by R3SENTINEL.
# Usage: prepare-version.sh <worktree> <out-wrap.txt>
# Leaves the worktree as it found it.
set -euo pipefail
root=$(cd "$1" && pwd) out=$(realpath -m "$2") H=$(cd "$(dirname "$0")" && pwd)
helper=$root/internal/workbench/zz_r3_links_wrap_dump_test.go
web=$root/internal/workbench/web
made_helper= made_web=
[ -e "$helper" ] || { cp "$H/zz_r3_links_wrap_dump_test.go.txt" "$helper"; made_helper=1; }
# server.go embeds web/*, which CI builds first; an empty placeholder is enough here.
if ! ls "$web"/* >/dev/null 2>&1; then mkdir -p "$web"; echo '<!doctype html>' > "$web/index.html"; made_web=1; fi
trap '[ -z "$made_helper" ] || rm -f "$helper"; [ -z "$made_web" ] || rm -f "$web/index.html"' EXIT
(cd "$root" && R3_WRAP_ID=bbbbbbbbbbbbbbbbbbbbbbbb R3_WRAP_CMD=R3SENTINEL R3_WRAP_OUT="$out" go test -count=1 -run '^TestR3LinksDumpRoutedCommand$' ./internal/workbench >/dev/null)
grep -q R3SENTINEL "$out"
echo "wrapper $(sha256sum "$out" | cut -d' ' -f1) from $(git -C "$root" rev-parse HEAD)"
