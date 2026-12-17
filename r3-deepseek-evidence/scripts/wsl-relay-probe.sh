#!/bin/bash
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
EV='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence'
SRC='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-scripts/r3_relay_args_probe_test.go'
for wt in resume nr; do
  cd ~/r3/$wt || continue
  cp "$SRC" internal/workbench/
  go test ./internal/workbench/ -count=1 -v -run '^TestR3RelayArgsProbe$' > "$EV/relay-args-probe-$wt.log" 2>&1
  echo "[$wt] exit=$?"; grep -E 'R3ARGS|FAIL|ok ' "$EV/relay-args-probe-$wt.log" | head -4
done
echo PROBE_DONE
