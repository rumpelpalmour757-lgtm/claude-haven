#!/bin/bash
# Section-4 existing test suites, per applicable scope (with web stub).
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
set -o pipefail

stub_web() {
  mkdir -p internal/workbench/web
  [ -e internal/workbench/web/index.html ] || printf '<!doctype html><title>test stub</title>\n' > internal/workbench/web/index.html
}

echo '=== NET: TestR3Net(Cleanup|Save) on 7bbe10b + pr7 test files ==='
cd ~/r3/net || exit 1
stub_web
git show 1532d40:internal/workbench/r3_account_network_faults_test.go > internal/workbench/r3_account_network_faults_test.go
go test ./internal/workbench/ -count=1 -v -run '^TestR3Net(Cleanup|Save)' > /tmp/net-faults.log 2>&1
echo "NET_FAULTS_EXIT=$?"
grep -E '^(=== RUN|--- PASS|--- FAIL|--- SKIP|PASS|FAIL|ok )' /tmp/net-faults.log | tail -40

echo '=== RESUME: TestR3Relay on 56265a5 + relay test file ==='
cd ~/r3/resume || exit 1
stub_web
git show dd174c1:internal/workbench/r3_relay_restore_unix_test.go > internal/workbench/r3_relay_restore_unix_test.go
R3_RELAY_SEEDS=1,2,3,4 R3_RELAY_STEPS=10 go test ./internal/workbench/ -count=1 -v -timeout 50m -run '^TestR3Relay' > /tmp/resume-relay.log 2>&1
echo "RESUME_RELAY_EXIT=$?"
grep -E '^(=== RUN|--- PASS|--- FAIL|--- SKIP|PASS|FAIL|ok )' /tmp/resume-relay.log | tail -40

echo '=== PR18: BrowserProfile tests on 81f053b ==='
cd ~/r3/pr18 || exit 1
stub_web
go test ./internal/workbench/ -count=1 -v -run BrowserProfile > /tmp/pr18-bp.log 2>&1
echo "PR18_BP_EXIT=$?"
grep -E '^(=== RUN|--- PASS|--- FAIL|--- SKIP|PASS|FAIL|ok )' /tmp/pr18-bp.log | tail -50

echo SECTION4_PART1_DONE
