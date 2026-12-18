#!/bin/bash
set -eu
cd ~/r3/v2-acct-pr19
sed -n '1,280p' ui/src/account-lock.mjs
echo '--- account operation test names ---'
grep -n '^test(' ui/src/account-operation.test.mjs | sed -n '1,200p'
echo '--- account desktop state test names ---'
grep -n '^test(' ui/src/account-desktop-state.test.mjs | sed -n '1,200p'
echo '--- api test names account ---'
grep -n '^test(' ui/src/api.test.mjs | grep -i account | sed -n '1,120p'
