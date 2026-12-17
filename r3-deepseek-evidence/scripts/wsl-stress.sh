#!/bin/bash
# Scaled stress + race detector on the candidate-fix worktree (new seeds / larger sample).
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
set -o pipefail
EV='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence'
cd ~/r3/cont || exit 1
mkdir -p internal/workbench/web
[ -e internal/workbench/web/index.html ] || printf '<!doctype html><title>test stub</title>\n' > internal/workbench/web/index.html
[ -f internal/workbench/r3_account_network_faults_test.go ] || git show 1532d40:internal/workbench/r3_account_network_faults_test.go > internal/workbench/r3_account_network_faults_test.go

echo '=== STRESS A: NetProperty 1000 runs (7 invariants) ==='
HAVEN_R3_NET_SEED=20261217 HAVEN_R3_NET_RUNS=1000 go test ./internal/workbench/ -count=1 -v -timeout 60m -run '^TestR3NetProperty' > "$EV/stress-netproperty-1000-cont.log" 2>&1
echo "NETPROP1000_EXIT=$? pass=$(grep -c '^--- PASS' $EV/stress-netproperty-1000-cont.log) fail=$(grep -c '^--- FAIL' $EV/stress-netproperty-1000-cont.log)"

echo '=== STRESS B: relay seeds 5-8, steps 10 (new seeds) ==='
R3_RELAY_SEEDS=5,6,7,8 R3_RELAY_STEPS=10 go test ./internal/workbench/ -count=1 -v -timeout 60m -run '^TestR3RelayRestorePropertySequences' > "$EV/stress-relay-seeds5-8-cont.log" 2>&1
echo "RELAY58_EXIT=$? pass=$(grep -c '^--- PASS' $EV/stress-relay-seeds5-8-cont.log) fail=$(grep -c '^--- FAIL' $EV/stress-relay-seeds5-8-cont.log)"

echo '=== RACE: go test -race -run ^TestR3 -count=1 ==='
go test -race ./internal/workbench/ -count=1 -timeout 40m -run '^TestR3' > "$EV/race-cont.log" 2>&1
echo "RACE_EXIT=$? warnings=$(grep -c 'WARNING: DATA RACE' $EV/race-cont.log)"
grep -E '^(--- FAIL|FAIL|ok )' "$EV/race-cont.log" | tail -10
echo STRESS_DONE
