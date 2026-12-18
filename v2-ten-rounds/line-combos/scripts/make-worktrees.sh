#!/bin/sh
set -eu
MIRROR="$HOME/r3/v2-combo-mirror.git"
WORK="$HOME/r3/v2-combo-work"
ROOT='<home>/v2-ten-rounds/line-combos'
mkdir -p "$WORK" "$ROOT/evidence/worktrees"
add() {
  name="$1"; sha="$2"; dir="$WORK/$name"
  if [ ! -d "$dir/.git" ]; then
    git -C "$MIRROR" worktree prune
    git -C "$MIRROR" worktree add --detach "$dir" "$sha" >"$ROOT/evidence/worktrees/$name.add.log" 2>&1 || return 1
  fi
  actual=$(git -C "$dir" rev-parse HEAD)
  printf '%s\t%s\t%s\t%s\n' "$name" "$sha" "$actual" "$dir" >> "$ROOT/evidence/worktrees/index.tsv.tmp"
}
: > "$ROOT/evidence/worktrees/index.tsv"
add main b516291f98568bb664dceef5e000d6a6deaa6501
add p18 4a97141a3abaf4bc02fc527aca965766313ee589
add g22 ba24d15f17d77fcd9d37ad05a3c1b3786666753d
add pr19 0a9f2a3d609cd27f724a75d500eb4ce5c84e4707
add pr13 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f
add h19doc 23631e914e1b8c18c055a21445c258bd917c7e64
add identity 5ca05597f249dc524af96d3cc362ce5ece32513a
add isolation d3e6f7f5f0eb4d7831a836f415ed587068993f33
add network 7bbe10bc571fef2539b32fc22a303a8ae3adae64
add resume 56265a5eb2bb2a2a8f7a3b982418b8720a178abe
add testp0 5752c1fb1e1875b1d2fe96573646f7bd1f868b2a
add testfiles a93099b806d4aff39a3bc6e3113f82d3dc604074
add deskint 8c552b1a10fd3d20bd894a5322255b8cd3133def
sort -u "$ROOT/evidence/worktrees/index.tsv.tmp" > "$ROOT/evidence/worktrees/index.tsv"
rm -f "$ROOT/evidence/worktrees/index.tsv.tmp"
echo 'created worktrees:'
cat "$ROOT/evidence/worktrees/index.tsv"
