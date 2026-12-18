#!/bin/bash
set -eu
export PATH=/usr/local/go/bin:$PATH
ROOT="${1:-$HOME/r3/v2-acct-pr19}"
cd "$ROOT"
mkdir -p internal/workbench/web
[ -f internal/workbench/web/index.html ] || printf '%s\n' '<!doctype html><title>test asset</title>' > internal/workbench/web/index.html
go test ./internal/workbench -count=1 -run '^(TestAccountEnvironmentABOnlyPrivateIsolationAndExplicitShare|TestAccountLockAndRevokeIsolateClaimedVsPendingNativeQueueAcrossAB|TestObservedLoginAndRotationDelayedLostRefusedNoFalseCloseOrReplay|TestLockedDefaultDenyExhaustiveRouteTraversalAndZeroLeak|TestLockedDisconnectsApprovalSSEAndCancelsQueuedNativeWork|TestWorkspaceControlBridgeRejectsAllRoutesWhenLocked|TestPasswordChangeLogoutAndRevocationInvalidateSessionsAndCredentials|TestRecoveryHTTPRegistrationEnrollmentAndLockedReset|TestClaudeAccountPanelConcurrentWindowsAndLock|TestClaudeCrossAccountTranscriptResume|TestClaudeAccountSwitchThroughSharedSession|TestSessionSummaryAccountAfterRestartAndSwitch|TestMobileCLIAccountAndConnectionBoundaries|TestNativeClaimSkipsDisconnectedWindow|TestNativeRunningRequestExpires)$' -v 2>&1 | tee /tmp/v2-acct-core-tests.log
