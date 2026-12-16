#!/bin/bash
# Prints the product's guest scripts and controller commands for one commit.
# Usage: prepare.sh PRODUCT_CHECKOUT OUT_DIR
# The two dump tests are copied in, run, and removed again; the checkout is a
# temporary copy that is never committed.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
src=$1
out=$2
mkdir -p "$out"
out=$(cd "$out" && pwd)
. "$here/ids.env"
placeholder=
if [ -z "$(ls -A "$src/internal/workbench/web" 2>/dev/null)" ]; then
  mkdir -p "$src/internal/workbench/web"
  printf '<!doctype html>\n' > "$src/internal/workbench/web/index.html"
  placeholder=1
fi
cp "$here/dump/zz_r3p0_cage_dump_test.go.txt" "$src/internal/cage/zz_r3p0_cage_dump_test.go"
cp "$here/dump/zz_r3p0_wb_dump_test.go.txt" "$src/internal/workbench/zz_r3p0_wb_dump_test.go"
cleanup() {
  rm -f "$src/internal/cage/zz_r3p0_cage_dump_test.go" "$src/internal/workbench/zz_r3p0_wb_dump_test.go"
  if [ -n "$placeholder" ]; then rm -f "$src/internal/workbench/web/index.html"; rmdir "$src/internal/workbench/web" 2>/dev/null || :; fi
}
trap cleanup EXIT
(cd "$src" && R3P0_OUT="$out" go test -count=1 -run '^TestR3P0DumpCageScripts$' ./internal/cage/ >"$out/dump-cage.log" 2>&1) || { cat "$out/dump-cage.log"; exit 1; }
(cd "$src" && R3P0_OUT="$out" R3P0_ACCOUNTS="$R3P0_ACCOUNTS" go test -count=1 -run '^TestR3P0DumpWorkbenchCommands$' ./internal/workbench/ >"$out/dump-wb.log" 2>&1) || { cat "$out/dump-wb.log"; exit 1; }
grep -q '^ok' "$out/dump-cage.log" && grep -q '^ok' "$out/dump-wb.log"
# A test that did not run writes nothing; every file must be there.
for f in account.sh diag.sh provision.sh support.sh native-input-probe.txt main-unbind.sh poll-main.sh; do test -s "$out/$f"; done
for tag in $R3P0_TAGS; do
  for f in desktop-start desktop-stop term term-nodesk poll main-bind; do test -s "$out/$f-$tag.sh"; done
done
git -C "$src" rev-parse HEAD > "$out/product-commit.txt"
git -C "$here" rev-parse HEAD > "$out/test-commit.txt" 2>/dev/null || echo unknown > "$out/test-commit.txt"
echo "prepared $(cat "$out/product-commit.txt")"
