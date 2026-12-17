#!/bin/bash
# Batch-2 independent restore scenarios on a given worktree (needs relay fixture test file).
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
set -o pipefail
EV='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence'
SCRIPTS='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-scripts'
WT="$1"
cd ~/r3/$WT || exit 1
mkdir -p internal/workbench/web
[ -e internal/workbench/web/index.html ] || printf '<!doctype html><title>test stub</title>\n' > internal/workbench/web/index.html
[ -f internal/workbench/r3_relay_restore_unix_test.go ] || git show dd174c1:internal/workbench/r3_relay_restore_unix_test.go > internal/workbench/r3_relay_restore_unix_test.go
cp "$SCRIPTS/r3_restore_scenarios_test.go" internal/workbench/
go test ./internal/workbench/ -count=1 -v -timeout 20m -run 'TestR3Q2' > "$EV/q2-restore-$WT.log" 2>&1
rc=$?
echo "[$WT] Q2_EXIT=$rc"
grep -E '^(=== RUN|--- PASS|--- FAIL|    .*\.go:[0-9]+:|FAIL|ok )' "$EV/q2-restore-$WT.log" | head -80
echo Q2_DONE_$WT
