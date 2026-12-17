#!/usr/bin/env bash
set -uo pipefail
REPO=<wsl-home>/r3/base
OUT=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/pr13-pr19
SHA=0a9f2a3d609cd27f724a75d500eb4ce5c84e4707
for path in package.json ui/package.json ui/package-lock.json go.mod README.md; do
  safe=$(printf '%s' "$path" | tr '/' '_')
  git -C "$REPO" show "$SHA:$path" > "$OUT/snapshots/pr19.$safe" 2>"$OUT/snapshots/pr19.$safe.err"
done
find "$OUT/snapshots" -maxdepth 1 -type f -name 'pr19.*' -printf '%f %s bytes\n' | sort
