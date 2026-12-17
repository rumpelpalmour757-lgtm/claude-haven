#!/bin/bash
# Corrected labels: N=2fcdf..., P=dcb613...
set -u
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
EV='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-joint/evidence/B'
: > "$EV/reply-link-results.tsv"
for spec in 'BASE 5e531deb10578b24c197db1633a593fdfacdf45e' 'N 7bbe10bc571fef2539b32fc22a303a8ae3adae64' 'P dcb61338128cb08f00f7bf5856239973442608fa'; do
  set -- $spec
  name="$1"; sha="$2"
  wt="$HOME/r3/joint-b-${sha:0:7}"
  cp "$EV/r3_joint_reply_lost_link_test.go" "$wt/internal/workbench/"
  start=$(date +%s%N)
  ( cd "$wt" && go test ./internal/workbench/ -count=1 -v -timeout 10m -run '^TestJointBReplyLostKeepsLink$' ) > "$EV/$name.reply-link.log" 2>&1
  rc=$?
  end=$(date +%s%N)
  ms=$(( (end - start) / 1000000 ))
  pass=$(grep -c '^--- PASS' "$EV/$name.reply-link.log" || true)
  fail=$(grep -c '^--- FAIL' "$EV/$name.reply-link.log" || true)
  skip=$(grep -c '^--- SKIP' "$EV/$name.reply-link.log" || true)
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$name" "$sha" "$rc" "$pass" "$fail" "$skip" "$ms" >> "$EV/reply-link-results.tsv"
done
echo REPLY_LINK_DONE
