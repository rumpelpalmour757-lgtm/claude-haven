#!/bin/sh
set -u
W="$HOME/r3/v2-combo-work/p18"
ROOT='<home>/v2-ten-rounds/line-combos'
OUT="$ROOT/evidence/interface/uploads.txt"
{
  echo '=== browser-uploads.mjs exports/functions ==='
  grep -nE '^(export|function|const [A-Za-z0-9_]+ = \(|  [A-Za-z0-9_]+\()|receipt|received|cancel|error|id' "$W/internal/cage/browser-uploads.mjs" | head -200
  echo '=== browser-agent.mjs upload sections ==='
  grep -n -C 3 -E 'uploads\.|UploadManager|uploadSessions|/upload|/upload-cancel' "$W/internal/cage/browser-agent.mjs" | head -240
  echo '=== browser-profiles.mjs profile id and source dir ==='
  grep -n -C 2 -E 'downloadBase|profileId|profile_id|archive|source|task|id' "$W/internal/cage/browser-profiles.mjs" | head -200
} > "$OUT" 2>&1
echo written
