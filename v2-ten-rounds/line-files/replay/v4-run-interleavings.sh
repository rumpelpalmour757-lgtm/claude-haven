#!/usr/bin/env bash
set -uo pipefail
NODE="/mnt/c/Program Files/nodejs/node.exe"
OUT="<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-files/evidence/raw/v4/profile-interleavings"
testroot=<workspace>/r3/v2-files-runtime/V4-tests
mkdir -p "$testroot"
src="<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-files/replay/v4-profile-interleavings.test.mjs"
for row in "snapshot|3c1f2e077fbc0bb57109cbe509eb5dcfef376bf0|<workspace>/r3/v2-files-V4-snapshot" "start|d5fb764cb3ebf640e4a1b4f827124de9fc36c0a4|<workspace>/r3/v2-files-V4-pr18-start" "temp-merge|69db29319db67038aedbfdda70b6465c1e9e3454|<workspace>/r3/v2-files-V4-pr18-merge"; do
  IFS='|' read -r label commit dir <<< "$row"
  for seed in 2026121801 2026121802 2026121803; do
    sed -e "s/__V4_SEED__/$seed/" -e "s/__V4_LABEL__/$label/" -e "s/__V4_COMMIT__/$commit/" "$src" > "$dir/internal/cage/v4-profile-interleavings.test.mjs"
    log="$OUT/v4-$label-$commit-$seed.tap.txt"
    (cd "$dir" && V4_SEED="$seed" V4_LABEL="$label" V4_COMMIT="$commit" "$NODE" --test internal/cage/v4-profile-interleavings.test.mjs) > "$log" 2>&1
    echo "$label $seed exit=$? $log"
  done
  rm -f "$dir/internal/cage/v4-profile-interleavings.test.mjs"
done
