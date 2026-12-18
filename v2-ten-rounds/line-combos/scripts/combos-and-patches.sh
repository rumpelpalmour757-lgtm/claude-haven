#!/bin/sh
set -u
M="$HOME/r3/v2-combo-mirror.git"
ROOT='<home>/v2-ten-rounds/line-combos'
P="$ROOT/evidence/patches"
C="$ROOT/evidence/conflicts"
mkdir -p "$P" "$C"
ids='p18:4a97141a3abaf4bc02fc527aca965766313ee589 g22:ba24d15f17d77fcd9d37ad05a3c1b3786666753d pr19:0a9f2a3d609cd27f724a75d500eb4ce5c84e4707 pr13:7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f identity:5ca05597f249dc524af96d3cc362ce5ece32513a isolation:d3e6f7f5f0eb4d7831a836f415ed587068993f33 network:7bbe10bc571fef2539b32fc22a303a8ae3adae64 resume:56265a5eb2bb2a2a8f7a3b982418b8720a178abe deskint:8c552b1a10fd3d20bd894a5322255b8cd3133def testp0:5752c1fb1e1875b1d2fe96573646f7bd1f868b2a testfiles:a93099b806d4aff39a3bc6e3113f82d3dc604074'
: > "$ROOT/evidence/patch-sha256.tsv"
for pair in $ids; do
  name=${pair%%:*}; sha=${pair#*:}
  parent=$(git -C "$M" rev-parse "$sha^")
  git -C "$M" diff "$parent" "$sha" > "$P/$name.patch"
  printf '%s\t%s\t%s\t%s\n' "$name" "$sha" "$parent" "$(sha256sum "$P/$name.patch" | cut -d' ' -f1)" >> "$ROOT/evidence/patch-sha256.tsv"
done
BASE=b516291f98568bb664dceef5e000d6a6deaa6501
pairs='p18:g22 p18:pr19 p18:identity p18:network p18:resume p18:testfiles g22:deskint pr19:pr13 identity:isolation identity:network network:resume pr19:identity pr19:network pr19:resume p18:isolation g22:pr19'
for pair in $pairs; do
  a=${pair%%:*}; b=${pair#*:}
  sha_a=$(grep "^$a	" "$ROOT/evidence/patch-sha256.tsv" | cut -f2)
  sha_b=$(grep "^$b	" "$ROOT/evidence/patch-sha256.tsv" | cut -f2)
  out="$C/$a+$b.txt"
  {
    echo "pair=$a+$b"
    echo "order=$a,$b"
    echo "base=$BASE"
    echo "a=$sha_a"
    echo "b=$sha_b"
    echo '--- merge-tree --write-tree --merge-base ---'
    git -C "$M" merge-tree --write-tree --merge-base="$BASE" "$sha_a" "$sha_b" 2>&1 | head -80
    echo "merge_tree_exit=${PIPESTATUS:-unknown}"
    echo '--- reverse-order merge-tree ---'
    git -C "$M" merge-tree --write-tree --merge-base="$BASE" "$sha_b" "$sha_a" 2>&1 | head -80
  } > "$out" 2>&1
done
: > "$ROOT/evidence/merge-tree-summary.tsv"
for f in "$C"/*.txt; do
  pair=$(basename "$f" .txt)
  conflict=$(grep -ciE 'CONFLICT|conflict' "$f" || true)
  printf '%s\tconflict_lines=%s\n' "$pair" "$conflict" >> "$ROOT/evidence/merge-tree-summary.tsv"
done
cat "$ROOT/evidence/merge-tree-summary.tsv"
