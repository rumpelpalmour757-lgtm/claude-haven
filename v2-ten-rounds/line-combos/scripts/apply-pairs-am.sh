#!/bin/sh
# Real patch delivery: git format-patch --binary --full-index + git am --3way,
# in both supported orders for the two statically clean pairs.
# Candidate SHAs are read from the existing detached worktrees, never guessed.
set -u
M="$HOME/r3/v2-combo-mirror.git"
WORK="$HOME/r3/v2-combo-work"
ROOT='<home>/v2-ten-rounds/line-combos'
P="$ROOT/evidence/patches"
E="$ROOT/evidence/pairs"
BASE=b516291f98568bb664dceef5e000d6a6deaa6501
export PATH=/usr/local/go/bin:$PATH
export CGO_ENABLED=0
export GOFLAGS=-mod=mod
RUN='TestAccountRelayReturnsWhileItsNamespaceIsInUse|TestAccountRelayStaysDownWithoutBoundProcesses|TestAttachRestoresRelaysForNamespacesInUse|TestAccountNetworkBridgeAuthAndRelay|TestAccountNamespaceMasksServicesOutsideTheNamespace|TestAccountNamespaceDropsPrivilegesForGood'
: > "$ROOT/evidence/am-patch-sha256.tsv"
for n in pr19 network resume; do
  sha=$(git -C "$WORK/$n" rev-parse HEAD)
  git -C "$M" format-patch --binary --full-index --no-cc --stdout -1 "$sha" > "$P/am-$n.patch"
  printf '%s\t%s\t%s\n' "$n" "$sha" "$(sha256sum "$P/am-$n.patch" | cut -d' ' -f1)" >> "$ROOT/evidence/am-patch-sha256.tsv"
done
for order in pr19-network network-pr19 pr19-resume resume-pr19; do
  dir="$WORK/am-$order"
  log="$E/am-$order.txt"
  [ -d "$dir/.git" ] || git -C "$M" worktree add --detach "$dir" "$BASE" > "$E/am-worktree-$order.log" 2>&1
  git -C "$dir" reset --hard "$BASE" > "$E/am-reset-$order.log" 2>&1
  git -C "$dir" clean -fdx >> "$E/am-reset-$order.log" 2>&1
  git -C "$dir" am --abort >/dev/null 2>&1 || true
  git -C "$dir" config user.name 'v2-combo-test'
  git -C "$dir" config user.email 'v2-combo-test@local.invalid'
  first=$(echo "$order" | cut -d- -f1)
  second=$(echo "$order" | cut -d- -f2)
  {
    echo "pair=$order"
    echo "base=$BASE"
    echo "application_order=$first,$second"
    echo "method=git am --3way format-patch --binary --full-index"
    for n in "$first" "$second"; do
      echo "patch=$P/am-$n.patch sha256=$(sha256sum "$P/am-$n.patch" | cut -d' ' -f1)"
      echo "--- git am --3way $n ---"
      git -C "$dir" am --3way "$P/am-$n.patch" 2>&1
      echo "am_exit=$?"
    done
    echo '--- conflicts/unmerged ---'
    git -C "$dir" diff --name-only --diff-filter=U 2>&1 | head -60
    echo '--- head/log ---'
    git -C "$dir" log --oneline -4 2>&1
    echo '--- status ---'
    git -C "$dir" status --short | head -60
    mkdir -p "$dir/internal/workbench/web"
    printf '<!doctype html><meta charset="utf-8"><title>stub</title>\n' > "$dir/internal/workbench/web/index.html"
    echo "stub_sha256=$(sha256sum "$dir/internal/workbench/web/index.html" | cut -d' ' -f1)"
    echo '--- compile-only ./internal/workbench ---'
    (cd "$dir" && go test -count=1 -run '^$' ./internal/workbench) > "$E/am-compile-$order.log" 2>&1
    echo "compile_exit=$?"; tail -25 "$E/am-compile-$order.log"
    echo '--- targeted go tests ---'
    (cd "$dir" && go test -count=1 -run "$RUN" ./internal/workbench) > "$E/am-tests-$order.log" 2>&1
    echo "test_exit=$?"; tail -50 "$E/am-tests-$order.log"
  } > "$log" 2>&1
  echo "$order: $(grep -E '^(am|compile|test)_exit=' "$log" | tr '\n' ' ')"
done
