#!/bin/sh
set -u
ROOT='<home>/v2-ten-rounds/line-combos'
OUT="$ROOT/evidence/interface"
mkdir -p "$OUT"
WORK="$HOME/r3/v2-combo-work"
FILES='internal/cage/browser-downloads.mjs internal/cage/save-download.py internal/cage/browser-agent.mjs internal/cage/browser-profiles.mjs internal/cage/browser-login.mjs internal/workbench/browser_profiles_http.go internal/workbench/claude_accounts_http.go ui/src/file-transfer.mjs ui/src/mobile-desktop-upload.mjs'
for wt in main p18 g22 pr19 identity network resume; do
  for f in $FILES; do
    if [ -f "$WORK/$wt/$f" ]; then
      grep -nE 'sourceRelPath|sourceDir|source_dir|taskId|taskID|profileId|profileID|archive|cancel|failure|failed|receipt|download' "$WORK/$wt/$f" > "$OUT/$wt.$(echo "$f" | tr '/' '_').lines.txt" 2>/dev/null || true
    fi
  done
done
{
  echo "timestamp=$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
  echo '--- sourceRelPath occurrences (all tracked files of each worktree) ---'
  for wt in main p18 g22 pr19 pr13 identity isolation network resume deskint testp0 testfiles; do
    n=$(grep -RIl --exclude-dir=.git 'sourceRelPath' "$WORK/$wt" 2>/dev/null | wc -l)
    echo "$wt files_with_sourceRelPath=$n"
    grep -RIn --exclude-dir=.git 'sourceRelPath' "$WORK/$wt" 2>/dev/null | head -20 | sed "s|^$WORK/$wt/||"
  done
  echo '--- grep for taskNo/taskNumber/profileTag/sourceRelPath in p18 ---'
  grep -RIn --exclude-dir=.git -E 'sourceRelPath|taskNumber|taskNo|profileTag|sourceRel|sourceDir' "$WORK/p18/internal" "$WORK/p18/ui" 2>/dev/null | head -120
} > "$OUT/interface-calls.txt" 2>&1
echo "written $OUT"
