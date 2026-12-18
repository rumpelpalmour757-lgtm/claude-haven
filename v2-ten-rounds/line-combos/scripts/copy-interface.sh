#!/bin/sh
set -eu
ROOT='<home>/v2-ten-rounds/line-combos'
OUT="$ROOT/evidence/interface/copies"
mkdir -p "$OUT"
W="$HOME/r3/v2-combo-work/p18"
for f in internal/cage/browser-downloads.mjs internal/cage/save-download.py internal/cage/browser-agent.mjs internal/cage/browser-profiles.mjs internal/workbench/browser_profiles_http.go ui/src/file-transfer.mjs; do
  [ -f "$W/$f" ] && cp "$W/$f" "$OUT/p18-$(basename "$f")"
done
{
  echo '--- exported functions in browser-downloads.mjs ---'
  grep -nE '^(export|function|const [A-Za-z0-9_]+ = \(|async function|  [A-Za-z0-9_]+\()' "$W/internal/cage/browser-downloads.mjs" | head -120
  echo '--- save-download.py argv/schema ---'
  grep -nE 'argv|sys.argv|argparse|json|id|profile|task|source|cancel|error|receipt' "$W/internal/cage/save-download.py" | head -160
  echo '--- call sites of save-download.py / browser-downloads ---'
  grep -RIn --exclude-dir=.git -E 'save-download\.py|browser-downloads|recordDownload|saveDownload|downloadId' "$W/internal" "$W/ui" 2>/dev/null | head -160
} > "$ROOT/evidence/interface/signatures.txt" 2>&1
echo "written"
