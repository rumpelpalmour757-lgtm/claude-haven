#!/bin/sh
set -u
W="$HOME/r3/v2-combo-work/g22"
ROOT='<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-combos'
OUT="$ROOT/evidence/v4"
for f in check-doc-privacy.mjs check-script-syntax.mjs check-repository-files.mjs check-version.mjs check-native-actions.mjs; do
  cp "$W/scripts/$f" "$OUT/g22-scripts_$f"
done
{
  echo '--- usage/CLI lines ---'
  for f in check-doc-privacy.mjs check-script-syntax.mjs check-repository-files.mjs check-version.mjs check-native-actions.mjs; do
    echo "== $f =="
    grep -nE 'Usage|usage|process.argv|process.stdin|exitCode|console.error' "$W/scripts/$f" | head -40
  done
} > "$OUT/v4-static-test-usage.txt" 2>&1
cat "$OUT/v4-static-test-usage.txt"
