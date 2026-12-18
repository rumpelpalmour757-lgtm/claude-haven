#!/bin/sh
set -u
ROOT='<home>/v2-ten-rounds/line-combos'
BASE="$HOME/r3/base"
MIRROR="$HOME/r3/v2-combo-mirror.git"
mkdir -p "$ROOT/evidence"
{
  echo "timestamp_local=$(date '+%Y-%m-%dT%H:%M:%S%z')"
  echo "timestamp_utc=$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
  echo "user=$(id -un)@$(hostname)"
  echo "kernel=$(uname -a)"
  echo "base_bare=$(git -C "$BASE" rev-parse --is-bare-repository 2>&1)"
  echo "go=$(/usr/local/go/bin/go version 2>&1)"
  echo "node=$(/mnt/c/Program\ Files/nodejs/node.exe --version 2>&1)"
  echo "python=$(python3 --version 2>&1)"
  echo "git=$(git --version 2>&1)"
  echo '--- object checks in base ---'
  for id in 4a97141a3abaf4bc02fc527aca965766313ee589 ba24d15f17d77fcd9d37ad05a3c1b3786666753d 0a9f2a3d609cd27f724a75d500eb4ce5c84e4707 23631e914e1b8c18c055a21445c258bd917c7e64 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f 5ca05597f249dc524af96d3cc362ce5ece32513a d3e6f7f5f0eb4d7831a836f415ed587068993f33 7bbe10bc571fef2539b32fc22a303a8ae3adae64 56265a5eb2bb2a2a8f7a3b982418b8720a178abe 8c552b1a10fd3d20bd894a5322255b8cd3133def b516291f98568bb664dceef5e000d6a6deaa6501 5752c1fb1e1875b1d2fe96573646f7bd1f868b2a a93099b806d4aff39a3bc6e3113f82d3dc604074; do
    printf '%s %s\n' "$id" "$(git -C "$BASE" cat-file -t "$id" 2>&1 | head -1)"
  done
} > "$ROOT/evidence/probe-environment.txt" 2>&1

if [ ! -d "$MIRROR/objects" ]; then
  git init --bare -q "$MIRROR"
fi
git -C "$MIRROR" fetch -q "$BASE" '+refs/*:refs/base/*' 2>>"$ROOT/evidence/mirror-fetch.log"
for id in 5ca05597f249dc524af96d3cc362ce5ece32513a 4a97141a3abaf4bc02fc527aca965766313ee589; do
  if ! git -C "$MIRROR" cat-file -e "$id^{commit}" 2>/dev/null; then
    git -C "$MIRROR" fetch -q https://github.com/rumpelpalmour757-lgtm/claude-haven.git "$id" >>"$ROOT/evidence/mirror-fetch.log" 2>&1 || true
  fi
done
{
  echo '--- mirror tags/heads ---'
  git -C "$MIRROR" for-each-ref --format='%(refname) %(objectname)' | head -80
  echo '--- mirror object checks ---'
  for id in 4a97141a3abaf4bc02fc527aca965766313ee589 ba24d15f17d77fcd9d37ad05a3c1b3786666753d 0a9f2a3d609cd27f724a75d500eb4ce5c84e4707 23631e914e1b8c18c055a21445c258bd917c7e64 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f 5ca05597f249dc524af96d3cc362ce5ece32513a d3e6f7f5f0eb4d7831a836f415ed587068993f33 7bbe10bc571fef2539b32fc22a303a8ae3adae64 56265a5eb2bb2a2a8f7a3b982418b8720a178abe 8c552b1a10fd3d20bd894a5322255b8cd3133def b516291f98568bb664dceef5e000d6a6deaa6501; do
    printf '%s %s\n' "$id" "$(git -C "$MIRROR" cat-file -t "$id" 2>&1 | head -1)"
  done
} > "$ROOT/evidence/mirror-objects.txt" 2>&1
echo "probe done; see $ROOT/evidence"
