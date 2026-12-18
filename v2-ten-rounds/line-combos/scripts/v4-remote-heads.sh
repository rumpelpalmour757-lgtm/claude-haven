#!/bin/sh
set -u
M="$HOME/r3/v2-combo-mirror.git"
ROOT='<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-combos'
OUT="$ROOT/evidence/v4-remote-heads.txt"
{
  echo "timestamp=$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
  echo '--- ls-remote #22 / main / desktop-integration ---'
  git ls-remote https://github.com/rumpelpalmour757-lgtm/claude-haven.git 'refs/heads/gemini/haven-0.2.6-optimizations' 'refs/heads/main' 'refs/heads/private/desktop-integration'
  echo '--- local objects matching lead clues 78f9e0e / 61c ---'
  git -C "$M" rev-list --all | grep -E '^(78f9e0e|61c)' | head -20
  echo '--- #22 branch history (recent 20) ---'
  git -C "$M" log --oneline -20 ba24d15f17d77fcd9d37ad05a3c1b3786666753d
  echo '--- fixed G and baseline metadata ---'
  git -C "$M" show -s --format='%H %P %ci %s' ba24d15f17d77fcd9d37ad05a3c1b3786666753d
  git -C "$M" show -s --format='%H %P %ci %s' 8c552b1a10fd3d20bd894a5322255b8cd3133def
} > "$OUT" 2>&1
cat "$OUT"
