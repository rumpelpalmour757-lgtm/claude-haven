#!/bin/sh
set -u
W="$HOME/r3/v2-combo-work/p18"
ROOT='<home>/v2-ten-rounds/line-combos'
grep -Rho --include='*_test.go' 'func Test[A-Za-z0-9_]*' "$W/internal/cage" | sed 's/func //' | sort -u | grep -iE 'download|identity|profile|upload|archive' | head -50 > "$ROOT/evidence/cage-test-names.txt"
cat "$ROOT/evidence/cage-test-names.txt"
