#!/bin/sh
set -eu
ROOT='<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-combos'
OUT="$ROOT/evidence/v4"
mkdir -p "$OUT"
W="$HOME/r3/v2-combo-work/g22"
for f in scripts/test-windows-update-flow.ps1 scripts/test-windows-installation-files.ps1 scripts/windows-common.ps1 desktop/windows/UpdateInstaller.cs desktop/windows/UpdateRecovery.cs packaging/windows/installation-files.ps1 packaging/windows/Cage.nsi desktop/windows.tests/Program.cs; do
  cp "$W/$f" "$OUT/g22-$(echo "$f" | tr '/' '_')"
done
sha256sum "$OUT"/g22-* > "$OUT/source-sha256.tsv"
echo written
