#!/bin/bash
set -eu
OUT='<home>/v2-ten-rounds/line-accounts'
mkdir -p "$OUT/cases/source" "$OUT/cases/ui-pr19" "$OUT/cases/ui-pr13"
cd ~/r3/v2-acct-pr19
cp internal/workbench/account_ab_qa_test.go "$OUT/cases/source/account_ab_qa_test.go"
cp internal/workbench/account_test.go "$OUT/cases/source/account_test.go"
cp internal/workbench/account_environment_test.go "$OUT/cases/source/account_environment_test.go"
cp internal/workbench/account_network_bridge_test.go "$OUT/cases/source/account_network_bridge_test.go"
cp internal/workbench/testhelpers_test.go "$OUT/cases/source/testhelpers_test.go" 2>/dev/null || true
git -C ~/r3/base show 23631e914e1b8c18c055a21445c258bd917c7e64:ui/src/account-lock.mjs > "$OUT/cases/ui-pr19/account-lock.mjs"
git -C ~/r3/base show 23631e914e1b8c18c055a21445c258bd917c7e64:ui/src/account-operation.test.mjs > "$OUT/cases/ui-pr19/account-operation.test.mjs"
git -C ~/r3/base show 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f:ui/src/account-lock.mjs > "$OUT/cases/ui-pr13/account-lock.mjs"
git -C ~/r3/base show 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f:ui/src/account-operation.test.mjs > "$OUT/cases/ui-pr13/account-operation.test.mjs"
echo copied
