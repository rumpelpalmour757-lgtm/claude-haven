#!/bin/sh
set -u
W="$HOME/r3/v2-combo-work/g22"
ROOT='<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-combos'
OUT="$ROOT/evidence/v4-code-hits.txt"
mkdir -p "$ROOT/evidence/v4"
{
  echo "worktree=$W head=$(git -C "$W" rev-parse HEAD)"
  echo '--- C7/C8 case labels ---'
  grep -RIn --exclude-dir=.git -E '\bC7\b|\bC8\b|C7/|C8/|rollback|Rollback' "$W/scripts" "$W/desktop/windows" "$W/desktop/windows.tests" "$W/packaging/windows" 2>/dev/null | head -220
  echo '--- DisplayVersion / update receipt ---'
  grep -RIn --exclude-dir=.git -E 'DisplayVersion|displayVersion|update.?receipt|update-receipt|receipt|Uninstall|uninstall' "$W/scripts" "$W/desktop/windows" "$W/desktop/windows.tests" "$W/packaging/windows" "$W/internal/appupdate" 2>/dev/null | head -260
  echo '--- PreserveFiles / temp / ACL ---'
  grep -RIn --exclude-dir=.git -E 'PreserveFiles|preserveFiles|TempDirectory|tempDir|staging|ACL|AccessControl|SetAccess|icacls' "$W/scripts" "$W/desktop/windows" "$W/packaging/windows" 2>/dev/null | head -260
} > "$OUT" 2>&1
wc -l "$OUT"
