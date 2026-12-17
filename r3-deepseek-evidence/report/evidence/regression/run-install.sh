#!/usr/bin/env bash
set -uo pipefail
export PATH=/usr/local/go/bin:$HOME/node-v22.19.0-linux-x64/bin:$PATH
D=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/regression/logs
mkdir -p "$D"
cd ~/r3/ag-reg-install || exit 90
mkdir -p internal/workbench/web
printf '<!doctype html><title>test stub</title>\n' > internal/workbench/web/index.html
S=$(date +%s)
{
  echo "CATEGORY=dual-user-install-rollback"
  echo "COMMIT=$(git rev-parse HEAD)"
  echo "START_UTC=$(date -u +%FT%TZ)"
  echo "GO=$(go version)"
  echo "--- TEST: updater Go unit tests ---"
  go test ./internal/workbench/ -run '^TestUpdater|^TestUpdate' -count=1 -v -timeout 10m
  echo "EXIT_A=$?"
  echo "--- ENV: Windows installer prerequisites ---"
  echo "OS=$(uname -s)"
  echo "POWERSHELL=$(command -v pwsh.exe || command -v pwsh || echo MISSING)"
  echo "INSTALLER_ARTIFACT=$([ -f build/windows/nativecage-setup.exe ] && echo present || echo MISSING)"
  echo "END_UTC=$(date -u +%FT%TZ)"
} 2>&1 | tee "$D/local-install-rollback.log"
echo "ELAPSED_SEC=$(( $(date +%s) - S ))" | tee -a "$D/local-install-rollback.log"
