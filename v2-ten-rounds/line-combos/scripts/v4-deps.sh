#!/bin/sh
set -u
M="$HOME/r3/v2-combo-mirror.git"
ROOT='<workspace>/OneDrive/<docs>/deepseek-harness/default-workspace/v2-ten-rounds/line-combos'
OUT="$ROOT/evidence/v4-deps.txt"
{
  echo "timestamp=$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
  for spec in "#3:09739122e45dcb4627e8aaadaea9d1713900e36c" "#4:570cb81fb78a592916637590a382af4b489fdd11" "#5:16597fe03a23c36cdbfa175d69306f00bf5f0b7f" "#14:66076e4dba966fe51f4b9baab1aad1dc094bc352" "#22:ba24d15f17d77fcd9d37ad05a3c1b3786666753d"; do
    n=${spec%%:*}; sha=${spec#*:}
    echo "=== $n $sha ==="
    git -C "$M" show -s --format='subject=%s%nparents=%P%nauthor_date=%ai' "$sha" 2>&1
    echo '-- stat --'
    git -C "$M" show --stat --format='' "$sha" | head -40
    echo '-- Windows rollback-relevant hunks --'
    git -C "$M" show --format='' "$sha" -- desktop/windows/UpdateInstaller.cs desktop/windows/UpdateRecovery.cs packaging/windows/installation-files.ps1 packaging/windows/Cage.nsi scripts/test-windows-update-flow.ps1 scripts/test-windows-installation-files.ps1 | grep -nE '^[+-].*(DisplayVersion|PreserveFiles|rollback|Rollback|receipt|Receipt|temp|Temp|ACL|SID|owner|Owner|restore|Restore)' | head -60
    echo
  done
  echo '--- dependency ancestry ---'
  git -C "$M" merge-base --is-ancestor 570cb81fb78a592916637590a382af4b489fdd11 16597fe03a23c36cdbfa175d69306f00bf5f0b7f && echo '#4 IS ancestor of #5 (do not apply #4 twice)'
  git -C "$M" merge-base --is-ancestor 09739122e45dcb4627e8aaadaea9d1713900e36c 16597fe03a23c36cdbfa175d69306f00bf5f0b7f && echo '#3 IS ancestor of #5'
  git -C "$M" merge-base --is-ancestor 16597fe03a23c36cdbfa175d69306f00bf5f0b7f ba24d15f17d77fcd9d37ad05a3c1b3786666753d && echo '#5 IS ancestor of #22 head'
  echo '--- #22 head vs #14 ---'
  git -C "$M" merge-base --is-ancestor 66076e4dba966fe51f4b9baab1aad1dc094bc352 ba24d15f17d77fcd9d37ad05a3c1b3786666753d && echo '#14 IS ancestor of #22 head'
  echo '--- DisplayVersion write/restore sites at #22 head ---'
  git -C "$M" grep -n 'DisplayVersion' ba24d15f17d77fcd9d37ad05a3c1b3786666753d -- packaging desktop scripts internal | head -80
} > "$OUT" 2>&1
cat "$OUT"
