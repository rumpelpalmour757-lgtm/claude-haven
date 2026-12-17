#!/usr/bin/env bash
set -uo pipefail
export PATH=/usr/local/go/bin:$HOME/node-v22.19.0-linux-x64/bin:$PATH
D=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/regression/logs
mkdir -p "$D"
cd ~/r3/ag-reg-stale || exit 90
mkdir -p internal/workbench/web
printf '<!doctype html><title>test stub</title>\n' > internal/workbench/web/index.html
S=$(date +%s)
{
  echo "CATEGORY=stale-login"
  echo "COMMIT=$(git rev-parse HEAD)"
  echo "START_UTC=$(date -u +%FT%TZ)"
  echo "GO=$(go version)"
  echo "PYTHON=$(python3 --version 2>&1)"
  echo "--- TEST: deterministic+seeds+property+reconnect+no-identity (PR7 runs=20) ---"
  HAVEN_R3_PR7_RUNS=20 go test ./internal/workbench/ -run '^TestR3(Late|Real|Seed|Property|ReconnectAfterOwnLogin|NoIdentity)' -count=1 -v -timeout 20m
  echo "EXIT_A=$?"
  echo "--- TEST: cross-module detectors + property (X runs=50) ---"
  HAVEN_R3_X_RUNS=50 go test ./internal/workbench/ -run '^TestR3CrossModule(Detectors|Property)$' -count=1 -v -timeout 20m
  echo "EXIT_B=$?"
  echo "--- TEST: guest launcher Python ---"
  python3 -I internal/cage/r3-stale-login-launch.test.py -v
  echo "EXIT_C=$?"
  echo "END_UTC=$(date -u +%FT%TZ)"
} 2>&1 | tee "$D/local-stale-login.log"
echo "ELAPSED_SEC=$(( $(date +%s) - S ))" | tee -a "$D/local-stale-login.log"
