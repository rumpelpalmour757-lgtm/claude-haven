#!/bin/sh
set -u
MIRROR="$HOME/r3/v2-combo-mirror.git"
ROOT='<home>/v2-ten-rounds/line-combos'
OUT="$ROOT/evidence/candidates"
mkdir -p "$OUT"
ids='4a97141a3abaf4bc02fc527aca965766313ee589 5ca05597f249dc524af96d3cc362ce5ece32513a ba24d15f17d77fcd9d37ad05a3c1b3786666753d 0a9f2a3d609cd27f724a75d500eb4ce5c84e4707 23631e914e1b8c18c055a21445c258bd917c7e64 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f 5ca05597f249dc524af96d3cc362ce5ece32513a d3e6f7f5f0eb4d7831a836f415ed587068993f33 7bbe10bc571fef2539b32fc22a303a8ae3adae64 56265a5eb2bb2a2a8f7a3b982418b8720a178abe 8c552b1a10fd3d20bd894a5322255b8cd3133def b516291f98568bb664dceef5e000d6a6deaa6501 5752c1fb1e1875b1d2fe96573646f7bd1f868b2a a93099b806d4aff39a3bc6e3113f82d3dc604074'
for id in $ids; do
  short=$(printf '%s' "$id" | cut -c1-12)
  {
    echo "commit=$id"
    git -C "$MIRROR" show -s --format='subject=%s%nauthor=%an <%ae>%nauthor_date=%ai%ncommit_date=%ci%nparents=%P' "$id"
    echo '--- stat vs first parent ---'
    git -C "$MIRROR" show --stat --format='' --no-renames "$id" | head -120
    echo '--- merge-base with main ---'
    git -C "$MIRROR" merge-base "$id" b516291f98568bb664dceef5e000d6a6deaa6501
  } > "$OUT/$short.txt" 2>&1
done
echo "candidate inspection written to $OUT"
