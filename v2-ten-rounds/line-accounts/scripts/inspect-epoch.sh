#!/bin/bash
set -eu
cd ~/r3/v2-acct-probe
echo '--- account epoch ---'
sed -n '1,120p' internal/workbench/account_epoch.go
echo '--- account.go handler ---'
sed -n '1,190p' internal/workbench/account.go
echo '--- middleware refs ---'
grep -R -n 'accountEpochKey\|currentSession\|withAccountEpoch\|SetLocked' internal/workbench/*.go | sed -n '1,200p'
