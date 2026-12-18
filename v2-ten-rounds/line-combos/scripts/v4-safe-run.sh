#!/bin/sh
set -u
W="$HOME/r3/v2-combo-work/g22"
ROOT='<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-combos'
OUT="$ROOT/evidence/v4-safe-runs.txt"
mkdir -p "$ROOT/evidence/v4"
export PATH=/usr/local/go/bin:$PATH
export CGO_ENABLED=0
export GOFLAGS=-mod=mod
{
  echo "worktree=$W head=$(git -C "$W" rev-parse HEAD)"
  echo '=== check-script-syntax.mjs (static parse of PS1) ==='
  sh "$ROOT/scripts/run-node.sh" "$W/scripts/check-script-syntax.mjs" \
    "$W/scripts/test-windows-update-flow.ps1" \
    "$W/scripts/test-windows-installation-files.ps1" \
    "$W/packaging/windows/installation-files.ps1" 2>&1
  echo "check_script_syntax_exit=$?"
  echo '=== check-repository-files.mjs (privacy scan) ==='
  (cd "$W" && sh "$ROOT/scripts/run-node.sh" scripts/check-repository-files.mjs) 2>&1 | head -80
  echo "check_repository_files_exit=$?"
  echo '=== check-version.mjs ==='
  (cd "$W" && sh "$ROOT/scripts/run-node.sh" scripts/check-version.mjs) 2>&1 | head -40
  echo "check_version_exit=$?"
  echo '=== go updater/workbench targeted tests (safe, no install) ==='
  (cd "$W" && go test -count=1 -run 'TestUpdater|TestUpdate|TestInstall' ./internal/workbench) > "$ROOT/evidence/v4/go-updater-tests.log" 2>&1
  echo "go_updater_exit=$?"; tail -40 "$ROOT/evidence/v4/go-updater-tests.log"
} > "$OUT" 2>&1
cat "$OUT"
