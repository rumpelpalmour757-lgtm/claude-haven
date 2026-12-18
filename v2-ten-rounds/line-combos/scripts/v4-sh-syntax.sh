#!/bin/sh
set -u
ROOT='<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-combos'
OUT="$ROOT/evidence/v4/sh-syntax.out.txt"
{
  echo 'command=sh -n <each line-combos script>'
  status=0
  for f in "$ROOT"/scripts/*.sh; do
    sh -n "$f" 2>&1
    rc=$?
    printf '%s\t%s\n' "$rc" "$(basename "$f")"
    [ $rc -ne 0 ] && status=1
  done
  echo "overall_exit=$status"
} > "$OUT" 2>&1
cat "$OUT"
