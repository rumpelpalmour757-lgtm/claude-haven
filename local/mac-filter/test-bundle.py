"""Static checks on signing template structure. No keys, profiles or native tools."""
from pathlib import Path
import re
import sys
import subprocess
import plistlib
from string import Template

script = Path(__file__).with_name("build.sh").read_text()
info, rights = re.findall(r"<<PLIST\n(.*?)\nPLIST",script,re.S)
team = "AB12CD34EF"
host = "com.example.havenlocal.filter"
group = team + "." + host
parser = script.split("/usr/bin/python3 -I -B -c '",1)[1].split("\n' \"$1\"",1)[0]
tested = 0

def check(kind, document, expect=True):
    global tested
    raw = plistlib.dumps(document)
    result = subprocess.run([sys.executable,"-I","-B","-c",parser,kind,team,name,group,
                             "data" if ext else "app"],input=raw,capture_output=True,timeout=6)
    assert result.returncode == (0 if expect else 1), (kind,result.returncode)
    if not expect:
        assert b"Invalid " in result.stderr, (kind, result.stderr[:100])
    tested += 1

for ext in [False,True]:
    name = host + ".data" if ext else host
    ent = re.findall("entitlement='([^']+)'",script)[int(ext)]
    extra = re.search('extra="([^"]+)"',script).group(1) if ext else ""
    values = dict(TEAM_ID=team,id=name,group=group,entitlement=ent,
                  kind="SYSX" if ext else "APPL",exe="HavenData" if ext else "HavenFilter",
                  extra=Template(extra).substitute(group=group))
    i,p = [plistlib.loads(Template(x).substitute(values).encode()) for x in (info,rights)]
    assert p["com.apple.application-identifier"] == team + "." + i["CFBundleIdentifier"]
    assert p["com.apple.security.application-groups"] == [group]
    assert p["com.apple.developer.networking.networkextension"] == ["content-filter-provider-systemextension"]
    assert i["CFBundleVersion"]=="502" and i["CFBundleShortVersionString"]=="0.5.0"
    assert i["NSSystemExtensionUsageDescription"] and i["LSMinimumSystemVersion"]=="13.0"
    if ext:
        ne=i["NetworkExtension"]
        assert ne["NEMachServiceName"].startswith(group+".")
        assert ne["NEProviderClasses"]["com.apple.networkextension.filter-data"]=="HavenData.FilterDataProvider"
        assert "com.apple.developer.system-extension.install" not in p
    else:
        assert p["com.apple.developer.system-extension.install"] is True
    # Run the exact parser used on the signing machine against synthetic
    # metadata only. These tests do not validate a certificate or actual app.
    group_key="com.apple.security.application-groups"
    check("info",i)
    check("info",{**i,"CFBundleVersion":"400"},False)
    check("info",{**i,"CFBundleVersion":"500"},False)
    check("info",{**i,"CFBundleVersion":"501"},False)
    check("info",{**i,"CFBundleIdentifier":"org.example.unrelated"},False)
    check("signed",p)
    check("signed",{**p,group_key:[group,group+".extra"]},False)
    check("signed",{**p,"com.apple.security.get-task-allow":True},False)
    check("signed",{**p,"com.apple.developer.team-identifier":"Z012345678"},False)
    role="com.apple.security.app-sandbox" if ext else "com.apple.developer.system-extension.install"
    check("signed",{**p,role:False},False)
    profile={"TeamIdentifier":[team],"Entitlements":p}
    check("profile",profile)
    check("profile",{**profile,"Entitlements":{k:v for k,v in p.items() if k!=group_key}})
    check("profile",{**profile,"Entitlements":{**p,group_key:["another.team"]}},False)
    check("profile",{**profile,"TeamIdentifier":["Z012345678"]},False)
    check("profile",{**profile,"Entitlements":{**p,"com.apple.developer.networking.networkextension":[]}},False)

print(f"PASS: host and extension plist / entitlement templates, {tested} synthetic signing checks")

# Source invariants only, not Swift execution or OS privilege tests.
def read(name):
    return Path(__file__).with_name(name).read_text(encoding="utf-8")

swift,policy,provider = (read(x+".swift") for x in ("Host","Policy","Provider"))
identity, decision = read("Identity.c"), read("Decision.h")
assert "AuthorizationCopyRights" not in identity and "havenAuthorize" not in swift
assert "havenAdminSession()" in identity and "havenAdminPair" in identity
assert "Haven-Sample.txt" in identity and "memcmp(data,sample" in identity
assert "O_NOFOLLOW" in identity and "st.st_nlink==1" in identity
assert "MNT_LOCAL" in identity and "present == 0" in identity
assert "fstatx_np(fd,&after,sec)" in identity
assert "filesec_query_property(sec,FILESEC_ACL" in identity
assert identity.count("privateObject(")==4 and "S_IFREG,0600" in identity
assert "if !self.admin" in swift and "admin == havenAdminSession()" in swift
assert "GeneratedUID" in swift and "haven.uid.v2" in policy
assert 'workUUID' in policy and 'ownerUUID' in policy and "workUUID != ownerUUID" in policy
assert "mbr_uid_to_uuid(uid,actual)" in decision
assert "havenSameRecord(registered,actual,member,administrator)" in decision and "mbr_check_membership(actual,admins," in decision
assert "c.filterPackets = false" in swift and "c.filterSockets = true" in swift
assert "self.probeTarget" in swift and "self.canWrite()" in swift
assert "haven.uid.v1" in policy and "f.count == 3" in policy and "c.filterSockets, !c.filterPackets" in policy
recovery = swift.split("private var removal:",1)[1].split("private func submit(",1)[0]
assert "havenAdminSession()" in recovery and "self.approved(" in recovery
assert "self.removal == before" in recovery and "self.authorized" in recovery
assert "probeTarget" not in recovery and "case .missing = r.scope" in recovery
assert recovery.index("self.approved(") < recovery.index("removeFromPreferences")
for path in ("loadFromPreferences","saveToPreferences","removeFromPreferences"):
    before,after=swift.split("manager."+path,1)
    assert "seconds:15" in before[-110:]
    assert "guard self.consume(token)" in after[:200]
assert "seconds:120" in swift and "seconds:10" in swift
assert "pending === request" in swift and "stopWaiting" in swift and "self.stage == token" in swift
assert "SCDynamicStoreCopyConsoleUser" in swift and "-framework SystemConfiguration" in script
assert swift.count("onConsole()")==3 and "onConsole" not in recovery
assert "NSWorkspace.sessionDidResignActiveNotification" in swift and "NSWorkspace.didWakeNotification" in swift
assert "epoch == sessionEpoch" in swift and "ContinuousClock().now < continuousDeadline" in swift
assert "changed = changed || writing" in swift and "if changed { uncertainWrite = true }" in swift.split("private func problem",1)[1].split("@objc private func abandon",1)[0]
assert "if current == .activate { submit(.verifyActivation) }" in swift
registration = swift.split("foundProperties properties:",1)[1].split("didFinishWithResult result:",1)[0]
assert registration.index("take(request)") < registration.index("havenRegistrationReady") < registration.index("writeFilter()")
assert swift.count("writeFilter()")==2 and "verifyActivation" not in recovery
assert "waitUntilExit" not in swift and "readDataToEndOfFile" not in swift
assert "exited.wait(timeout:" in swift and "c.terminate()" in swift
assert "DispatchQueue.global(" in swift and "uncertainWrite = true" in swift
assert "扩展身份自检未独立核实" in swift and "实际流量未验证" in swift
startup=provider.split("override func startFilter",1)[1].split("private func origin",1)[0]
flow=provider.split("override func handleNewFlow",1)[1]
assert startup.index("fresh(p,until:") < startup.index("apply(settings)") < startup.index("completionHandler(nil)")
assert "current == p" in startup and "error" in startup
assert flow.index("guard havenDeny(")<flow.index("guard fresh(")<flow.index("return .drop()")
assert "result.wait(deadline) && current == p && ContinuousClock().now < expiry" in provider
assert "self.manager.isEnabled == wasEnabled" in swift
assert "slots.wait(timeout:deadline)" in provider and "let first = !warned" in provider
assert "category:\"FilterHealth\"" in provider and not any("\\(" in line for line in provider.splitlines() if "health." in line)
assert all(x not in provider for x in ("UserDefaults","FileManager","sourceAppIdentifier","remoteEndpoint"))
notary = script.split("if [[ $1 == --notarize ]]; then",1)[1].split('case "$1" in',1)[0]
assert "notarytool submit" in notary and "--keychain-profile" in notary and "--password" not in script
assert notary.index("codesign --verify") < notary.index("notarytool submit") < notary.index("stapler staple")
assert notary.index("Accepted") < notary.index("stapler staple") < notary.index("stapler validate")
assert "spctl --assess" in notary and "stapler" not in script.split('case "$1" in',1)[1]
assert "PREFIX:?" in script and "PREFIX:-" not in script
assert "--entitlements -" in script and '--arch "$arch"' in script
assert script.count('verify_signed_component "$app"') == script.count('verify_signed_component "$provider"') == 3
print("PASS: static identity, ACL, health, recovery, timeout, and notarization checks")
