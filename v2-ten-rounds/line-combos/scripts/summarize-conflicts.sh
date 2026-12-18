#!/bin/sh
set -u
ROOT='<home>/v2-ten-rounds/line-combos'
C="$ROOT/evidence/conflicts"
{
  echo 'pair	conflicted_files	forward_tree	reverse_tree	order_sensitive'
  for f in "$C"/*.txt; do
    pair=$(basename "$f" .txt)
    files=$(grep '^CONFLICT (content): Merge conflict in ' "$f" | sed 's/^CONFLICT (content): Merge conflict in //' | sort -u | paste -sd',' -)
    fw=$(grep -A1 -- '--- merge-tree' "$f" | tail -1)
    rv=$(grep -A1 -- '--- reverse-order merge-tree ---' "$f" | tail -1)
    order=NO; [ "$fw" != "$rv" ] && order=YES
    printf '%s\t%s\t%s\t%s\t%s\n' "$pair" "$files" "$fw" "$rv" "$order"
  done
} > "$ROOT/evidence/conflict-summary.tsv"
cat "$ROOT/evidence/conflict-summary.tsv"
