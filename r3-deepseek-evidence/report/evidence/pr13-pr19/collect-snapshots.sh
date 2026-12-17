#!/usr/bin/env bash
set -uo pipefail
REPO=<wsl-home>/r3/base
OUT=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/pr13-pr19
mkdir -p "$OUT/snapshots"
BASE=8c552b1a10fd3d20bd894a5322255b8cd3133def
P13=7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f
P19=0a9f2a3d609cd27f724a75d500eb4ce5c84e4707
for rev in base pr13 pr19; do
  case "$rev" in
    base) SHA="$BASE" ;;
    pr13) SHA="$P13" ;;
    pr19) SHA="$P19" ;;
  esac
  for path in ui/src/account-lock.mjs ui/src/account.jsx ui/src/account-lock.test.mjs ui/src/account-operation.test.mjs ui/src/locales/en.json ui/src/locales/zh-TW.json; do
    safe=$(printf '%s' "$path" | tr '/' '_')
    git -C "$REPO" show "$SHA:$path" > "$OUT/snapshots/$rev.$safe" 2>"$OUT/snapshots/$rev.$safe.err"
  done
done
find "$OUT/snapshots" -type f -printf '%f %s bytes\n' | sort
