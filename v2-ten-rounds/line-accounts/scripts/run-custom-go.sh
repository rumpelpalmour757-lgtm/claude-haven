#!/bin/bash
set -eu
SRC='<home>/v2-ten-rounds/line-accounts/cases/v2_account_line_test.go'
ROOT="${1:-$HOME/r3/v2-acct-pr19}"
cp "$SRC" "$ROOT/internal/workbench/v2_account_line_test.go"
cd "$ROOT"
mkdir -p internal/workbench/web
[ -f internal/workbench/web/index.html ] || printf '%s\n' '<!doctype html><title>test asset</title>' > internal/workbench/web/index.html
export PATH=/usr/local/go/bin:$PATH
go test ./internal/workbench -count=1 -run '^TestV2Acct' -v 2>&1 | tee /tmp/v2-acct-custom-pr19.log
