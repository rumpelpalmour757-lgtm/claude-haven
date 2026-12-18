#!/bin/sh
# short batch: build/test 2 packages for each named worktree; append results
set -u
ROOT='<home>/v2-ten-rounds/line-combos'
SCRIPT="$ROOT/scripts/run-go.sh"
SUMMARY="$ROOT/evidence/individual-go-summary-batch.tsv"
[ -f "$SUMMARY" ] || printf 'worktree\tpackage\tbuild\ttest\tlog\tstub_sha256\n' > "$SUMMARY"
for wt in "$@"; do
  for pkg in ./internal/workbench ./internal/cage; do
    out=$(sh "$SCRIPT" "$wt" "$pkg" 2>&1)
    log=$(printf '%s\n' "$out" | grep '^log=' | cut -d= -f2-)
    if [ -n "$log" ]; then
      be=$(grep -E '^build_exit=' "$log" | tail -1 | cut -d= -f2)
      te=$(grep -E '^test_exit=' "$log" | tail -1 | cut -d= -f2)
      stub=$(grep -E '^stub=' "$log" | head -1 | cut -d= -f2 | cut -d' ' -f1)
    else
      be=ERROR; te=ERROR; log='(no log)'; stub='(none)'
    fi
    [ -z "$be" ] && be=ERROR
    [ -z "$te" ] && te=ERROR
    printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$wt" "$pkg" "$be" "$te" "$(basename "$log")" "$stub" >> "$SUMMARY"
    printf '%s %s build=%s test=%s\n' "$wt" "$pkg" "$be" "$te"
  done
done
