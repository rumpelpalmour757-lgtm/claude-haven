#!/bin/bash
# Node cage tests on net/resume/iso worktrees (applicability check) + Windows-side note.
export PATH=$HOME/node-v22.19.0-linux-x64/bin:/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
for wt in net resume iso main; do
  cd ~/r3/$wt || continue
  node --test internal/cage/browser-profiles.test.mjs internal/cage/browser-cookies.test.mjs > /tmp/node-$wt-linux.log 2>&1
  rc=$?
  echo "[$wt] node exit=$rc $(grep -E '^# (tests|pass|fail)' /tmp/node-$wt-linux.log | tr '\n' ' ')"
  grep '^not ok' /tmp/node-$wt-linux.log || true
done
echo NODE_MULTI_DONE
