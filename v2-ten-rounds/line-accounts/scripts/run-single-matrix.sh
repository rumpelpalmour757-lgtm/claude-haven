#!/bin/bash
# Usage: run-single-matrix.sh <worktree-name> <40-char-commit>
set -u
name="$1"
commit="$2"
SRC='<home>/v2-ten-rounds/line-accounts/cases/v2_account_line_test.go'
EVID='<home>/v2-ten-rounds/line-accounts/evidence/versions'
root="$HOME/r3/v2-acct-$name"
mkdir -p "$EVID/$commit"

if ! git -C "$HOME/r3/base" cat-file -e "$commit^{commit}" 2>/dev/null; then
  printf 'ERROR commit object missing: %s\n' "$commit" | tee "$EVID/$commit/custom-matrix.log"
  printf '%s\n' "$?" > "$EVID/$commit/custom-matrix.exit"
  exit 2
fi

if [ ! -f "$root/.git" ]; then
  if ! git -C "$HOME/r3/base" worktree add --detach "$root" "$commit" > "$EVID/$commit/worktree-add.log" 2>&1; then
    printf 'ERROR worktree add failed; see worktree-add.log\n' | tee "$EVID/$commit/custom-matrix.log"
    printf '2\n' > "$EVID/$commit/custom-matrix.exit"
    exit 2
  fi
fi
cd "$root"
actual="$(git rev-parse HEAD)"
if [ "$actual" != "$commit" ]; then
  printf 'ERROR HEAD mismatch want=%s got=%s\n' "$commit" "$actual" > "$EVID/$commit/custom-matrix.log"
  printf '3\n' > "$EVID/$commit/custom-matrix.exit"
  exit 3
fi

cp "$SRC" "$root/internal/workbench/v2_account_line_test.go"
mkdir -p "$root/internal/workbench/web"
if [ ! -f "$root/internal/workbench/web/index.html" ]; then
  printf '%s\n' '<!doctype html><title>test asset</title>' > "$root/internal/workbench/web/index.html"
fi

export PATH=/usr/local/go/bin:$PATH
{
  printf 'NAME=%s\nCOMMIT=%s\nHEAD=%s\n' "$name" "$commit" "$actual"
  printf 'GO=%s\n' "$(go version)"
  printf 'STATUS_BEFORE=%s\n' "$(git status --porcelain=v1 | tr '\n' ' ')"
  printf 'COMMAND=go test ./internal/workbench -count=1 -run ^(TestV2AcctMissingUnknownForeignCardGuardAndRestore|TestV2AcctMarkerOrderIsolationAcrossAB)$ -v\n'
} > "$EVID/$commit/custom-matrix.meta.txt"

go test ./internal/workbench -count=1 -run '^(TestV2AcctMissingUnknownForeignCardGuardAndRestore|TestV2AcctMarkerOrderIsolationAcrossAB)$' -v > "$EVID/$commit/custom-matrix.log" 2>&1
code=$?
printf '%s\n' "$code" > "$EVID/$commit/custom-matrix.exit"
printf '%s\n' "$(git status --porcelain=v1 | tr '\n' ' ')" >> "$EVID/$commit/custom-matrix.meta.txt"
printf 'name=%s commit=%s exit=%s\n' "$name" "$commit" "$code"
tail -8 "$EVID/$commit/custom-matrix.log"
exit 0
