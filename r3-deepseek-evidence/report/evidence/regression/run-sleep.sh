#!/usr/bin/env bash
set -uo pipefail
export PATH=/usr/local/go/bin:$HOME/node-v22.19.0-linux-x64/bin:$PATH
D=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/regression/logs
mkdir -p "$D"
cd ~/r3/ag-reg-sleep || exit 90
S=$(date +%s)
{
  echo "CATEGORY=sleep-wake-background"
  echo "COMMIT=$(git rev-parse HEAD)"
  echo "START_UTC=$(date -u +%FT%TZ)"
  echo "NODE=$(node --version 2>&1)"
  echo "DEPS ui/node_modules=$([ -d ui/node_modules ] && echo present || echo MISSING)"
  echo "--- TEST: idle policy/controller/regression/view Node tests ---"
  (cd ui && node --test src/idle/controller.test.mjs src/idle/policy.test.mjs src/idle/regression.test.mjs src/idle-view.test.mjs)
  echo "EXIT_A=$?"
  echo "--- TEST: QEMU harness unit test ---"
  node --test scripts/vm-idle/qemu.test.mjs
  echo "EXIT_B=$?"
  echo "--- STATIC: syntax checks ---"
  node --check scripts/vm-idle/qemu.mjs; echo "QEMU_CHECK_EXIT=$?"
  bash -n scripts/vm-idle/build-guest.sh; echo "BUILD_GUEST_CHECK_EXIT=$?"
  echo "--- ENV: VM prerequisites ---"
  echo "KVM_PRESENT=$([ -e /dev/kvm ] && echo yes || echo no)"
  echo "QEMU=$(command -v qemu-system-x86_64 || echo MISSING)"
  echo "END_UTC=$(date -u +%FT%TZ)"
} 2>&1 | tee "$D/local-sleep-wake.log"
echo "ELAPSED_SEC=$(( $(date +%s) - S ))" | tee -a "$D/local-sleep-wake.log"
