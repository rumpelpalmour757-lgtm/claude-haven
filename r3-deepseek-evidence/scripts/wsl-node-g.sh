#!/bin/bash
export PATH=$HOME/node-v22.19.0-linux-x64/bin:/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
EV='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence'
for wt in g gbase; do
  cd ~/r3/$wt || continue
  node --test internal/cage/browser-profiles.test.mjs internal/cage/browser-cookies.test.mjs > "$EV/node-$wt-linux.log" 2>&1
  echo "[$wt] exit=$? $(grep -E '^# (tests|pass|fail)' $EV/node-$wt-linux.log | tr '\n' ' ')"
  grep '^not ok' "$EV/node-$wt-linux.log" || true
done
echo NODE_G_DONE
