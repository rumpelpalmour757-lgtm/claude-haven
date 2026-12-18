#!/bin/bash
set -e
ROOT="$1"
B="$ROOT/cases/sources"
mkdir -p "$B"/{W25,W32}/{internal/managedproxy,scripts}
cd ~/r3/base
for tag in W25 W32; do
  sha=$(python3 -c "import json,sys; print(json.load(open(sys.argv[1]))['fixed_versions'][sys.argv[2]])" "$ROOT/versions.json" "$tag")
  git show "$sha:internal/managedproxy/protocol_core_test.go" > "$B/$tag/internal/managedproxy/protocol_core_test.go"
  git show "$sha:scripts/test-proxy-core.mjs" > "$B/$tag/scripts/test-proxy-core.mjs"
done
sha256sum "$B"/W25/internal/managedproxy/protocol_core_test.go "$B"/W32/internal/managedproxy/protocol_core_test.go "$B"/W25/scripts/test-proxy-core.mjs "$B"/W32/scripts/test-proxy-core.mjs > "$ROOT/evidence/round1/protocol-source-hashes.txt"
echo SOURCES_DONE
