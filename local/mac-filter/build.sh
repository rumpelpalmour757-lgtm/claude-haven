#!/bin/bash
# Developer machine only. No installation, privilege changes or certificate import.
set -euo pipefail
export PATH=/usr/bin:/bin:/usr/sbin:/sbin
export LC_ALL=C
cd "$(dirname "$0")"
umask 077
if [[ $(uname -s) != Darwin ]]; then printf '%s\n' '需要 macOS 和 Xcode。' >&2; exit 2; fi
[[ $# == 1 ]] || { echo '请选择 --compile-only、--sign 或 --notarize。' >&2; exit 2; }
# Inspect the embedded profile as well as each slice's actual signed rights.
# Never use the loose *.entitlements files as evidence of a finished build.
check_component_plist() {
    /usr/bin/python3 -I -B -c '
import plistlib, sys
mode, team, bundle, group, side = sys.argv[1:]
def require(ok):
    if not ok:
        raise SystemExit("Invalid " + side + " " + mode + ". Check the signing profile, target and permissions.")
try:
    data = plistlib.loads(sys.stdin.buffer.read())
except Exception:
    raise SystemExit("Could not decode " + side + " " + mode)
require(isinstance(data, dict))
extension = side == "data"
install = "com.apple.developer.system-extension.install"
sandbox = "com.apple.security.app-sandbox"
groups = "com.apple.security.application-groups"
net = "com.apple.developer.networking.networkextension"
filter_role = "content-filter-provider-systemextension"
identifier = "com.apple.application-identifier"
if mode == "profile":
    teams = data.get("TeamIdentifier")
    require(isinstance(teams, list) and team in teams)
    ent = data.get("Entitlements")
    require(isinstance(ent, dict) and ent.get(identifier) == team + "." + bundle)
    roles = ent.get(net)
    require(isinstance(roles, list) and filter_role in roles)
    if not extension:
        require(ent.get(install) is True)
    # A team-prefixed macOS group can be absent from the profile. When
    # explicitly constrained, cross-check the profile and the chosen group.
    if groups in ent:
        allowed = ent[groups]
        require(isinstance(allowed, list) and
                (group in allowed or team + ".*" in allowed or "*" in allowed))
elif mode == "signed":
    expected = {identifier: team + "." + bundle,
                "com.apple.developer.team-identifier": team,
                net: [filter_role], groups: [group],
                (sandbox if extension else install): True}
    # Reject unplanned permissions, extra groups and a swapped host role.
    require(data == expected and data.get(sandbox if extension else install) is True)
elif mode == "info":
    require(data.get("CFBundleIdentifier") == bundle and
            data.get("CFBundleShortVersionString") == "0.5.0" and
            data.get("CFBundleVersion") == "502" and
            data.get("CFBundlePackageType") == ("SYSX" if extension else "APPL") and
            data.get("CFBundleExecutable") == ("HavenData" if extension else "HavenFilter"))
    if extension:
        require(data.get("NetworkExtension") == {
            "NEMachServiceName": group + ".service",
            "NEProviderClasses": {"com.apple.networkextension.filter-data": "HavenData.FilterDataProvider"}})
else:
    raise SystemExit("Unexpected check type")
' "$1" "$TEAM_ID" "$2" "$group" "$3"
}

verify_signed_component() {
    local part=$1 id=$2 side=$3 exe=$4 arch metadata slices requirement
    requirement="identifier \"$id\" and anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and certificate leaf[subject.OU] = \"$TEAM_ID\""
    /usr/bin/codesign --verify --strict --all-architectures -R="$requirement" "$part"
    check_component_plist info "$id" "$side" < "$part/Contents/Info.plist"
    /usr/bin/security cms -D -i "$part/Contents/embedded.provisionprofile" |
        check_component_plist profile "$id" "$side"
    slices=$(xcrun lipo -archs "$part/Contents/MacOS/$exe")
    [[ "$slices" == "arm64 x86_64" || "$slices" == "x86_64 arm64" ]] || exit 1
    for arch in arm64 x86_64; do
        metadata=$(/usr/bin/codesign --display --arch "$arch" --verbose=4 "$part" 2>&1)
        grep -Fx "Identifier=$id" <<<"$metadata" >/dev/null
        grep -Fx "TeamIdentifier=$TEAM_ID" <<<"$metadata" >/dev/null
        grep -Eq '^CodeDirectory .*flags=0x[[:xdigit:]]+[(]([^)]*,)?runtime(,[^)]*)?[)]' <<<"$metadata"
        /usr/bin/codesign --display --arch "$arch" --entitlements - "$part" |
            check_component_plist signed "$id" "$side"
    done
}

if [[ $1 == --sign || $1 == --notarize ]]; then
    : "${TEAM_ID:?Apple Team ID required}"
    : "${PREFIX:?Explicit reverse-DNS publisher prefix required}"
    [[ "$TEAM_ID" =~ ^[A-Z0-9]{10}$ && "$PREFIX" =~ ^[a-zA-Z0-9-]+([.][a-zA-Z0-9-]+)+$ ]] || exit 2
    host="$PREFIX.havenlocal.filter"
    ext="$host.data"
    group="$TEAM_ID.$host"
    app="$PWD/build/HavenFilter.app"
    provider="$app/Contents/Library/SystemExtensions/$ext.systemextension"
fi

if [[ $1 == --notarize ]]; then
    # Explicit upload, using a previously configured keychain profile.
    : "${NOTARY_PROFILE:?Existing notarytool keychain profile name required}"
    [[ -d build && ! -L build && -d "$app" && ! -L "$app" && -d "$provider" ]] || exit 2
    links=$(/usr/bin/find "$app" -type l -print)
    [[ -z $links ]] || exit 2
    verify_signed_component "$provider" "$ext" data HavenData
    verify_signed_component "$app" "$host" app HavenFilter
    /usr/bin/codesign --verify --strict --deep --all-architectures "$app"
    tmp=$(/usr/bin/mktemp -d "$PWD/build/notary.XXXXXXXX")
    trap 'rm -f "$tmp/HavenFilter.zip" "$tmp/result.plist"; rmdir "$tmp"' EXIT
    /usr/bin/ditto -c -k --keepParent "$app" "$tmp/HavenFilter.zip"
    xcrun notarytool submit "$tmp/HavenFilter.zip" --keychain-profile "$NOTARY_PROFILE" --wait --output-format plist > "$tmp/result.plist"
    if [[ "$(/usr/libexec/PlistBuddy -c 'Print :status' "$tmp/result.plist")" != Accepted ]]; then
        echo "公证未通过。请在签名机上查看 notarytool history 和 log。" >&2
        exit 1
    fi
    xcrun stapler staple "$app"
    xcrun stapler validate "$app"
    verify_signed_component "$provider" "$ext" data HavenData
    verify_signed_component "$app" "$host" app HavenFilter
    /usr/bin/codesign --verify --strict --deep --all-architectures "$app"
    /usr/sbin/spctl --assess --type execute "$app"
    echo '本机公证与签名复核完成。尚未安装、激活或测试此扩展。'
    exit 0
fi
case "$1" in
  --compile-only) sign=no ;;
  --sign) sign=yes ;;
  *) echo '用法    bash build.sh --compile-only   或   --sign   或   --notarize' >&2; exit 2 ;;
esac
if [[ $1 == --sign ]]; then
    : "${SIGN_ID:?Developer ID Application identity required}"
    : "${HOST_PROFILE:?Developer ID host provisioning profile path required}"
    : "${EXT_PROFILE:?Developer ID extension provisioning profile path required}"
    for raw in "$HOST_PROFILE" "$EXT_PROFILE"; do
        [[ "$raw" == /* && -f "$raw" && ! -L "$raw" ]] || exit 2
    done
fi
if [[ -e build || -L build ]]; then echo '请先将上一次的 build 目录移到别处。' >&2; exit 2; fi
mkdir build
out="$PWD/build"
sdk=$(xcrun --sdk macosx --show-sdk-path)
for arch in arm64 x86_64; do
    target="$arch-apple-macos13.0"
    xcrun --sdk macosx clang -target "$target" -isysroot "$sdk" -Wall -Wextra -c Identity.c -o "$out/identity-$arch.o"
    args=(-parse-as-library -O -swift-version 5 -sdk "$sdk" -target "$target" -framework NetworkExtension)
    xcrun --sdk macosx swiftc "${args[@]}" -import-objc-header Identity.h -module-name HavenFilter \
        Host.swift Policy.swift "$out/identity-$arch.o" -framework AppKit -framework SystemExtensions -framework SystemConfiguration \
        -framework CryptoKit -o "$out/host-$arch"
    xcrun --sdk macosx swiftc "${args[@]}" -import-objc-header Audit.h -module-name HavenData \
        Provider.swift Policy.swift -lbsm -o "$out/provider-$arch"
done
xcrun lipo -create "$out/host-arm64" "$out/host-x86_64" -output "$out/HavenFilter"
xcrun lipo -create "$out/provider-arm64" "$out/provider-x86_64" -output "$out/HavenData"
if [[ $sign == no ]]; then echo '只编译，未签名或安装。'; exit 0; fi

mkdir -p "$app/Contents/MacOS" "$provider/Contents/MacOS"
cp "$out/HavenFilter" "$app/Contents/MacOS/HavenFilter"
cp "$out/HavenData" "$provider/Contents/MacOS/HavenData"

# Keep profile data out of logs. Check both application identifiers and the
# restricted entitlements before producing a distributable app.
profile() {
    local raw=$1 abi=$2 dest=$3 side=$4
    cp "$raw" "$dest/Contents/embedded.provisionprofile"
    /usr/bin/security cms -D -i "$dest/Contents/embedded.provisionprofile" |
        check_component_plist profile "$abi" "$side"
}
profile "$HOST_PROFILE" "$host" "$app" app
profile "$EXT_PROFILE" "$ext" "$provider" data
for side in app data; do
    if [[ $side == app ]]; then
        id="$host"; exe=HavenFilter; dest="$app"; kind=APPL
        entitlement='<key>com.apple.developer.system-extension.install</key><true/>'
        extra=''
    else
        id="$ext"; exe=HavenData; dest="$provider"; kind=SYSX
        entitlement='<key>com.apple.security.app-sandbox</key><true/>'
        extra="<key>NetworkExtension</key><dict>
        <key>NEMachServiceName</key><string>$group.service</string>
        <key>NEProviderClasses</key><dict>
        <key>com.apple.networkextension.filter-data</key><string>HavenData.FilterDataProvider</string>
        </dict></dict>"
    fi
    cat > "$dest/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>$id</string>
<key>CFBundleName</key><string>$exe</string>
<key>CFBundleDisplayName</key><string>$exe</string>
<key>CFBundleExecutable</key><string>$exe</string>
<key>CFBundlePackageType</key><string>$kind</string>
<key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
<key>CFBundleShortVersionString</key><string>0.5.0</string>
<key>CFBundleVersion</key><string>502</string>
<key>LSMinimumSystemVersion</key><string>13.0</string>
<key>NSHighResolutionCapable</key><true/>
<key>NSSystemExtensionUsageDescription</key><string>请求限制可明确归属于工作账户的新连接，启动后需分别验证两个账户。</string>
$extra
</dict></plist>
PLIST
    cat > "$out/$side.entitlements" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>com.apple.application-identifier</key><string>$TEAM_ID.$id</string>
<key>com.apple.developer.team-identifier</key><string>$TEAM_ID</string>
<key>com.apple.developer.networking.networkextension</key>
<array><string>content-filter-provider-systemextension</string></array>
<key>com.apple.security.application-groups</key><array><string>$group</string></array>
$entitlement
</dict></plist>
PLIST
    /usr/bin/plutil -lint "$dest/Contents/Info.plist" "$out/$side.entitlements"
done
# Inner extension first, signing host last. No ad-hoc signature or policy bypass.
for side in data app; do
    dest="$provider"; [[ $side == app ]] && dest="$app"
    /usr/bin/codesign --force --options runtime --timestamp --sign "$SIGN_ID" --entitlements "$out/$side.entitlements" "$dest"
done
# Make the signed bundle usable by a different login after administrative installation.
chmod -R go+rX "$app"
verify_signed_component "$provider" "$ext" data HavenData
verify_signed_component "$app" "$host" app HavenFilter
/usr/bin/codesign --verify --strict --deep --all-architectures "$app"
echo "已签名，尚未公证、安装或激活。输出为 $app"
