#!/bin/sh
# Apply full baseline-relative patches in both supported orders for the two
# statically clean pairs. Everything is done in disposable WSL worktrees.
set -u
M="$HOME/r3/v2-combo-mirror.git"
WORK="$HOME/r3/v2-combo-work"
ROOT='<home>/v2-ten-rounds/line-combos'
P="$ROOT/evidence/patches"
E="$ROOT/evidence/pairs"
BASE=b516291f98568bb664dceef5e000d6a6deaa6501
mkdir -p "$P" "$E"
# full patches relative to the fixed main baseline
for n in pr19 network resume; do
  case "$n" in
    pr19) sha=0a9f2a3d609cd27f724a75d500eb4ce5c84e4707 ;;
    network) sha=7bbe10bc571fef2539b32fc22a303a8ae3adae64 ;;
    resume) sha=56265a5eb2bb2a2a8f7a3b982418b8720a178abe ;;
  esac
  git -C "$M" diff --binary --full-index "$BASE" "$sha" > "$P/full-$n.patch"
  printf '%s\t%s\t%s\n' "$n" "$sha" "$(sha256sum "$P/full-$n.patch" | cut -d' ' -f1)" >> "$ROOT/evidence/full-patch-sha256.tsv.new"
done
sort -u "$ROOT/evidence/full-patch-sha256.tsv.new" > "$ROOT/evidence/full-patch-sha256.tsv"
rm -f "$ROOT/evidence/full-patch-sha256.tsv.new"

for order in pr19-network network-pr19 pr19-resume resume-pr19; do
  dir="$WORK/pair-$order"
  log="$E/apply-$order.txt"
  [ -d "$dir/.git" ] || git -C "$M" worktree add --detach "$dir" "$BASE" > "$E/worktree-$order.log" 2>&1
  git -C "$dir" reset --hard "$BASE" > "$E/reset-$order.log" 2>&1
  git -C "$dir" clean -fdx >> "$E/reset-$order.log" 2>&1
  first=$(echo "$order" | cut -d- -f1)
  second=$(echo "$order" | cut -d- -f2)
  {
    echo "pair=$order"
    echo "base=$BASE"
    echo "application_order=$first,$second"
    echo "head_before=$(git -C "$dir" rev-parse HEAD)"
    for n in "$first" "$second"; do
      echo "patch=$P/full-$n.patch sha256=$(sha256sum "$P/full-$n.patch" | cut -d' ' -f1)"
      echo "--- git apply --check $n ---"
      git -C "$dir" apply --check "$P/full-$n.patch" 2>&1
      echo "check_exit=$?"
      echo "--- git apply $n ---"
      git -C "$dir" apply "$P/full-$n.patch" 2>&1
      echo "apply_exit=$?"
    done
    echo '--- status ---'
    git -C "$dir" status --short | head -80
    echo "stub_hash="
    mkdir -p "$dir/internal/workbench/web"
    printf '<!doctype html><meta charset="utf-8"><title>stub</title>\n' > "$dir/internal/workbench/web/index.html"
    echo "stub_sha256=$(sha256sum "$dir/internal/workbench/web/index.html" | cut -d' ' -f1)"
    echo '--- compile-only go test -run ^$ ./internal/workbench ---'
    (cd "$dir" && PATH=/usr/local/go/bin:$PATH CGO_ENABLED=0 GOFLAGS=-mod=mod go test -count=1 -run '^$' ./internal/workbench) > "$E/compile-$order.log" 2>&1
    echo "compile_exit=$?"
    tail -40 "$E/compile-$order.log"
  } > "$log" 2>&1
  echo "$order done: $(grep -E '^(check|apply|compile)_exit=' "$log" | tr '\n' ' ')"
done
