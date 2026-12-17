#!/bin/bash
# Race detector on candidate and net+resume combo (restricted to fast deterministic tests).
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
export CGO_ENABLED=1
set -o pipefail
EV='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence'
for wt in cont nr; do
  cd ~/r3/$wt || continue
  go test -race ./internal/workbench/ -count=1 -timeout 20m -run '^(TestR3Net(Cleanup|Save)|TestR3RelayDroppedDuringRestoreComesBack)$' > "$EV/race-$wt.log" 2>&1
  rc=$?
  echo "[$wt] RACE_EXIT=$rc warnings=$(grep -c 'WARNING: DATA RACE' $EV/race-$wt.log) result=$(grep -E '^(ok|FAIL)' $EV/race-$wt.log | tail -1)"
done
echo RACE_DONE
