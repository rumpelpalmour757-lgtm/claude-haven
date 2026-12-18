#!/bin/bash
set -eu
export PATH=/usr/local/go/bin:$PATH
SRC='<home>/v2-ten-rounds/line-accounts/cases'
EVID='<home>/v2-ten-rounds/line-accounts/evidence/versions'
mkdir -p "$EVID"
for spec in \
  'pr19 23631e914e1b8c18c055a21445c258bd917c7e64' \
  'pr13 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f' \
  'identity 5ca05597f249dc524af96d3cc362ce5ece32513a' \
  'desktop d3e6f7f5f0eb4d7831a836f415ed587068993f33' \
  'network 7bbe10bc571fef2539b32fc22a303a8ae3adae64' \
  'resume 56265a5eb2bb2a2a8f7a3b982418b8720a178abe' \
  'p0test 5752c1fb1e1875b1d2fe96573646f7bd1f868b2a'; do
  set -- $spec
  name=$1; commit=$2
  root="$HOME/r3/v2-acct-$name"
  if [ ! -f "$root/.git" ]; then
    git -C ~/r3/base worktree add --detach "$root" "$commit" >/dev/null
  fi
  cp "$SRC/v2_account_line_test.go" "$root/internal/workbench/v2_account_line_test.go"
  cp "$SRC/v2_account_stress_test.go" "$root/internal/workbench/v2_account_stress_test.go"
  mkdir -p "$root/internal/workbench/web"
  [ -f "$root/internal/workbench/web/index.html" ] || printf '%s\n' '<!doctype html><title>test asset</title>' > "$root/internal/workbench/web/index.html"
  cd "$root"
  mkdir -p "$EVID/$commit"
  printf 'NAME=%s\nCOMMIT=%s\n' "$name" "$(git rev-parse HEAD)" > "$EVID/$commit/meta.txt"
  go test ./internal/workbench -count=1 -run '^TestV2Acct' -v > "$EVID/$commit/custom.log" 2>&1 || true
  go test ./internal/workbench -count=1 -run '^(TestAccountEnvironmentABOnlyPrivateIsolationAndExplicitShare|TestAccountLockAndRevokeIsolateClaimedVsPendingNativeQueueAcrossAB|TestObservedLoginAndRotationDelayedLostRefusedNoFalseCloseOrReplay|TestLockedDefaultDenyExhaustiveRouteTraversalAndZeroLeak|TestLockedDisconnectsApprovalSSEAndCancelsQueuedNativeWork|TestWorkspaceControlBridgeRejectsAllRoutesWhenLocked|TestPasswordChangeLogoutAndRevocationInvalidateSessionsAndCredentials|TestRecoveryHTTPRegistrationEnrollmentAndLockedReset|TestClaudeAccountPanelConcurrentWindowsAndLock|TestMobileCLIAccountAndConnectionBoundaries|TestSessionSummaryAccountAfterRestartAndSwitch|TestHostCLIStatusReportsRunningVMLocked|TestHostCLIFirstLoginWaitsForVerifiedManagedAccount|TestHostCLILoginDoesNotFallBackWhenAccountBrowserFails)$' -v > "$EVID/$commit/core.log" 2>&1 || true
  tail -5 "$EVID/$commit/custom.log"
  tail -5 "$EVID/$commit/core.log"
done
