#!/bin/bash
export PATH=$HOME/node-v22.19.0-linux-x64/bin:/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
echo "node: $(node --version)"
cd ~/r3/pr18 || exit 1
node --test internal/cage/browser-profiles.test.mjs internal/cage/browser-cookies.test.mjs > /tmp/node-pr18-linux.log 2>&1
echo "PR18_LINUX_NODE_EXIT=$?"
grep -E '^# (tests|pass|fail)|^not ok' /tmp/node-pr18-linux.log
echo '--- failing detail ---'
grep -A12 '^not ok' /tmp/node-pr18-linux.log | head -30
echo LINUX_NODE_DONE
