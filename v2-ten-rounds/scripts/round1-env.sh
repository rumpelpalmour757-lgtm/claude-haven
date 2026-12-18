#!/bin/bash
# V2 Round 1: environment, tools, versions, isolation checks. Read-only on repos.
set +e
ROOT="$1"
E="$ROOT/evidence/round1"
mkdir -p "$E"
{
  echo "UTC=$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
  echo "LOCAL_TAIPEI=$(TZ=Asia/Taipei date '+%Y-%m-%dT%H:%M:%S%z')"
  echo "UNAME=$(uname -a)"
  echo "ARCH=$(uname -m)"
  echo "CPU_MODEL=$(awk -F: '/model name/{print $2; exit}' /proc/cpuinfo | sed 's/^ //')"
  echo "CPU_COUNT=$(nproc)"
  echo "MEM_TOTAL_KB=$(awk '/MemTotal/{print $2}' /proc/meminfo)"
  echo "MEM_AVAILABLE_KB=$(awk '/MemAvailable/{print $2}' /proc/meminfo)"
  echo "DF_TMP=$(df -k /tmp | tail -1)"
  echo "DF_HOME=$(df -k "$HOME" | tail -1)"
  echo "ULIMIT_NOFILE=$(ulimit -n)"
  echo "ULIMIT_PROC=$(ulimit -u)"
} > "$E/environment.txt" 2>&1

for spec in \
  "git|git --version|$(command -v git)" \
  "go|/usr/local/go/bin/go version|/usr/local/go/bin/go" \
  "node|$HOME/node-v22.19.0-linux-x64/bin/node --version|$HOME/node-v22.19.0-linux-x64/bin/node" \
  "python3|python3 --version|$(command -v python3)" \
  "curl|curl --version|$(command -v curl)"; do
  IFS='|' read -r name cmd bin <<< "$spec"
  eval "$cmd" > "$E/tool-$name.txt" 2>&1
  echo "exit=$?" >> "$E/tool-$name.txt"
  sha256sum "$bin" >> "$E/tool-$name.txt" 2>&1 || echo "sha256=UNAVAILABLE" >> "$E/tool-$name.txt"
done

cd ~/r3/base || exit 1
{
  echo "PWD=$(pwd)"
  echo "GIT_STATUS_BEGIN"
  git status --porcelain
  echo "GIT_STATUS_END"
  echo "HEAD=$(git rev-parse HEAD)"
  echo "REMOTE=$(git remote get-url origin)"
} > "$E/repo-state.txt" 2>&1

git fetch origin --prune >> "$E/repo-state.txt" 2>&1
echo "FETCH_EXIT=$?" >> "$E/repo-state.txt"

for sha in \
  aaa96e84c8b3322805498896b4d6cc0f2ab1bcd9 \
  f5f7815b502ffd070f0ffeebbf00d87f56f1d441 \
  d2ed0397c0188b0ab472b9334acc5ecad5c06a97 \
  f046efd0ee89f22b76f596d6136d5fbe76cb044c \
  4a97141a3abaf4bc02fc527aca965766313ee589 \
  b516291f98568bb664dceef5e000d6a6deaa6501 \
  ba24d15f17d77fcd9d37ad05a3c1b3786666753d \
  8c552b1a10fd3d20bd894a5322255b8cd3133def \
  23631e914e1b8c18c055a21445c258bd917c7e64 \
  7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f \
  5ca05597f249dc524af96d3cc362ce5ece32513a \
  d3e6f7f5f0eb4d7831a836f415ed587068993f33 \
  7bbe10bc571fef2539b32fc22a303a8ae3adae64 \
  56265a5eb2bb2a2a8f7a3b982418b8720a178abe \
  5752c1fb1e1875b1d2fe96573646f7bd1f868b2a \
  a93099b806d4aff39a3bc6e3113f82d3dc604074; do
  f="$E/commit-$sha.txt"
  git cat-file -e "${sha}^{commit}" > "$f" 2>&1
  rc=$?
  echo "commit=$sha object_check_exit=$rc" >> "$f"
  if [ $rc -eq 0 ]; then git show -s --format='%H%n%ci%n%an%n%s' "$sha" >> "$f" 2>&1; fi
done

for ref in \
  refs/heads/main \
  refs/heads/fix/browser-profiles-audit \
  refs/heads/gemini/haven-0.2.6-optimizations \
  refs/heads/claude/r3-account-network \
  refs/heads/claude/r3-resume-recovery; do
  f="$E/ref-$(echo "$ref" | tr '/' '_').txt"
  git ls-remote origin "$ref" > "$f" 2>&1
  echo "exit=$?" >> "$f"
done

find "$E" -type f -name '*.txt' -print0 | sort -z | xargs -0 sha256sum > "$ROOT/evidence/round1-SHA256SUMS.txt" 2>/dev/null
echo ROUND1_ENV_DONE
