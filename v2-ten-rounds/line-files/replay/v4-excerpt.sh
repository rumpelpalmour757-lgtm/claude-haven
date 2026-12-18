#!/usr/bin/env bash
set -euo pipefail
f=<workspace>/r3/v2-files-V4-snapshot/internal/cage/browser-profiles.mjs
out="<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-files/evidence/raw/v4/profile-interleavings/profile-source-excerpt.txt"
{
  echo '=== constructor/enqueue 105-185 ==='; sed -n '105,185p' "$f"
  echo '=== download verify 300,385 ==='; sed -n '300,385p' "$f"
  echo '=== open dispatch 545,565 ==='; sed -n '545,565p' "$f"
  echo '=== persist 1195,1310 ==='; sed -n '1195,1310p' "$f"
  echo '=== close 1345,1480 ==='; sed -n '1345,1480p' "$f"
  echo '=== rotate/remove 1520,1600 ==='; sed -n '1520,1600p' "$f"
} > "$out"
wc -l "$out"
