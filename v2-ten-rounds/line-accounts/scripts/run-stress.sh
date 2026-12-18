#!/bin/bash
set -eu
SRC='<home>/v2-ten-rounds/line-accounts/cases'
ROOT="${1:-$HOME/r3/v2-acct-pr19}"
cp "$SRC/v2_account_line_test.go" "$ROOT/internal/workbench/v2_account_line_test.go"
cp "$SRC/v2_account_stress_test.go" "$ROOT/internal/workbench/v2_account_stress_test.go"
cd "$ROOT"
mkdir -p internal/workbench/web
[ -f internal/workbench/web/index.html ] || printf '%s\n' '<!doctype html><title>test asset</title>' > internal/workbench/web/index.html
export PATH=/usr/local/go/bin:$PATH
export V2_STATE_ROUNDS="${V2_STATE_ROUNDS:-5000}"
export V2_HEAVY_ROUNDS="${V2_HEAVY_ROUNDS:-1000}"
go test ./internal/workbench -count=1 -run '^TestV2Acct(StateSwitchStress|HeavyIntegrationStress|ConcurrentQueueSafety)$' -v 2>&1 | tee /tmp/v2-acct-stress-pr19.log
