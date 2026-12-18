#!/bin/sh
# Correct the earlier truncation: merge-tree output was cut at 80 lines, so
# "CONFLICT" text was missing for some pairs. Detect conflict stages instead.
set -u
M="$HOME/r3/v2-combo-mirror.git"
ROOT='<home>/v2-ten-rounds/line-combos'
E="$ROOT/evidence/conflicts"
BASE=b516291f98568bb664dceef5e000d6a6deaa6501
declare_sha() {
  case "$1" in
    p18) git -C "$M" rev-parse 4a97141a3abaf4bc02fc527aca965766313ee589 ;;
    g22) git -C "$M" rev-parse ba24d15f17d77fcd9d37ad05a3c1b3786666753d ;;
    pr19) git -C "$HOME/r3/v2-combo-work/pr19" rev-parse HEAD ;;
    pr13) git -C "$M" rev-parse 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f ;;
    identity) git -C "$M" rev-parse 5ca05597f249dc524af96d3cc362ce5ece32513a ;;
    isolation) git -C "$M" rev-parse d3e6f7f5f0eb4d7831a836f415ed587068993f33 ;;
    network) git -C "$M" rev-parse 7bbe10bc571fef2539b32fc22a303a8ae3adae64 ;;
    resume) git -C "$M" rev-parse 56265a5eb2bb2a2a8f7a3b982418b8720a178abe ;;
    deskint) git -C "$M" rev-parse 8c552b1a10fd3d20bd894a5322255b8cd3133def ;;
    testfiles) git -C "$M" rev-parse a93099b806d4aff39a3bc6e3113f82d3dc604074 ;;
  esac
}
: > "$ROOT/evidence/conflict-summary-corrected.tsv"
printf 'pair\torder\tforward_tree\tconflicted_files\tconflict_count\n' >> "$ROOT/evidence/conflict-summary-corrected.tsv"
for f in "$E"/*.txt; do
  pair=$(basename "$f" .txt)
  a=${pair%%+*}; b=${pair#*+}
  sa=$(declare_sha "$a"); sb=$(declare_sha "$b")
  out="$E/full-$pair.txt"
  {
    echo "pair=$pair order=$a,$b base=$BASE a=$sa b=$sb"
    git -C "$M" merge-tree --write-tree --merge-base="$BASE" "$sa" "$sb"
    echo "exit=$?"
  } > "$out" 2>&1
  tree=$(head -1 "$out" | cut -d' ' -f1)
  [ "$(printf '%s' "$tree" | wc -c)" -eq 40 ] || tree=$(sed -n '2p' "$out" | head -1 | cut -d' ' -f1)
  files=$(awk '$1=="100644" && $3=="3" {sub(/^100644 [0-9a-f]+ 3\t/,""); print}' "$out" | sort -u | paste -sd',' -)
  n=$(awk '$1=="100644" && $3=="3" {c++} END{print c+0}' "$out")
  printf '%s\t%s,%s\t%s\t%s\t%s\n' "$pair" "$a" "$b" "$tree" "$files" "$n" >> "$ROOT/evidence/conflict-summary-corrected.tsv"
done
cat "$ROOT/evidence/conflict-summary-corrected.tsv"
