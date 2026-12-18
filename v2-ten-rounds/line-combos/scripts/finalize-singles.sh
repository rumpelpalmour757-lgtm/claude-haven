#!/bin/sh
set -u
ROOT='<home>/v2-ten-rounds/line-combos'
E="$ROOT/evidence"
: > "$E/individual-final-summary.tsv"
printf 'worktree\tpackage\tmode\tbuild_exit\ttest_exit\tstub_sha256\tfail_names\tlog\n' >> "$E/individual-final-summary.tsv"
for f in "$E"/go-*.log; do
  [ -f "$f" ] || continue
  base=$(basename "$f")
  wt=$(printf '%s' "$base" | sed 's/^go-//; s/-__.*$//; s/-\._.*$//')
  case "$base" in
    *internal_workbench*) pkg=./internal/workbench ;;
    *internal_cage*) pkg=./internal/cage ;;
    *) pkg=unknown ;;
  esac
  case "$base" in *targeted*) mode=targeted ;; *) mode=full ;; esac
  be=$(grep -E '^build_exit=' "$f" | tail -1 | cut -d= -f2)
  te=$(grep -E '^test_exit=' "$f" | tail -1 | cut -d= -f2)
  stub=$(grep -E '^stub=' "$f" | head -1 | cut -d= -f2 | cut -d' ' -f1)
  fails=$(grep -E '^--- FAIL:' "$f" | sed 's/^--- FAIL: //; s/ (.*$//' | sort -u | paste -sd',' -)
  if [ -z "$te" ] && grep -qE '^FAIL[[:space:]]' "$f"; then te=1; fi
  if [ -z "$te" ] && grep -qE '^ok[[:space:]]' "$f"; then te=0; fi
  [ -z "$be" ] && be=UNKNOWN
  [ -z "$te" ] && te=UNKNOWN
  [ -z "$stub" ] && stub=NONE
  [ -z "$fails" ] && fails=NONE
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$wt" "$pkg" "$mode" "$be" "$te" "$stub" "$fails" "$base" >> "$E/individual-final-summary.tsv"
done
cat "$E/individual-final-summary.tsv"
