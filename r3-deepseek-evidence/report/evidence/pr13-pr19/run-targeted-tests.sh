#!/usr/bin/env bash
set -uo pipefail
OUT=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/pr13-pr19
NODE=<wsl-home>/node-v22.19.0-linux-x64/bin/node
aggregate=0

run_revision() {
  local name="$1"
  local dir="$2"
  mkdir -p "$dir/internal/workbench/web"
  printf '<!doctype html><title>test stub</title>\n' > "$dir/internal/workbench/web/index.html"
  local start_ms end_ms rc
  start_ms=$(date +%s%3N)
  (cd "$dir/ui" && "$NODE" --test src/account-lock.test.mjs src/account-operation.test.mjs) > "$OUT/$name.targeted.tap" 2>&1
  rc=$?
  end_ms=$(date +%s%3N)
  {
    echo "revision=$name"
    echo "worktree=$dir"
    echo "node=$($NODE --version)"
    echo "command=$NODE --test src/account-lock.test.mjs src/account-operation.test.mjs"
    echo "cwd=$dir/ui"
    echo "start_epoch_ms=$start_ms"
    echo "end_epoch_ms=$end_ms"
    echo "wall_ms=$((end_ms-start_ms))"
    echo "exit_code=$rc"
  } > "$OUT/$name.targeted.meta.txt"
  echo "=== $name exit=$rc wall_ms=$((end_ms-start_ms)) ==="
  grep -E '^# (tests|suites|pass|fail|cancelled|skipped|todo|duration_ms)' "$OUT/$name.targeted.tap" || true
  if [ "$rc" -ne 0 ]; then aggregate=$rc; fi
}

run_revision pr13 <wsl-home>/r3/ag13head
run_revision pr19 <wsl-home>/r3/ag19head

echo "aggregate_exit=$aggregate"
exit "$aggregate"
