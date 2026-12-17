#!/bin/bash
export PATH=$HOME/node-v22.19.0-linux-x64/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
EV='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence'
SRC='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-scripts/r3-download-acceptance.test.mjs'
for wt in pr18 g; do
  cd ~/r3/$wt || continue
  cp "$SRC" internal/cage/
  node --test internal/cage/r3-download-acceptance.test.mjs > "$EV/download-acceptance-$wt.log" 2>&1
  rc=$?
  echo "[$wt] exit=$rc $(grep -E '^# (tests|pass|fail)' $EV/download-acceptance-$wt.log | tr '\n' ' ')"
  grep -E '^(not ok|ok) [0-9]|error:|R3DOWNLOAD' "$EV/download-acceptance-$wt.log" | head -25
done
echo DOWNLOAD_ACCEPTANCE_DONE
