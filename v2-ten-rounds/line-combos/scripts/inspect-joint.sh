#!/bin/sh
set -u
MIRROR="$HOME/r3/v2-combo-mirror.git"
ROOT='<home>/v2-ten-rounds/line-combos'
OUT="$ROOT/evidence/joint-branch.txt"
{
  echo '--- tree of test/r3-joint-acceptance 926a2ea ---'
  git -C "$MIRROR" ls-tree -r --name-only 926a2eaa6b3c79817240f8a31b4edfb86c5c7d48 | grep -iE 'patch|diff|accept|report|evidence|combo' | head -200
  echo '--- full stat ---'
  git -C "$MIRROR" show --stat --format='%H %s%n%P' 926a2eaa6b3c79817240f8a31b4edfb86c5c7d48 | head -200
  echo '--- current available refs exact heads ---'
  for ref in refs/base/joint-b/heads/gemini/haven-0.2.6-optimizations refs/base/joint-b/heads/gemini/r3-account-forms refs/base/joint-b/heads/fix/browser-profiles-audit refs/base/joint-b/heads/claude/r3-noid-identity; do
    git -C "$MIRROR" rev-parse "$ref"
  done
} > "$OUT" 2>&1
echo "written $OUT"
