#!/usr/bin/env bash
# This check runs in an ephemeral stock Debian 13 container. It never
# starts Claude, enrolls a user, or publishes any vendor binaries.
set -eu -o pipefail
test -f /.dockerenv && test "$(dpkg --print-architecture)" = amd64
. /etc/os-release
test "$ID:$VERSION_ID" = debian:13
export DEBIAN_FRONTEND=noninteractive
apt-get -qq update
apt-get -qq install --no-install-recommends -y ca-certificates curl gnupg >/dev/null
origin=https://downloads.claude.ai/claude-desktop
pin=31DDDE24DDFAB679F42D7BD2BAA929FF1A7ECACE
grep -Fq "$pin" /installer
grep -Fq "$origin/key.asc" /installer
grep -Fq "$origin/apt/stable stable main" /installer
key=/usr/share/keyrings/haven-check.asc
curl --proto '=https' --proto-redir '=https' -fsSL --retry 2 --max-time 45 "$origin/key.asc" -o "$key"
actual=$(gpg --batch --show-keys --with-colons "$key" | awk -F: '$1=="fpr" && !seen {print $10;seen=1}')
test "$actual" = "$pin"
echo "Verified Claude Desktop package signing key"
printf 'deb [arch=amd64 signed-by=%s] %s/apt/stable stable main\n' "$key" "$origin" > /etc/apt/sources.list.d/haven-check.list
apt-get -o APT::Update::Error-Mode=any update
deps=$(sed -n 's/^cage_desktop_apt install -y --no-install-recommends ca-certificates /ca-certificates /p' /installer)
test -n "$deps"
read -ra packages <<< "$deps"
for p in "${packages[@]}"; do [[ "$p" =~ ^[a-z0-9][a-z0-9.+-]*$ ]]; done
apt-get --simulate --no-install-recommends install "${packages[@]}" claude-desktop > /tmp/plan
grep '^Inst claude-desktop ' /tmp/plan
cd /tmp
apt-get download claude-desktop:amd64
test "$(dpkg-deb -f ./claude-desktop_*.deb Package)" = claude-desktop
test "$(dpkg-deb -f ./claude-desktop_*.deb Architecture)" = amd64
echo "Verified amd64 package download and simulated dependencies"
