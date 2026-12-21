#!/bin/sh
set -eu
cd "$(dirname "$0")"
export GOTOOLCHAIN=local GOPROXY=off GOFLAGS="-mod=vendor -buildvcs=false" PYTHONDONTWRITEBYTECODE=1
unset GOARCH GOOS
mkdir -p obj
test -d product/vendor
go version
python3 --version
(cd product && CGO_ENABLED=1 go test -race -count=1 ./...) >race.log 2>&1 || { cat race.log; exit 1; }
cat race.log
sh rebuild.sh
python3 universal.py
(cd product && go test -tags havenfixture -c -o ../obj/fixture .)
python3 console_smoke.py
python3 -I -B lab_echo.py --self-test
python3 -B check_acceptance.py
python3 -I -B native-check/evidence.py --self-test
python3 -I -B test_evidence.py
(cd mac-filter && bash -n build.sh && python3 -B test-bundle.py && cc -std=c17 -Wall -Wextra -Werror test-policy.c -o ../obj/filter-matrix && ../obj/filter-matrix)
echo "PASS verification suite (Linux, no native execution)"
