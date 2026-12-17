#!/bin/bash
# Scaled stress on nr combo (has both fault-test helpers and relay fixture).
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
set -o pipefail
EV='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence'
cd ~/r3/nr || exit 1
mkdir -p internal/workbench/web
[ -e internal/workbench/web/index.html ] || printf '<!doctype html><title>test stub</title>\n' > internal/workbench/web/index.html

echo '=== STRESS A: NetProperty 1000 runs x 7 invariants (nr) ==='
HAVEN_R3_NET_SEED=20261217 HAVEN_R3_NET_RUNS=1000 go test ./internal/workbench/ -count=1 -v -timeout 60m -run '^TestR3NetProperty' > "$EV/stress-netproperty-1000-nr.log" 2>&1
echo "NETPROP1000_EXIT=$? pass=$(grep -c '^--- PASS' $EV/stress-netproperty-1000-nr.log) fail=$(grep -c '^--- FAIL' $EV/stress-netproperty-1000-nr.log)"

echo '=== STRESS B: relay seeds 5-8, steps 10 (nr) ==='
R3_RELAY_SEEDS=5,6,7,8 R3_RELAY_STEPS=10 go test ./internal/workbench/ -count=1 -v -timeout 60m -run '^TestR3RelayRestorePropertySequences' > "$EV/stress-relay-seeds5-8-nr.log" 2>&1
echo "RELAY58_EXIT=$? pass=$(grep -c '^--- PASS' $EV/stress-relay-seeds5-8-nr.log) fail=$(grep -c '^--- FAIL' $EV/stress-relay-seeds5-8-nr.log)"
echo STRESS_NR_DONE
