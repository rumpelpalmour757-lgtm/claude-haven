#!/usr/bin/env bash
for d in pr18-start snapshot; do
  echo "== $d"
  grep -n "denyFirst" "<workspace>/r3/v2-files-V4-$d/internal/cage/browser-profiles.mjs" | head -20
  grep -n "downloadsIsolated" "<workspace>/r3/v2-files-V4-$d/internal/cage/browser-profiles.mjs" | head -30
done
