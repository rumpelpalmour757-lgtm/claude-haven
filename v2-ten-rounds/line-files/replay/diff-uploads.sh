#!/usr/bin/env bash
set -euo pipefail
REPO=<home>/r3/v2-files-repo
a="${1:-4a97141a3abaf4bc02fc527aca965766313ee589}"
b="${2:-b516291f98568bb664dceef5e000d6a6deaa6501}"
git -C "$REPO" diff --stat "$a" "$b" -- \
  internal/cage/browser-uploads.mjs \
  internal/cage/browser-downloads.mjs \
  internal/cage/save-download.py \
  internal/cage/browser-profiles.mjs \
  internal/cage/browser-cookies.mjs
git -C "$REPO" diff "$a" "$b" -- internal/cage/browser-uploads.mjs
