#!/bin/sh
set -u
W="$HOME/r3/v2-combo-work/p18"
ROOT='<home>/v2-ten-rounds/line-combos'
sed -n '140,270p' "$W/internal/cage/browser-downloads.mjs" > "$ROOT/evidence/interface/browser-downloads-140-270.txt"
sed -n '1,180p' "$W/internal/cage/browser-uploads.mjs" > "$ROOT/evidence/interface/browser-uploads-1-180.txt"
echo written
