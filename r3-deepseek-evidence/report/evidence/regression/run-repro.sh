#!/usr/bin/env bash
set -uo pipefail
export PATH=/usr/local/go/bin:$HOME/node-v22.19.0-linux-x64/bin:$PATH
D=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/regression/logs
mkdir -p "$D"
cd ~/r3/ag-reg-repro || exit 90
S=$(date +%s)
{
  echo "CATEGORY=login-forms-repro"
  echo "COMMIT=$(git rev-parse HEAD)"
  echo "START_UTC=$(date -u +%FT%TZ)"
  echo "NODE=$(node --version 2>&1)"
  echo "--- TEST: lock failure types ---"
  (cd ui && node --test src/r3-lock-failure-kinds.test.mjs)
  echo "EXIT_A=$?"
  echo "--- TEST: terminal reconnect end ---"
  (cd ui && node --test src/r3-terminal-reconnect-end.test.mjs)
  echo "EXIT_B=$?"
  echo "--- TEST: lock save failure with fixed seed 5, one run ---"
  (cd ui && R3_FIRST_SEED=5 R3_RANDOM_RUNS=1 node --test src/r3-lock-save-failure.test.mjs)
  echo "EXIT_C=$?"
  echo "--- ENV: render harness jsdom ---"
  echo "JSDOM=$([ -n "${R3_JSDOM:-}" ] && echo configured || echo NOT_CONFIGURED)"
  echo "END_UTC=$(date -u +%FT%TZ)"
} 2>&1 | tee "$D/local-login-forms.log"
echo "ELAPSED_SEC=$(( $(date +%s) - S ))" | tee -a "$D/local-login-forms.log"
