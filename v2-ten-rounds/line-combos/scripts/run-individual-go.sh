#!/bin/sh
# Individual candidate Go build/test pass. Every candidate uses its own worktree and log.
set -u
ROOT='<home>/v2-ten-rounds/line-combos'
SCRIPT="$ROOT/scripts/run-go.sh"
SUMMARY="$ROOT/evidence/individual-go-summary.tsv"
: > "$SUMMARY"
for wt in main p18 g22 pr19 pr13 h19doc identity isolation network resume testp0 testfiles deskint; do
  for pkg in ./internal/workbench ./internal/cage; do
    out=$(sh "$SCRIPT" "$wt" "$pkg" 2>&1)
    log=$(printf '%s\n' "$out" | grep '^log=' | cut -d= -f2-)
    be=$(grep -E '^build_exit=' "$log" | tail -1 | cut -d= -f2)
    te=$(grep -E '^test_exit=' "$log" | tail -1 | cut -d= -f2)
    [ -z "$be" ] && be=ERROR
    [ -z "$te" ] && te=ERROR
    printf '%s\t%s\tbuild=%s\ttest=%s\t%s\n' "$wt" "$pkg" "$be" "$te" "$(basename "$log")" >> "$SUMMARY"
  done
done
echo 'individual go summary:'
cat "$SUMMARY"
