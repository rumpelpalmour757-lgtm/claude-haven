#!/bin/sh
# Apply parent-relative (incremental) patches with 3-way, both orders,
# then compile and run targeted real product tests.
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
for order in pr19-network network-pr19 pr19-resume resume-pr19; do
  dir="$WORK/inc-$order"
  log="$E/incremental-$order.txt"
  [ -d "$dir/.git" ] || git -C "$M" worktree add --detach "$dir" "$BASE" > "$E/inc-worktree-$order.log" 2>&1
  git -C "$dir" reset --hard "$BASE" > "$E/inc-reset-$order.log" 2>&1
  git -C "$dir" clean -fdx >> "$E/inc-reset-$order.log" 2>&1
  first=$(echo "$order" | cut -d- -f1)
  second=$(echo "$order" | cut -d- -f2)
  {
    echo "pair=$order"
    echo "base=$BASE"
    echo "application_order=$first,$second"
    echo "method=git apply --3way parent-relative patch"
    for n in "$first" "$second"; do
      echo "patch=$P/$n.patch sha256=$(sha256sum "$P/$n.patch" | cut -d' ' -f1)"
      echo "--- git apply --3way --check $n ---"
      git -C "$dir" apply --3way --check "$P/$n.patch" 2>&1
      echo "check_exit=$?"
      echo "--- git apply --3way $n ---"
      git -C "$dir" apply --3way "$P/$n.patch" 2>&1
      echo "apply_exit=$?"
    done
    echo '--- conflicts/unmerged ---'
    git -C "$dir" diff --name-only --diff-filter=U 2>&1 | head -40
    echo '--- status ---'
    git -C "$dir" status --short | head -60
    mkdir -p "$dir/internal/workbench/web"
    printf '<!doctype html><meta charset="utf-8"><title>stub</title>\n' > "$dir/internal/workbench/web/index.html"
    echo "stub_sha256=$(sha256sum "$dir/internal/workbench/web/index.html" | cut -d' ' -f1)"
    echo '--- compile-only ./internal/workbench ---'
    (cd "$dir" && go test -count=1 -run '^$' ./internal/workbench) > "$E/inc-compile-$order.log" 2>&1
    echo "compile_exit=$?"; tail -25 "$E/inc-compile-$order.log"
    echo '--- targeted go tests ---'
    (cd "$dir" && go test -count=1 -run "$RUN" ./internal/workbench) > "$E/inc-tests-$order.log" 2>&1
    echo "test_exit=$?"; tail -50 "$E/inc-tests-$order.log"
  } > "$log" 2>&1
  echo "$order: $(grep -E '^(check|apply|compile|test)_exit=' "$log" | tr '\n' ' ')"
done
