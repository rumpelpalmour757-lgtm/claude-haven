#!/usr/bin/env bash
set -u
BASE=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-joint/evidence/A
TOOLS=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-joint/tools
: > "$BASE/results/baseline-summary.txt"
for name in target pr22; do
  start=$(date +%s%N)
  (cd "$TOOLS" && python3 -I check_downloads.py "$BASE/copies/$name") > "$BASE/logs/baseline-$name.stdout.txt" 2> "$BASE/logs/baseline-$name.stderr.txt"
  rc=$?
  end=$(date +%s%N)
  ms=$(( (end - start) / 1000000 ))
  printf '%s rc=%s elapsed_ms=%s\n' "$name" "$rc" "$ms" | tee -a "$BASE/results/baseline-summary.txt"
done
