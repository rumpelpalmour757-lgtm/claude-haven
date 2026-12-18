#!/bin/sh
set -u
ROOT='<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-combos'
W="$HOME/r3/v2-combo-work/g22"
OUT="$ROOT/evidence/v4/check-script-syntax.out.txt"
{
  echo 'command=node scripts/check-script-syntax.mjs <our sh scripts>'
  sh "$ROOT/scripts/run-node.sh" "$W/scripts/check-script-syntax.mjs" \
    "$ROOT/scripts/v4-remote-heads.sh" "$ROOT/scripts/v4-deps.sh" "$ROOT/scripts/v4-combos-static.sh" "$ROOT/scripts/v4-safe-run.sh" "$ROOT/scripts/v4-doc-privacy.sh" 2>&1
  echo "exit=$?"
} > "$OUT" 2>&1
cat "$OUT"
