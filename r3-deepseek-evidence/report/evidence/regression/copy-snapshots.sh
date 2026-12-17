#!/usr/bin/env bash
set -euo pipefail
DEST=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/regression/source-snapshots
mkdir -p "$DEST/stale" "$DEST/files" "$DEST/sleep" "$DEST/install" "$DEST/iso" "$DEST/handoff" "$DEST/repro"

cd ~/r3/ag-reg-stale
for f in \
  .github/workflows/r3-pr7-login-checks.yml \
  internal/workbench/r3_stale_login_check_test.go \
  internal/workbench/r3_stale_login_property_test.go \
  internal/workbench/r3_stale_login_reconnect_test.go \
  internal/workbench/r3_stale_login_seeds_test.go \
  internal/workbench/r3_cross_module_detectors_test.go \
  internal/workbench/r3_cross_module_property_test.go \
  internal/workbench/r3_no_identity_launch_test.go \
  internal/workbench/r3_no_identity_terminal_test.go \
  internal/cage/r3-stale-login-launch.test.py
do cp --parents "$f" "$DEST/stale/"; done

cd ~/r3/ag-reg-files
for f in \
  tests/r3-links-files/README.md \
  tests/r3-links-files/run-all-v2.sh \
  tests/r3-links-files/run-links-matrix-v2.sh \
  tests/r3-links-files/run-files-terminal-v2.sh \
  tests/r3-links-files/inner-v2.sh \
  tests/r3-links-files/setup-guest-users.sh \
  internal/clipboardfiles/zz_r3_names_property_test.go \
  internal/clipboardfiles/zz_r3_names_repro_test.go \
  internal/clipboardfiles/archive_test.go \
  internal/clipboardfiles/motw_windows_test.go \
  ui/src/desktop-file-routing.test.mjs \
  ui/src/shared-clipboard.test.mjs
do cp --parents "$f" "$DEST/files/"; done

cd ~/r3/ag-reg-sleep
for f in \
  tests/r3-perf/README.md \
  tests/r3-perf/plan.json \
  tests/r3-perf/suite.mjs \
  tests/r3-perf/harness.mjs \
  scripts/vm-idle/qemu.mjs \
  scripts/vm-idle/qemu.test.mjs \
  ui/src/idle/controller.test.mjs \
  ui/src/idle/policy.test.mjs \
  ui/src/idle/regression.test.mjs \
  ui/src/idle-view.test.mjs \
  .github/workflows/idle-vm.yml
do cp --parents "$f" "$DEST/sleep/"; done

cd ~/r3/ag-reg-install
for f in \
  scripts/test-windows-update-flow.ps1 \
  internal/workbench/desktop_update_test.go \
  desktop/windows/UpdateRecovery.cs \
  packaging/windows/installation-files.ps1 \
  desktop/windows.tests/AccountEnvironmentTests.cs
do cp --parents "$f" "$DEST/install/"; done

cd ~/r3/ag-reg-iso
for f in \
  internal/workbench/account_confine_test.go \
  internal/workbench/account_isolation_test.go \
  internal/workbench/account_probe_test.go \
  internal/workbench/r3_cross_module_property_test.go \
  scripts/prove-account-isolation.py
do cp --parents "$f" "$DEST/iso/"; done

cd ~/r3/ag-reg-handoff
cp --parents r3-handoff/2026-12-17-review-and-findings.md "$DEST/handoff/"

cd ~/r3/ag-reg-repro
for f in tests/r3-pr9-pr13/README.md ui/src/r3-lock-save-failure.test.mjs
do cp --parents "$f" "$DEST/repro/"; done

echo SNAPSHOTS_OK
