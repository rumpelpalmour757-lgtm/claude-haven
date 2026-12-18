#!/bin/bash
set -eu
cd ~/r3/v2-acct-probe
sed -n '680,730p' internal/workbench/server.go
sed -n '1340,1395p' internal/workbench/server.go
echo '--- UI account state refs ---'
grep -R -n -E 'unlocked|423|accountState|accountAction|refresh' ui/src/account-lock.mjs ui/src/account-operation.test.mjs ui/src/account-desktop-state.mjs ui/src/api.mjs 2>/dev/null | sed -n '1,240p'
