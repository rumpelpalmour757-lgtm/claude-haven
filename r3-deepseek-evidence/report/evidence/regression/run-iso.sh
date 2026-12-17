#!/usr/bin/env bash
set -uo pipefail
export PATH=/usr/local/go/bin:$HOME/node-v22.19.0-linux-x64/bin:$PATH
D=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/regression/logs
mkdir -p "$D"
cd ~/r3/ag-reg-iso || exit 90
mkdir -p internal/workbench/web
printf '<!doctype html><title>test stub</title>\n' > internal/workbench/web/index.html
S=$(date +%s)
{
  echo "CATEGORY=account-isolation"
  echo "COMMIT=$(git rev-parse HEAD)"
  echo "START_UTC=$(date -u +%FT%TZ)"
  echo "GO=$(go version)"
  echo "UID=$(id -u)"
  echo "--- TEST: account confinement + isolation Go tests ---"
  go test ./internal/workbench/ -run '^Test(AccountConfine|SharedNetworkAccountCommandIsConfined|RoutedAccountCommandIsConfined|AccountDesktopKeepsOnlyItsOwnAccount|AccountDesktopPreparationMakesWhatItCovers|DefaultDesktopKeepsTheAccountItIsBoundTo|DesktopWithoutAccountKeepsOnlyTheSharedOpener|ApplicationDesktopKeepsNoAccount|DesktopIsolationRefusesWhatItCannotName|FormerDataNameIsCoveredOnce|AccountOpenerFolderIsMadeForTheAccountsGroup|AccountDesktopLauncherAppliesTheIsolation|ApplicationLauncherAppliesTheIsolation|DefaultDesktopDropInCarriesTheIsolation|WrapOfflineAccountNamespacePaths|ClassifyAccountProbeError|AccountProbeErrorsPreserveClassifiedReason|R3CrossModuleDetectors)$' -count=1 -v -timeout 20m
  echo "EXIT_A=$?"
  echo "--- TEST: cross-module property (X runs=50) ---"
  HAVEN_R3_X_RUNS=50 go test ./internal/workbench/ -run '^TestR3CrossModuleProperty$' -count=1 -v -timeout 20m
  echo "EXIT_B=$?"
  echo "--- STATIC: account isolation Python syntax ---"
  python3 -m py_compile scripts/prove-account-isolation.py internal/workbench/account-confine.py 2>&1; echo "PY_COMPILE_EXIT=$?"
  echo "END_UTC=$(date -u +%FT%TZ)"
} 2>&1 | tee "$D/local-account-isolation.log"
echo "ELAPSED_SEC=$(( $(date +%s) - S ))" | tee -a "$D/local-account-isolation.log"
