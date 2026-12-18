#!/bin/sh
set -u
W="$HOME/r3/v2-combo-work/p18"
ROOT='<home>/v2-ten-rounds/line-combos'
OUT="$ROOT/evidence/interface/call-sites.txt"
{
  echo '=== ui/src/browser-downloads.jsx 180-250 ==='
  sed -n '180,250p' "$W/ui/src/browser-downloads.jsx"
  echo '=== internal/workbench/browser_file_desktop.go 1-230 ==='
  sed -n '1,230p' "$W/internal/workbench/browser_file_desktop.go"
  echo '=== internal/cage/browser-downloads.mjs 1-140 ==='
  sed -n '1,140p' "$W/internal/cage/browser-downloads.mjs"
  echo '=== internal/cage/browser-agent.mjs download-related lines ==='
  grep -n -C 4 -E 'DownloadManager|save-download|download|guid|source' "$W/internal/cage/browser-agent.mjs" | head -180
} > "$OUT" 2>&1
echo written
