#!/usr/bin/env bash
node="/mnt/c/Program Files/nodejs/node.exe"
for d in snapshot pr18-start pr18-merge; do
  f="<workspace>/r3/v2-files-V4-$d/internal/cage/browser-profiles.mjs"
  echo "===== $d ====="
  grep -nE 'persistCookies|async close|closeLocked|queue|setDownloadBehavior|reuse|saveWarning|persistFailure|cookieSave|downloadBase' "$f" | head -140
done
