#!/usr/bin/env bash
set -uo pipefail
NODE="/mnt/c/Program Files/nodejs/node.exe"
OUT="<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-files/evidence/raw/v4/profile-interleavings"
mkdir -p "$OUT"
printf 'version\tcommit\texit\tlog\n' > "$OUT/baseline-summary.tsv"
for row in "snapshot|3c1f2e077fbc0bb57109cbe509eb5dcfef376bf0|<workspace>/r3/v2-files-V4-snapshot" "start|d5fb764cb3ebf640e4a1b4f827124de9fc36c0a4|<workspace>/r3/v2-files-V4-pr18-start" "temp-merge|69db29319db67038aedbfdda70b6465c1e9e3454|<workspace>/r3/v2-files-V4-pr18-merge"; do
  IFS='|' read -r label commit dir <<< "$row"
  log="$OUT/baseline-$label-$commit.tap.txt"
  (cd "$dir" && "$NODE" --test internal/cage/browser-profiles.test.mjs) >"$log" 2>&1
  code=$?
  printf '%s\t%s\t%s\t%s\n' "$label" "$commit" "$code" "$(basename "$log")" >> "$OUT/baseline-summary.tsv"
  grep -Ei 'wave17|wave43' "$log" > "$OUT/baseline-$label-wave17-wave43.txt" || true
done
cat "$OUT/baseline-summary.tsv"
