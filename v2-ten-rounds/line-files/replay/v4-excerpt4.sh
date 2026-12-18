#!/usr/bin/env bash
f=<workspace>/r3/v2-files-V4-snapshot/internal/cage/browser-profiles.mjs
sed -n '1720,1780p' "$f"
