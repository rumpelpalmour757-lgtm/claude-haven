#!/bin/bash
# Section-4/3 combos: run applicable suites in combo worktrees nr (net+resume) and nri (+iso).
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
set -o pipefail

stub_web() {
  mkdir -p internal/workbench/web
  [ -e internal/workbench/web/index.html ] || printf '<!doctype html><title>test stub</title>\n' > internal/workbench/web/index.html
}

run_in() {
  local wt="$1"; shift
  echo "########## [$wt] $* ##########"
  ( cd ~/r3/"$wt" || exit 1
    stub_web
    git show 1532d40:internal/workbench/r3_account_network_faults_test.go > internal/workbench/r3_account_network_faults_test.go 2>/dev/null
    git show dd174c1:internal/workbench/r3_relay_restore_unix_test.go > internal/workbench/r3_relay_restore_unix_test.go 2>/dev/null
    "$@" > /tmp/"$wt"-$(date +%s).log 2>&1
    local rc=$?
    local log=$(ls -t /tmp/"$wt"-*.log | head -1)
    echo "EXIT=$rc LOG=$log"
    grep -E '^(--- PASS|--- FAIL|--- SKIP|FAIL|ok |panic)' "$log" | tail -30
  )
}

run_in nr go test ./internal/workbench/ -count=1 -v -run '^TestR3Net(Cleanup|Save)'
run_in nr env HAVEN_R3_NET_SEED=20261217 HAVEN_R3_NET_RUNS=200 go test ./internal/workbench/ -count=1 -v -timeout 30m -run '^TestR3NetProperty'
run_in nr env R3_RELAY_SEEDS=1,2,3,4 R3_RELAY_STEPS=10 go test ./internal/workbench/ -count=1 -v -timeout 50m -run '^TestR3Relay'
run_in nri go test ./internal/workbench/ -count=1 -v -run '^TestR3Net(Cleanup|Save)'
run_in nri env HAVEN_R3_NET_SEED=20261217 HAVEN_R3_NET_RUNS=200 go test ./internal/workbench/ -count=1 -v -timeout 30m -run '^TestR3NetProperty'
run_in nri env R3_RELAY_SEEDS=1,2,3,4 R3_RELAY_STEPS=10 go test ./internal/workbench/ -count=1 -v -timeout 50m -run '^TestR3Relay'
echo SECTION5_COMBO_SUITES_DONE
