#!/usr/bin/env bash
set -uo pipefail
export PATH=/usr/local/go/bin:$HOME/node-v22.19.0-linux-x64/bin:$PATH
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
D="${LOG_DIR:-$SCRIPT_DIR/logs}"
WT_ROOT="${WT_ROOT:-$HOME/r3}"
mkdir -p "$D"
cd "$WT_ROOT/ag-reg-files" || { echo "MISSING_WORKTREE=$WT_ROOT/ag-reg-files"; exit 90; }
mkdir -p internal/workbench/web
printf '<!doctype html><title>test stub</title>\n' > internal/workbench/web/index.html
S=$(date +%s)
{
  echo "CATEGORY=files-clipboard"
  echo "COMMIT=$(git rev-parse HEAD)"
  echo "START_UTC=$(date -u +%FT%TZ)"
  echo "GO=$(go version)"
  echo "NODE=$(node --version 2>&1)"
  echo "DEPS ui/node_modules=$([ -d ui/node_modules ] && echo present || echo MISSING)"
  echo "--- TEST: clipboardfiles Go tests ---"
  go test ./internal/clipboardfiles/ -count=1 -v -timeout 10m
  echo "EXIT_A=$?"
  echo "--- TEST: desktop file routing + shared clipboard Node tests ---"
  (cd ui && node --test src/desktop-file-routing.test.mjs src/shared-clipboard.test.mjs)
  echo "EXIT_B=$?"
  echo "--- STATIC: shell/python syntax of links-files harness ---"
  bash -n tests/r3-links-files/run-all-v2.sh; echo "BASH_RUN_ALL_EXIT=$?"
  bash -n tests/r3-links-files/run-links-matrix-v2.sh; echo "BASH_LINKS_EXIT=$?"
  bash -n tests/r3-links-files/run-files-terminal-v2.sh; echo "BASH_FILES_EXIT=$?"
  python3 -m py_compile tests/r3-links-files/files-cgroup-server-v2.py tests/r3-links-files/probe-opener.py 2>&1; echo "PY_COMPILE_EXIT=$?"
  echo "--- ENV: guest harness prerequisites ---"
  echo "KVM_PRESENT=$([ -e /dev/kvm ] && echo yes || echo no)"
  echo "GUEST_USERS=$(id -u); ROOT=$([ "$(id -u)" -eq 0 ] && echo yes || echo no)"
  echo "END_UTC=$(date -u +%FT%TZ)"
} 2>&1 | tee "$D/local-files-clipboard.log"
echo "ELAPSED_SEC=$(( $(date +%s) - S ))" | tee -a "$D/local-files-clipboard.log"
