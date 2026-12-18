#!/bin/sh
set -u
MIRROR="$HOME/r3/v2-combo-mirror.git"
ROOT='<home>/v2-ten-rounds/line-combos'
OUT="$ROOT/evidence/patch-search.txt"
{
  echo "timestamp=$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
  echo '--- refs with patch/fix/desktop/gemini keywords ---'
  git -C "$MIRROR" for-each-ref --format='%(refname) %(objectname) %(subject)' | grep -iE 'patch|desktop|gemini|combo|noid|identity|network|resume|forms|lock' | head -200
  echo '--- commits with patch-like subjects (all refs, recent 400) ---'
  git -C "$MIRROR" log --all --oneline --no-decorate -400 | grep -iE 'patch|incremental|full|desktop|form|lock|identity|network|resume|sourceRelPath|archive|upload|download' | head -200
  echo '--- test/r3-combo-1920 diff ---'
  git -C "$MIRROR" show --stat --format='%H %s%n%P' 30fefd51c3499404b7c17cc668615f73932a3e38 | head -100
} > "$OUT" 2>&1
echo "written $OUT"
