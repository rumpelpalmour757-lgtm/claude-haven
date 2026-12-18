#!/bin/sh
set -eu
cd "$(dirname "$0")/product"
export CGO_ENABLED=0 GOTOOLCHAIN=local
mkdir -p ../obj
if [ -d vendor ]; then export GOFLAGS="-mod=vendor -buildvcs=false" GOPROXY=off; else go mod verify; fi
macflags=""
if [ -n "${HAVEN_TEAM:-}${HAVEN_MANAGER_ID:-}" ]; then
 python3 -I -B - <<'PYVAL'
import os,re,sys
if not (re.fullmatch(r'[0-9A-Z]{10}',os.environ.get('HAVEN_TEAM','')) and
        re.fullmatch(r'[a-zA-Z0-9-]+(?:[.][a-zA-Z0-9-]+)+[.]havenlocal[.]filter',os.environ.get('HAVEN_MANAGER_ID',''))):
    sys.exit("Expected both valid HAVEN_TEAM and HAVEN_MANAGER_ID")
PYVAL
 macflags="-X main.pinnedManagerTeam=$HAVEN_TEAM -X main.pinnedManagerID=$HAVEN_MANAGER_ID"
fi
go vet ./...
go test -count=1 -v ./... > ../tests.txt
cat ../tests.txt
for x in windows/amd64 darwin/arm64 windows/arm64 darwin/amd64; do
 export GOOS=${x%/*} GOARCH=${x#*/}
 echo "Building $x"
 go vet ./...
 if [ "$GOOS" = windows ]; then
   go build -trimpath -buildvcs=false -ldflags "-s -w -buildid=" -o ../obj/Guard-$GOARCH.exe ./cmd/HavenGuard
   go test -c -trimpath -o ../obj/test-wfp-$GOARCH.exe ./internal/userblock
   go test -c -trimpath -o ../obj/test-guard-$GOARCH.exe ./cmd/HavenGuard
   go test -c -trimpath -o ../obj/test-record-$GOARCH.exe ./internal/lockplan
 fi
 flags="-s -w -buildid="
 if [ "$GOOS" = darwin ]; then flags="$flags $macflags"; fi
 go build -trimpath -buildvcs=false -ldflags "$flags" -o ../obj/Haven-$GOOS-$GOARCH .
 go test -c -trimpath -o ../obj/check-$GOOS-$GOARCH .
done
