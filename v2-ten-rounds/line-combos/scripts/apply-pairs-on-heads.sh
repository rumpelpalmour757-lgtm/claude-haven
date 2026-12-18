#!/bin/sh
# Apply the second candidate's real format-patch on top of the first
# candidate's head, which includes its own prerequisites (e.g. #19 includes #13).
set -u
M="$HOME/r3/v2-combo-mirror.git"
WORK="$HOME/r3/v2-combo-work"
ROOT='<home>/v2-ten-rounds/line-combos'
P="$ROOT/evidence/patches"
E="$ROOT/evidence/pairs"
export PATH=/usr/local/go/bin:$PATH
export CGO_ENABLED=0
export GOFLAGS=-mod=mod
RUN='TestAccountRelayReturnsWhileItsNamespaceIsInUse|TestAccountRelayStaysDownWithoutBoundProcesses|TestAttachRestoresRelaysForNamespacesInUse|TestAccountNetworkBridgeAuthAndRelay|TestAccountNamespaceMasksServicesOutsideTheNamespace|TestAccountNamespaceDropsPrivilegesForGood'
for order in pr19-network network-pr19 pr19-resume resume-pr19; do
  first=$(echo "$order" | cut -d- -f1)
  second=$(echo "$order" | cut -d- -f2)
  dir="$WORK/head-$order"
  log="$E/head-$order.txt"
  base_sha=$(git -C "$WORK/$first" rev-parse HEAD)
  [ -d "$dir/.git" ] || git -C "$M" worktree add --detach "$dir" "$base_sha" > "$E/head-worktree-$order.log" 2>&1
  git -C "$dir" reset --hard "$base_sha" > "$E/head-reset-$order.log" 2>&1
  git -C "$dir" clean -fdx >> "$E/head-reset-$order.log" 2>&1
  git -C "$dir" am --abort >/dev/null 2>&1 || true
  git -C "$dir" config user.name 'v2-combo-test'
  git -C "$dir" config user.email 'v2-combo-test@local.invalid'
  {
    echo "pair=$order"
    echo "base_sha=$base_sha (HEAD of $first worktree; includes its prerequisites)"
    echo "application_order=$first,$second"
    echo "method=git am --3way $P/am-$second.patch"
    echo "patch_sha256=$(sha256sum "$P/am-$second.patch" | cut -d' ' -f1)"
    echo '--- git am --3way ---'
    git -C "$dir" am --3way "$P/am-$second.patch" 2>&1
    echo "am_exit=$?"
    echo '--- conflicts/unmerged ---'
    git -C "$dir" diff --name-only --diff-filter=U 2>&1 | head -60
    echo '--- log ---'
    git -C "$dir" log --oneline -3 2>&1
    mkdir -p "$dir/internal/workbench/web"
    if [ ! -f "$dir/internal/workbench/web/index.html" ]; then
      printf '<!doctype html><meta charset="utf-8"><title>stub</title>\n' > "$dir/internal/workbench/web/index.html"
    fi
    echo "stub_sha256=$(sha256sum "$dir/internal/workbench/web/index.html" | cut -d' ' -f1)"
    echo '--- compile-only ./internal/workbench ---'
    (cd "$dir" && go test -count=1 -run '^$' ./internal/workbench) > "$E/head-compile-$order.log" 2>&1
    echo "compile_exit=$?"; tail -20 "$E/head-compile-$order.log"
    echo '--- targeted go tests ---'
    (cd "$dir" && go test -count=1 -run "$RUN" ./internal/workbench) > "$E/head-tests-$order.log" 2>&1
    echo "test_exit=$?"; tail -40 "$E/head-tests-$order.log"
  } > "$log" 2>&1
  echo "$order: $(grep -E '^(am|compile|test)_exit=' "$log" | tr '\n' ' ')"
done
