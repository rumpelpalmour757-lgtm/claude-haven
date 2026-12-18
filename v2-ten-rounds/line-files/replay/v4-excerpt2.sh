#!/usr/bin/env bash
f=<workspace>/r3/v2-files-V4-snapshot/internal/cage/browser-profiles.mjs
sed -n '560,650p' "$f"
echo '--- targetClosed 1310,1350 ---'
sed -n '1310,1350p' "$f"
