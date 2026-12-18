#!/usr/bin/env bash
for d in snapshot pr18-start pr18-merge; do
  dir="<workspace>/r3/v2-files-V4-$d"
  echo "== $d $(git -C "$dir" rev-parse HEAD)"
  git -C "$dir" status --porcelain | head -5
  test -f "$dir/internal/cage/v4-profile-interleavings.test.mjs" && echo "LEFTOVER TEST FILE" || echo "test file removed"
done
