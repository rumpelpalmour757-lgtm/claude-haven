#!/usr/bin/env bash
set -euo pipefail
OUT="<home>/v2-ten-rounds/line-files/evidence/source-snapshots"
mkdir -p "$OUT"
for v in W24 W25 W26 W29 W32 main G G_baseline desktop_isolation network resume p0_test files_test; do
  d="<home>/r3/v2-files-$v"
  mkdir -p "$OUT/$v"
  for f in "$d"/internal/cage/*.mjs "$d"/internal/cage/*.py; do
    [ -f "$f" ] || continue
    cp "$f" "$OUT/$v/$(basename "$f")"
  done
  for f in ui/src/browser-uploads.jsx ui/src/file-transfer.js ui/src/api.js; do
    if [ -f "$d/$f" ]; then cp "$d/$f" "$OUT/$v/$(basename "$f")"; fi
  done
  (cd "$d" && git rev-parse HEAD) > "$OUT/$v/commit.txt"
done
