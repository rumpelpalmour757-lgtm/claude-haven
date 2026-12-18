#!/bin/sh
# usage: run-go.sh <worktree-name> <go-package> [test-regex]
set -u
WT="$1"
PKG="$2"
REGEX="${3:-}"
DIR="$HOME/r3/v2-combo-work/$WT"
ROOT='<home>/v2-ten-rounds/line-combos'
SUFFIX=''
[ -n "$REGEX" ] && SUFFIX="-targeted$(printf '%s' "$REGEX" | sha256sum | cut -c1-8)"
LOG="$ROOT/evidence/go-$WT-$(echo "$PKG" | tr '/.' '__')$SUFFIX.log"
export PATH=/usr/local/go/bin:$PATH
export GOFLAGS=-mod=mod
export CGO_ENABLED=0
cd "$DIR"
mkdir -p internal/workbench/web
STUB='internal/workbench/web/index.html'
if [ ! -f "$STUB" ]; then
  printf '<!doctype html><meta charset="utf-8"><title>stub</title>\n' > "$STUB"
  echo "stub_created=1 sha256=$(sha256sum "$STUB" | cut -d' ' -f1)" >> "$LOG.stub.txt"
fi
{
  echo "timestamp=$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
  echo "worktree=$DIR"
  echo "head=$(git -C "$DIR" rev-parse HEAD)"
  echo "package=$PKG regex=$REGEX"
  echo "stub=$(sha256sum "$STUB" | cut -d' ' -f1) path=$STUB"
  echo '--- go vet/build package ---'
  go build "$PKG"
  build_code=$?
  echo "build_exit=$build_code"
  echo '--- go test ---'
  if [ -n "$REGEX" ]; then
    go test -count=1 -run "$REGEX" "$PKG"
    test_code=$?
  else
    go test -count=1 "$PKG"
    test_code=$?
  fi
  echo "test_exit=$test_code"
} >"$LOG" 2>&1
echo "log=$LOG"
grep -E '^(build_exit|test_exit)=' "$LOG" || true
exit 0
