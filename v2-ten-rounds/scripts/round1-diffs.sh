#!/bin/bash
# Round 1: immutable version list, full diffs, ancestry and file coverage.
set +e
ROOT="$1"
E="$ROOT/evidence/round1/diffs"
mkdir -p "$E"
cd ~/r3/base || exit 1

python3 - "$ROOT/versions.json" <<'PY'
import json,sys
v={
 "captured_utc":"2026-12-17T17:39:07Z",
 "timezone":"Asia/Taipei",
 "repository":"https://github.com/rumpelpalmour757-lgtm/claude-haven.git",
 "fixed_versions":{
  "W24":"aaa96e84c8b3322805498896b4d6cc0f2ab1bcd9",
  "W25":"f5f7815b502ffd070f0ffeebbf00d87f56f1d441",
  "W26":"d2ed0397c0188b0ab472b9334acc5ecad5c06a97",
  "W29":"f046efd0ee89f22b76f596d6136d5fbe76cb044c",
  "W32":"4a97141a3abaf4bc02fc527aca965766313ee589",
  "main":"b516291f98568bb664dceef5e000d6a6deaa6501",
  "P":"4a97141a3abaf4bc02fc527aca965766313ee589",
  "P_main_baseline":"b516291f98568bb664dceef5e000d6a6deaa6501",
  "G":"ba24d15f17d77fcd9d37ad05a3c1b3786666753d",
  "G_baseline":"8c552b1a10fd3d20bd894a5322255b8cd3133def",
  "PR19":"23631e914e1b8c18c055a21445c258bd917c7e64",
  "PR13":"7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f",
  "identity_candidate":"5ca05597f249dc524af96d3cc362ce5ece32513a",
  "desktop_isolation":"d3e6f7f5f0eb4d7831a836f415ed587068993f33",
  "network":"7bbe10bc571fef2539b32fc22a303a8ae3adae64",
  "resume":"56265a5eb2bb2a2a8f7a3b982418b8720a178abe",
  "p0_test":"5752c1fb1e1875b1d2fe96573646f7bd1f868b2a",
  "files_test":"a93099b806d4aff39a3bc6e3113f82d3dc604074"
 },
 "actual_remote_heads":{
  "main":"b516291f98568bb664dceef5e000d6a6deaa6501",
  "fix/browser-profiles-audit":"4a97141a3abaf4bc02fc527aca965766313ee589",
  "gemini/haven-0.2.6-optimizations":"ba24d15f17d77fcd9d37ad05a3c1b3786666753d",
  "claude/r3-account-network":"7bbe10bc571fef2539b32fc22a303a8ae3adae64",
  "claude/r3-resume-recovery":"56265a5eb2bb2a2a8f7a3b982418b8720a178abe"
 },
 "historical_notice":"Previous passes without raw same-version/same-input/same-assertion/same-environment evidence are revoked pending re-verification."
}
json.dump(v,open(sys.argv[1],'w'),ensure_ascii=False,indent=2)
PY
echo "versions_json_exit=$?" > "$ROOT/evidence/round1/versions-write.txt"

pairs=(
 "W24_W25 aaa96e84c8b3322805498896b4d6cc0f2ab1bcd9 f5f7815b502ffd070f0ffeebbf00d87f56f1d441"
 "W25_W26 f5f7815b502ffd070f0ffeebbf00d87f56f1d441 d2ed0397c0188b0ab472b9334acc5ecad5c06a97"
 "W26_W32 d2ed0397c0188b0ab472b9334acc5ecad5c06a97 4a97141a3abaf4bc02fc527aca965766313ee589"
 "W32_Platest 4a97141a3abaf4bc02fc527aca965766313ee589 4a97141a3abaf4bc02fc527aca965766313ee589"
 "main_P b516291f98568bb664dceef5e000d6a6deaa6501 4a97141a3abaf4bc02fc527aca965766313ee589"
 "desktop_G 8c552b1a10fd3d20bd894a5322255b8cd3133def ba24d15f17d77fcd9d37ad05a3c1b3786666753d"
 "PR13_PR19 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f 23631e914e1b8c18c055a21445c258bd917c7e64"
 "iso_identity d3e6f7f5f0eb4d7831a836f415ed587068993f33 5ca05597f249dc524af96d3cc362ce5ece32513a"
 "net_resume 7bbe10bc571fef2539b32fc22a303a8ae3adae64 56265a5eb2bb2a2a8f7a3b982418b8720a178abe"
)
for row in "${pairs[@]}"; do
  set -- $row; label=$1; a=$2; b=$3
  git merge-base "$a" "$b" > "$E/$label.merge-base.txt" 2>&1
  echo "merge_base_exit=$?" >> "$E/$label.merge-base.txt"
  git diff --name-status "$a" "$b" > "$E/$label.name-status.txt" 2>&1
  echo "diff_exit=$?" >> "$E/$label.name-status.txt"
  git diff --stat "$a" "$b" > "$E/$label.stat.txt" 2>&1
  git diff "$a" "$b" > "$E/$label.full.diff" 2>&1
done

# Relevant files at each W version, with hashes and line counts.
for pair in "W24 aaa96e84c8b3322805498896b4d6cc0f2ab1bcd9" "W25 f5f7815b502ffd070f0ffeebbf00d87f56f1d441" "W26 d2ed0397c0188b0ab472b9334acc5ecad5c06a97" "W29 f046efd0ee89f22b76f596d6136d5fbe76cb044c" "W32 4a97141a3abaf4bc02fc527aca965766313ee589"; do
  set -- $pair; label=$1; sha=$2
  out="$E/$label.relevant-files.txt"
  : > "$out"
  for f in \
    internal/managedproxy/protocol_core_test.go \
    scripts/test-proxy-core.mjs \
    internal/cage/desktop-downloads.py \
    internal/cage/browser-profiles.mjs \
    internal/cage/browser-downloads.mjs \
    internal/cage/save-download.py \
    internal/workbench/browser_profiles_http.go \
    internal/workbench/account_network.go \
    internal/workbench/account_network_recovery.go \
    ui/src/account-lock.mjs; do
    blob=$(git rev-parse "$sha:$f" 2>/dev/null)
    if [ $? -eq 0 ]; then
      lines=$(git show "$sha:$f" | wc -l)
      echo "$f blob=$blob lines=$lines" >> "$out"
    else
      echo "$f MISSING" >> "$out"
    fi
  done
done
find "$E" -type f -print0 | sort -z | xargs -0 sha256sum > "$ROOT/evidence/round1/diffs-SHA256SUMS.txt"
echo ROUND1_DIFFS_DONE
