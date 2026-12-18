#!/bin/sh
set -u
M="$HOME/r3/v2-combo-mirror.git"
ROOT='<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-combos'
E="$ROOT/evidence/v4"
mkdir -p "$E"
BASE=8c552b1a10fd3d20bd894a5322255b8cd3133def
S3=09739122e45dcb4627e8aaadaea9d1713900e36c
S4=570cb81fb78a592916637590a382af4b489fdd11
S5=16597fe03a23c36cdbfa175d69306f00bf5f0b7f
S14=66076e4dba966fe51f4b9baab1aad1dc094bc352
G22=ba24d15f17d77fcd9d37ad05a3c1b3786666753d
{
  echo "timestamp=$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
  echo "base=$BASE"
  for spec in "22x3:$G22,$S3" "22x4:$G22,$S4" "22x5:$G22,$S5" "22x14:$G22,$S14" "5x14:$S5,$S14"; do
    name=${spec%%:*}; pair=${spec#*:}
    a=${pair%%,*}; b=${pair#*,}
    echo "=== $name ==="
    echo "--- diff stats vs base (target files) ---"
    for s in "$a" "$b"; do
      echo "commit=$s"
      git -C "$M" diff --stat "$BASE" "$s" -- desktop/windows/UpdateInstaller.cs desktop/windows/UpdateRecovery.cs packaging/windows/installation-files.ps1 scripts/test-windows-update-flow.ps1 packaging/windows/Cage.nsi
    done
    echo '--- merge-tree ---'
    git -C "$M" merge-tree --write-tree --merge-base="$BASE" "$a" "$b" 2>&1 | grep -E '^(CONFLICT|100644 .* 3\t|Auto-merging)' | head -60
    echo '--- UpdateInstaller.cs conflict hunks ---'
    git -C "$M" merge-tree --write-tree --merge-base="$BASE" "$a" "$b" 2>&1 | awk '/^CONFLICT.*UpdateInstaller/{flag=1;next} /^CONFLICT/{flag=0} flag' | head -40
    echo
  done
  echo '=== PreserveFiles signature and callers at each commit ==='
  for s in "$S3" "$S4" "$S5" "$S14" "$G22"; do
    echo "-- $s --"
    git -C "$M" grep -n 'PreserveFiles' "$s" -- desktop/windows/UpdateInstaller.cs | head -20
    git -C "$M" grep -n 'CreatePrivateDirectory\|New-InstallAcl\|Compiler-TemporaryFolder\|GetTempPath' "$s" -- desktop/windows/UpdateInstaller.cs packaging/windows/installation-files.ps1 | head -30
    echo "DisplayVersion write sites:"
    git -C "$M" grep -n 'DisplayVersion' "$s" -- packaging/windows desktop/windows scripts | head -20
    echo
  done
} > "$E/v4-combos-static.txt" 2>&1
wc -l "$E/v4-combos-static.txt"
