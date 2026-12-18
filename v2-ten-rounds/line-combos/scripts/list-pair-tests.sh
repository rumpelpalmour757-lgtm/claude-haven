#!/bin/sh
set -u
W="$HOME/r3/v2-combo-work/resume"
ROOT='<home>/v2-ten-rounds/line-combos'
grep -n 'func Test' "$W/internal/workbench/account_network_recovery_unix_test.go" > "$ROOT/evidence/pairs/resume-test-names.txt" 2>&1
grep -RIn --include='*_test.go' 'func Test.*\(AccountNetwork\|Namespace\|Relay\|Restore\)' "$W/internal/workbench" | head -40 >> "$ROOT/evidence/pairs/resume-test-names.txt" 2>&1
cat "$ROOT/evidence/pairs/resume-test-names.txt"
