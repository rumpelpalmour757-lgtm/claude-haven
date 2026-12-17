#!/bin/bash
# Independent B acceptance replay, corrected labels.
# N = <wsl-user>/r3-account-network = 7bbe10bc571fef2539b32fc22a303a8ae3adae64
# P = fix/browser-profiles-audit   = dcb61338128cb08f00f7bf5856239973442608fa
# Product code is not modified; only test files and a web stub are copied in.
set -u
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
SRC='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-scripts'
EV='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-joint/evidence/B'
mkdir -p "$EV"
: > "$EV/results.tsv"
for spec in 'BASE 5e531deb10578b24c197db1633a593fdfacdf45e' 'N 7bbe10bc571fef2539b32fc22a303a8ae3adae64' 'P dcb61338128cb08f00f7bf5856239973442608fa'; do
  set -- $spec
  name="$1"; sha="$2"
  wt="$HOME/r3/joint-b-${sha:0:7}"
  if [ -e "$wt" ] && [ ! -e "$wt/.git" ]; then
    echo "stale non-worktree path: $wt" >&2
    exit 2
  fi
  if [ ! -e "$wt/.git" ]; then
    git -C "$HOME/r3/base" worktree add --detach "$wt" "$sha" > "$EV/$name.worktree-add.log" 2>&1 || {
      printf '%s\tWORKTREE_ADD_FAILED\t-\t-\t-\t-\n' "$name" >> "$EV/results.tsv"
      continue
    }
  fi
  actual=$(git -C "$wt" rev-parse HEAD)
  mkdir -p "$wt/internal/workbench/web"
  [ -e "$wt/internal/workbench/web/index.html" ] || printf '<!doctype html><title>test stub</title>\n' > "$wt/internal/workbench/web/index.html"
  cp "$SRC/r3_q1_delete_consistency_test.go" "$wt/internal/workbench/"
  cp "$SRC/r3_q1_drop_reject_test.go" "$wt/internal/workbench/"
  cp "$SRC/r3_q1_delete_consistency_test.go" "$EV/$name.r3_q1_delete_consistency_test.go"
  cp "$SRC/r3_q1_drop_reject_test.go" "$EV/$name.r3_q1_drop_reject_test.go"
  start=$(date +%s%N)
  ( cd "$wt" && go test ./internal/workbench/ -count=1 -v -timeout 10m -run 'TestR3Q1' ) > "$EV/$name.go-test.log" 2>&1
  rc=$?
  end=$(date +%s%N)
  ms=$(( (end - start) / 1000000 ))
  pass=$(grep -c '^--- PASS' "$EV/$name.go-test.log" || true)
  fail=$(grep -c '^--- FAIL' "$EV/$name.go-test.log" || true)
  skip=$(grep -c '^--- SKIP' "$EV/$name.go-test.log" || true)
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$name" "$actual" "$rc" "$pass" "$fail" "$skip" "$ms" >> "$EV/results.tsv"
done
echo REPLAY_DONE
