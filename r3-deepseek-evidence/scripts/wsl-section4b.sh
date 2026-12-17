#!/bin/bash
# Section-4 part 2: seeded property test on net worktree (200 runs).
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
set -o pipefail
cd ~/r3/net || exit 1
mkdir -p internal/workbench/web
[ -e internal/workbench/web/index.html ] || printf '<!doctype html><title>test stub</title>\n' > internal/workbench/web/index.html
[ -f internal/workbench/r3_account_network_faults_test.go ] || git show 1532d40:internal/workbench/r3_account_network_faults_test.go > internal/workbench/r3_account_network_faults_test.go
echo '=== NET: TestR3NetProperty seed=20261217 runs=200 ==='
HAVEN_R3_NET_SEED=20261217 HAVEN_R3_NET_RUNS=200 go test ./internal/workbench/ -count=1 -v -timeout 30m -run '^TestR3NetProperty' > /tmp/net-property.log 2>&1
echo "NET_PROPERTY_EXIT=$?"
grep -E '^(=== RUN|--- PASS|--- FAIL|--- SKIP|PASS|FAIL|ok )' /tmp/net-property.log | tail -20
echo SECTION4_PART2_DONE
