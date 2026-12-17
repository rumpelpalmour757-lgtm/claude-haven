#!/usr/bin/env bash
set -u
BASE=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-joint/evidence/A
T="$BASE/tests/independent_a_tests.py"
: > "$BASE/results/all-commands.txt"
run() {
  name="$1"; shift
  start=$(date +%s%N)
  "$@" > "$BASE/logs/$name.log" 2>&1
  rc=$?
  end=$(date +%s%N)
  ms=$(( (end - start) / 1000000 ))
  printf '%s rc=%s elapsed_ms=%s command=%s\n' "$name" "$rc" "$ms" "$*" | tee -a "$BASE/results/all-commands.txt"
}
run restart51 python3 -I "$T" restart51 --target "$BASE/copies/target" --pr22 "$BASE/copies/pr22"
run boundary python3 -I "$T" boundary --target "$BASE/copies/target" --pr22 "$BASE/copies/pr22"
run cross python3 -I "$T" cross --target "$BASE/copies/target" --pr22 "$BASE/copies/pr22"
run kill python3 -I "$T" kill --target "$BASE/copies/target" --pr22 "$BASE/copies/pr22"
