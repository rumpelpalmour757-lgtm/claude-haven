#!/bin/sh
# Short batch: targeted real product tests (not compile-only) for named worktrees.
set -u
ROOT='<home>/v2-ten-rounds/line-combos'
S="$ROOT/scripts/run-go.sh"
OUT="$ROOT/evidence/individual-go-targeted.tsv"
[ -f "$OUT" ] || printf 'worktree\tpackage\tbuild\ttest\tlog\tstub_sha256\tregex\n' > "$OUT"
WB='TestAccountNetworkBridgeAuthAndRelay|TestAccountNamespaceMasksServicesOutsideTheNamespace|TestAccountEnvironmentBrokenOrRestored|TestAgentLockedAccountKeepsJobAndStatusReadable|TestAccountRelayReturnsWhileItsNamespaceIsInUse|TestAccountRelayStaysDownWithoutBoundProcesses|TestAttachRestoresRelaysForNamespacesInUse'
CG='TestInstalledComponentsCarryNoProductIdentity|TestClaudeDesktopInstallerReportsKeptPartialDownload|TestToolDownloadKeepsPartialAndResumes|TestProfileLimaHomeStorageLinks'
for wt in "$@"; do
  for spec in "wb:./internal/workbench:$WB" "cg:./internal/cage:$CG"; do
    tag=${spec%%:*}; rest=${spec#*:}; pkg=${rest%%:*}; regex=${rest#*:}
    out=$(sh "$S" "$wt" "$pkg" "$regex" 2>&1)
    log=$(printf '%s\n' "$out" | grep '^log=' | cut -d= -f2-)
    [ -n "$log" ] || log='(no log)'
    be=$(grep -E '^build_exit=' "$log" | tail -1 | cut -d= -f2)
    te=$(grep -E '^test_exit=' "$log" | tail -1 | cut -d= -f2)
    stub=$(grep -E '^stub=' "$log" | head -1 | cut -d= -f2 | cut -d' ' -f1)
    [ -z "$be" ] && be=ERROR
    [ -z "$te" ] && te=ERROR
    [ -z "$stub" ] && stub='(none)'
    printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$wt" "$pkg" "$be" "$te" "$(basename "$log")" "$stub" "$regex" >> "$OUT"
    printf '%s %s build=%s test=%s\n' "$wt" "$pkg" "$be" "$te"
  done
done
