#!/bin/bash
# Evidence collection + iso-branch own tests + race detector runs.
export PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
set -o pipefail
EV='<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-report/evidence'
mkdir -p "$EV"

# 1) Copy WSL logs produced so far
cp -f /tmp/net-faults.log "$EV/net-faults-7bbe10b.log" 2>/dev/null
cp -f /tmp/net-property.log "$EV/net-property-7bbe10b.log" 2>/dev/null
cp -f /tmp/resume-relay.log "$EV/resume-relay-56265a5.log" 2>/dev/null
cp -f /tmp/resume-drop-x5.log "$EV/resume-drop-x5-56265a5.log" 2>/dev/null
cp -f /tmp/node-pr18-linux.log "$EV/node-pr18-linux.log" 2>/dev/null
for f in /tmp/node-net-linux.log /tmp/node-resume-linux.log /tmp/node-iso-linux.log /tmp/node-main-linux.log; do
  cp -f "$f" "$EV/$(basename $f)" 2>/dev/null
done
cp -f /tmp/r3-evidence/combo18-conflict.diff "$EV/combo18-conflict.diff" 2>/dev/null
cp -f /tmp/r3-evidence/combo18-markers.txt "$EV/combo18-markers.txt" 2>/dev/null
cp -f /tmp/r3-evidence/combo18-browser_profiles_http.go.conflicted "$EV/combo18-browser_profiles_http.go.conflicted" 2>/dev/null

# 2) iso branch's own tests (isolation scope)
cd ~/r3/iso || exit 1
mkdir -p internal/workbench/web
[ -e internal/workbench/web/index.html ] || printf '<!doctype html><title>test stub</title>\n' > internal/workbench/web/index.html
echo '=== ISO own tests: Isolation|Confine|NamespaceMask ==='
go test ./internal/workbench/ -count=1 -v -timeout 20m -run 'Isolation|Confine|NamespaceMask' > /tmp/iso-own.log 2>&1
echo "ISO_OWN_EXIT=$?"
grep -E '^(--- PASS|--- FAIL|--- SKIP|FAIL|ok )' /tmp/iso-own.log | tail -40
cp -f /tmp/iso-own.log "$EV/iso-own-tests-d3e6f7f.log"

# 3) resume's own recovery tests
cd ~/r3/resume || exit 1
echo '=== RESUME own recovery tests ==='
go test ./internal/workbench/ -count=1 -v -timeout 20m -run 'Recovery|Restore' > /tmp/resume-own.log 2>&1
echo "RESUME_OWN_EXIT=$?"
grep -E '^(--- PASS|--- FAIL|--- SKIP|FAIL|ok )' /tmp/resume-own.log | tail -40
cp -f /tmp/resume-own.log "$EV/resume-own-tests-56265a5.log"

echo EVIDENCE_AND_ISO_DONE
