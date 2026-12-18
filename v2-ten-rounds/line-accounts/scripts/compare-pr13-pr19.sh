#!/bin/bash
set -eu
OUT='<home>/v2-ten-rounds/line-accounts'
mkdir -p "$OUT/evidence/compare"
git -C ~/r3/base diff 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f 23631e914e1b8c18c055a21445c258bd917c7e64 -- ui/src/account-lock.mjs ui/src/account-operation.test.mjs internal/workbench/account.go internal/workbench/account_store.go internal/workbench/server.go > "$OUT/evidence/compare/PR13_PR19.account.diff"
git -C ~/r3/base diff 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f 23631e914e1b8c18c055a21445c258bd917c7e64 --stat > "$OUT/evidence/compare/PR13_PR19.stat.txt"
wc -l "$OUT/evidence/compare/PR13_PR19.account.diff"
