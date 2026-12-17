#!/usr/bin/env bash
set -uo pipefail
OUT=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/pr13-pr19
NODE=<wsl-home>/node-v22.19.0-linux-x64/bin/node
TEST="$OUT/independent-pr19-behavior.test.mjs"
start_ms=$(date +%s%3N)
"$NODE" --test "$TEST" > "$OUT/independent-pr19-behavior.tap" 2>&1
rc=$?
end_ms=$(date +%s%3N)
{
  echo "revision=pr19"
  echo "node=$($NODE --version)"
  echo "command=$NODE --test $TEST"
  echo "import=<wsl-home>/r3/ag19head/ui/src/account-lock.mjs"
  echo "start_epoch_ms=$start_ms"
  echo "end_epoch_ms=$end_ms"
  echo "wall_ms=$((end_ms-start_ms))"
  echo "exit_code=$rc"
} > "$OUT/independent-pr19-behavior.meta.txt"
echo "exit=$rc wall_ms=$((end_ms-start_ms))"
grep -E '^# (tests|suites|pass|fail|cancelled|skipped|todo|duration_ms)' "$OUT/independent-pr19-behavior.tap" || true
exit "$rc"
