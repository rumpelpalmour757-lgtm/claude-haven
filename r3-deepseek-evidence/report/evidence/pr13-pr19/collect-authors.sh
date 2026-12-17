#!/usr/bin/env bash
set -uo pipefail
REPO=<wsl-home>/r3/base
BASE=8c552b1a10fd3d20bd894a5322255b8cd3133def
P13=7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f
P19=0a9f2a3d609cd27f724a75d500eb4ce5c84e4707
for label in base pr13 pr19; do
  case "$label" in
    base) sha="$BASE" ;;
    pr13) sha="$P13" ;;
    pr19) sha="$P19" ;;
  esac
  echo "${label}_author=$(git -C "$REPO" log -1 --format='%an <%ae>' "$sha")"
done
