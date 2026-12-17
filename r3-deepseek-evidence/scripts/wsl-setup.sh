#!/bin/bash
# R3 cross-branch test workspace setup (WSL Ubuntu 24.04)
set -e
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
GOVER=$(/usr/local/go/bin/go version)
echo "GO: $GOVER"
mkdir -p ~/r3
cd ~/r3
if [ ! -d base/.git ]; then
  git clone https://github.com/rumpelpalmour757-lgtm/<wsl-user>-haven.git base
fi
cd base
git fetch origin --prune >/dev/null 2>&1 || true
echo "HEAD main: $(git rev-parse origin/main)"
# Record required snapshots
git rev-parse origin/<wsl-user>/r3-account-network
git rev-parse origin/<wsl-user>/r3-resume-recovery
git rev-parse origin/<wsl-user>/r3-account-isolation
git rev-parse origin/fix/browser-profiles-audit
git rev-parse origin/test/r3-pr7-net-faults
git rev-parse origin/test/r3-relay-restore
git merge-base origin/<wsl-user>/r3-account-network origin/<wsl-user>/r3-resume-recovery
git merge-base origin/<wsl-user>/r3-account-network origin/<wsl-user>/r3-account-isolation
git merge-base origin/fix/browser-profiles-audit origin/main
echo SETUP_DONE
