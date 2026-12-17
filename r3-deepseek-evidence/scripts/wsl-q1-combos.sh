#!/bin/bash
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
set -o pipefail
EV='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence'
SRC='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-scripts'
for wt in nr nri; do
  cd ~/r3/$wt || continue
  mkdir -p internal/workbench/web
  [ -e internal/workbench/web/index.html ] || printf '<!doctype html><title>test stub</title>\n' > internal/workbench/web/index.html
  cp "$SRC/r3_q1_delete_consistency_test.go" internal/workbench/
  cp "$SRC/r3_q1_drop_reject_test.go" internal/workbench/
  go test ./internal/workbench/ -count=1 -v -timeout 10m -run 'TestR3Q1' > "$EV/q1-v2-$wt.log" 2>&1
  echo "[$wt] Q1_EXIT=$? pass=$(grep -c '^--- PASS' $EV/q1-v2-$wt.log) fail=$(grep -c '^--- FAIL' $EV/q1-v2-$wt.log)"
  grep -E '^--- (PASS|FAIL)|status=' "$EV/q1-v2-$wt.log" | tail -15
done
echo Q1_COMBOS_DONE
