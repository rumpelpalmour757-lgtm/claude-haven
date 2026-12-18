#!/bin/sh
set -eu
W="$HOME/r3/v2-combo-work/p18"
ROOT='<home>/v2-ten-rounds/line-combos'
mkdir -p "$ROOT/evidence/config"
{
  echo '--- top level ---'
  ls -la "$W"
  echo '--- package scripts ---'
  python3 - "$W/package.json" <<'PY'
import json,sys
p=sys.argv[1]
try:
    d=json.load(open(p))
    print(json.dumps(d.get('scripts',{}),indent=2,ensure_ascii=False))
except Exception as e:
    print('ERR',e)
PY
  echo '--- test-like files ---'
  find "$W" -maxdepth 4 -type f \( -name '*.test.mjs' -o -name '*_test.go' -o -name 'test-*.mjs' -o -name '*test*.sh' \) | sed "s|$W/||" | head -160
  echo '--- make targets ---'
  grep -E '^[a-zA-Z0-9_-]+:' "$W/Makefile" 2>/dev/null | head -60 || true
} > "$ROOT/evidence/config/p18-layout.txt" 2>&1
for f in package.json go.mod Makefile README.md; do
  [ -f "$W/$f" ] && cp "$W/$f" "$ROOT/evidence/config/p18-$f"
done
echo "written $ROOT/evidence/config"
