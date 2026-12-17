#!/usr/bin/env bash
set -uo pipefail
OUT=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/pr13-pr19
{
  echo "generated_local=$(date '+%Y-%m-%dT%H:%M:%S%:z')"
  echo "generated_utc=$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
  echo "uname=$(uname -a)"
  echo "os_release=$(. /etc/os-release && printf '%s %s' "$PRETTY_NAME" "$VERSION_ID")"
  echo "git=$(git --version)"
  echo "node=$(<wsl-home>/node-v22.19.0-linux-x64/bin/node --version)"
  echo "node_path=<wsl-home>/node-v22.19.0-linux-x64/bin/node"
  echo "go=$(/usr/local/go/bin/go version)"
  echo "gcc=$(gcc --version | head -n 1)"
  echo "wsl_distro=Ubuntu-24.04"
  echo "repo=<wsl-home>/r3/base"
  echo "worktree_pr13=<wsl-home>/r3/ag13head"
  echo "worktree_pr19=<wsl-home>/r3/ag19head"
  echo "evidence=<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence/pr13-pr19"
} > "$OUT/environment.txt"
cat "$OUT/environment.txt"
