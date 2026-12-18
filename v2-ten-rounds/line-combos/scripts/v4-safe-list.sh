#!/bin/sh
set -u
W="$HOME/r3/v2-combo-work/g22"
ROOT='<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-combos'
OUT="$ROOT/evidence/v4-safe-tests.txt"
{
  echo "worktree=$W head=$(git -C "$W" rev-parse HEAD)"
  echo '--- candidate safe/static test scripts ---'
  ls "$W/scripts" | grep -Ei 'check|privacy|doc|static|parse|lint|verify' | head -80
  echo '--- go updater-related tests (names) ---'
  grep -Rho --include='*_test.go' 'func Test[A-Za-z0-9_]*' "$W/internal" | sed 's/func //' | sort -u | grep -Ei 'Update|Updater|Install|Rollback|Receipt' | head -120
} > "$OUT" 2>&1
cat "$OUT"
