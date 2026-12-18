#!/bin/sh
set -u
ROOT='<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-combos'
W="$HOME/r3/v2-combo-work/g22"
DOC="$ROOT/addendum-v4-windows-rollback.md"
OUT="$ROOT/evidence/v4/check-doc-privacy.out.txt"
{
  echo "doc=addendum-v4-windows-rollback.md"
  echo "command=node scripts/check-doc-privacy.mjs addendum-v4-windows-rollback.md < doc"
  sh "$ROOT/scripts/run-node.sh" "$W/scripts/check-doc-privacy.mjs" 'addendum-v4-windows-rollback.md' < "$DOC" 2>&1
  echo "exit=$?"
} > "$OUT" 2>&1
cat "$OUT"
