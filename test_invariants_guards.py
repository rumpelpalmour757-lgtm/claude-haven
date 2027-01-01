"""Guard invariants: watcher, kill switch, LAN DNS guard, probes and offline pages.

Random cases run in batches inside one PowerShell or Node process, against stubs: no firewall, no
network, writes only in a temp folder. HAVEN_TEST_SEED replays another search, HAVEN_TEST_SCALE
multiplies the number of cases. A failure prints the seed and a shrunk case. KnownCounterexamples keeps the
smallest regressions alongside their controls.
"""
from copy import deepcopy
from datetime import datetime, timedelta, timezone
from ipaddress import IPv6Address, ip_address, ip_network
from itertools import product as product_of
import json
import os
from pathlib import Path
import random
import re
import shutil
import subprocess
import tempfile
import time
import unittest

import build_kill_switch
import build_lan_dns_guard
import build_routing
from test_tunnel_guard_watcher import BASE_MOCKS


ROOT = Path(__file__).resolve().parent
SEED = int(os.environ.get("HAVEN_TEST_SEED", "1729"), 0)
SCALE = int(os.environ.get("HAVEN_TEST_SCALE", "1"))
SHELL = shutil.which("powershell.exe" if os.name == "nt" else "pwsh")
NODE = shutil.which("node")
PLATFORM_GATE = "[Environment]::OSVersion.Platform -ne [PlatformID]::Win32NT"


def run_powershell(body, data, files=()):
    """Run one driver. It reads $In (the JSON input) and fills $Out with one result per case."""
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        for name, text in files:
            (root / name).write_text(text, encoding="utf-8-sig")
        (root / "in.json").write_text(json.dumps(data), encoding="utf-8")
        (root / "driver.ps1").write_text(r"""
$ErrorActionPreference = 'Stop'
$In = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'in.json')) | ConvertFrom-Json
$Out = New-Object 'System.Collections.Generic.List[object]'
$env:LOCALAPPDATA = $PSScriptRoot
""" + body + r"""
[IO.File]::WriteAllText((Join-Path $PSScriptRoot 'out.json'), (ConvertTo-Json -InputObject $Out.ToArray() -Depth 9 -Compress))
""", encoding="utf-8-sig")
        run = subprocess.run(
            [SHELL, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", str(root / "driver.ps1")],
            cwd=root, capture_output=True, timeout=300, env=dict(os.environ, WATCH_FIXTURE_ROOT=root.name, TZ="Asia/Shanghai", DOTNET_TieredPGO="0"))
        out = root / "out.json"
        if run.returncode or not out.exists():
            raise AssertionError(f"driver failed: {run.stderr.decode('utf-8', 'replace')[-3000:]}")
        return json.loads(out.read_text(encoding="utf-8"))


# Another operation (a second console, an uninstall) holds the lock of a rule group.
HOLD_LOCK = r"""
function Lock-Elsewhere([string[]]$Names, [int]$HoldMs = -1) {
    $ready = [Threading.ManualResetEvent]::new($false); $free = [Threading.ManualResetEvent]::new($false)
    $shell = [PowerShell]::Create().AddScript({
        param($Names, $Ready, $Free, $HoldMs)
        $held = @(foreach ($n in $Names) { $m = [Threading.Mutex]::new($false, $n); [void]$m.WaitOne(); $m })
        [void]$Ready.Set(); [void]$Free.WaitOne($HoldMs)
        foreach ($m in $held) { $m.ReleaseMutex(); $m.Dispose() }
    }).AddArgument($Names).AddArgument($ready).AddArgument($free).AddArgument($HoldMs)
    $run = $shell.BeginInvoke()
    if (-not $ready.WaitOne(10000)) { throw 'the lock could not be taken' }
    @{ Shell = $shell; Run = $run; Free = $free }
}
function Unlock-Elsewhere($Lock) { [void]$Lock.Free.Set(); [void]$Lock.Shell.EndInvoke($Lock.Run); $Lock.Shell.Dispose() }
"""


def product(name, *replacements):
    """Product script text with only the platform gate and the named seams replaced."""
    text = (ROOT / name).read_text(encoding="utf-8-sig")
    for old, new in ((PLATFORM_GATE, "$false"), *replacements):
        assert text.count(old) == 1, (name, old)
        text = text.replace(old, new)
    return text


def first_bad(run, judge, cases):
    for case, result in zip(cases, run(cases)):
        problem = judge(case, result)
        if problem:
            return case, problem
    return None


def assert_holds(test, run, judge, cases, smaller=None):
    """Judge every case. On a failure, shrink it for half a minute: try all one-step reductions as one batch."""
    found = first_bad(run, judge, cases)
    if not found:
        return
    until = time.monotonic() + 30
    while time.monotonic() < until:
        better = first_bad(run, judge, list(smaller(found[0]))) if smaller else None
        if not better:
            break
        found = better
    test.fail(f"seed={SEED}: {found[1]}\nminimal case: {json.dumps(found[0], ensure_ascii=False)}")


# --- Watcher ------------------------------------------------------------------------------------

WATCH_WORLD = r"""
$script:case = $global:Case
$script:step = 0
$script:now = $script:case.checks[0]
$script:start = $script:simNow
$script:simElapsed = 0.0
function Get-WatcherElapsedSeconds { $script:simElapsed }
$script:calls = @()
$script:extraNic = $false
$script:probed = $false
$script:lock = $null
function Set-PrivateFileAcl {
    param($FilePath, $OperatorSid)
    if ($FilePath -like '*.tmp' -and $script:now.fail -eq 'record') { throw 'simulated temporary disk error' }
}
function Get-Label($Rule) {
    # A rule of ours whose description was edited is no longer ours.
    if ($Rule.Name -like '*Foreign*' -or $Rule.Description -in $LanDnsOwner, $KillSwitchOwner) { $Rule.Name } else { "$($Rule.Name)-Foreign" }
}
function Save-Step {
    if ($script:lock) { Unlock-Elsewhere $script:lock; $script:lock = $null }
    $record = Read-KillSwitchSuspensionRecord (Join-Path $LogDirectory 'CPPEK-TunnelGuard-KillSwitchSuspended.json')
    $global:Trace.Add([ordered]@{
        now = ($script:simNow - $script:start).TotalSeconds
        elapsed = $script:simElapsed
        probed = $script:probed
        on = @($script:fwRules.Values | Where-Object { $_.Enabled -eq 'True' } | ForEach-Object { Get-Label $_ } | Sort-Object)
        calls = $script:calls
        record = $null -ne $record
        recordLive = $null -ne $record -and -not $record.Stale
    })
    $script:calls = @()
    $script:probed = $false
}
function Invoke-ByHand {
    param([string]$Event)
    $verb, $arg = $Event -split ':'
    $group = if ($arg -eq 'L') { $LanDnsGroup } else { $KillSwitchGroup }
    $names = @($script:fwRules.Keys | Where-Object { $_ -like "$group-*" -and (Get-Label $script:fwRules[$_]) -notlike '*Foreign*' } | Sort-Object)
    $record = Join-Path $LogDirectory 'CPPEK-TunnelGuard-KillSwitchSuspended.json'
    switch ($verb) {
        # What Manage-*.ps1 does: mark first, then the rules, then the watcher's record.
        'suspend' { [void]$script:ReleaseMarks[$group].Set(); foreach ($n in $names) { $script:fwRules[$n].Enabled = 'False' }; if ($arg -eq 'K') { Remove-Item $record -ErrorAction SilentlyContinue } }
        'resume'  { [void]$script:ReleaseMarks[$group].Reset(); foreach ($n in $names) { $script:fwRules[$n].Enabled = 'True' }; if ($arg -eq 'K') { Remove-Item $record -ErrorAction SilentlyContinue } }
        'off'     { foreach ($n in $names) { $script:fwRules[$n].Enabled = 'False' } }
        'on'      { foreach ($n in $names) { $script:fwRules[$n].Enabled = 'True' } }
        'oneoff'  { if ($names.Count) { $script:fwRules[$names[0]].Enabled = 'False' } }
        'lose'    { if ($names.Count) { $script:fwRules.Remove($names[0]) } }
        'delete'  { foreach ($n in $names) { $script:fwRules.Remove($n) } }
        'foreign' { Add-MockRule "$group-Foreign" $group 'Edited by hand' 'True' }
        'edit'    { if ($names.Count) { $script:fwRules[$names[0]].Description = 'Edited by hand' } }
        'unforeign' { foreach ($n in @($script:fwRules.Keys | Where-Object { $_ -like "$group-*" -and (Get-Label $script:fwRules[$_]) -like '*Foreign*' })) { $script:fwRules.Remove($n) } }
        'lock'    { $script:lock = Lock-Elsewhere (Get-GroupMutexName $LanDnsGroup), (Get-GroupMutexName $KillSwitchGroup) }
        'nic'     { $script:extraNic = -not $script:extraNic }
        'pause'   { [IO.File]::WriteAllText($PauseFilePath, '{"expiresAt":"' + $script:simNow.AddSeconds([int]$arg).ToString('o') + '"}') }
        'badpause' { [IO.File]::WriteAllText($PauseFilePath, '{"expiresAt":"soon"}') }
        default   { throw "unknown event $Event" }
    }
}
function Start-Step {
    $script:now = $script:case.checks[$script:step]
    foreach ($e in @($script:now.hand)) { if ($e) { Invoke-ByHand $e } }
}
function Wait-WatcherStop {
    param([int]$Seconds)
    Save-Step
    $script:step += 1
    if ($script:step -ge $script:case.checks.Count) {
        $script:now = [pscustomobject]@{ net = $script:now.net; tun = $script:now.tun; probe = $script:now.probe; fail = '' }
        return $true
    }
    $extra = [int]$script:case.checks[$script:step].extra
    $script:simElapsed += $Seconds + [Math]::Max(0, $extra)
    $script:simNow = $script:simNow.AddSeconds($Seconds + $extra + $script:case.checks[$script:step].wall)
    Start-Step
    $false
}
function Invoke-PortalHttpProbe { param([string]$Url) $script:probed = $true; [string]$script:now.probe }
function Invoke-WlanInterfaceQuery { '    State   : connected'; "    SSID    : $($script:now.net)" }
function Get-NetAdapter {
    param([switch]$IncludeHidden)
    if ($script:now.fail -eq 'adapter') { throw 'simulated' }
    [pscustomobject]@{ Name = 'Wi-Fi'; Status = 'Up'; HardwareInterface = $true; InterfaceIndex = 12; InterfaceDescription = 'Wireless' }
    if ($script:extraNic) { [pscustomobject]@{ Name = 'USB LAN'; Status = 'Up'; HardwareInterface = $true; InterfaceIndex = 13; InterfaceDescription = 'USB' } }
    foreach ($i in @(switch ($script:now.tun) { 'none' {} 'both' { 77; 78 } 'second' { 78 } default { 77 } })) {
        [pscustomobject]@{ Name = "xray_tun$i"; Status = 'Up'; HardwareInterface = $false; InterfaceIndex = $i; InterfaceDescription = 'Wintun' }
    }
}
function Get-NetRoute {
    param($PolicyStore)
    if ($script:now.fail -eq 'route') { throw 'simulated' }
    if ($script:now.net -ne 'none') {
        [pscustomobject]@{ InterfaceIndex = 12; InterfaceAlias = 'Wi-Fi'; DestinationPrefix = '0.0.0.0/0'; NextHop = "gw-$($script:now.net)"; State = 'Alive' }
    }
    foreach ($i in @(switch ($script:now.tun) { 'none' {} 'both' { 77; 78 } 'second' { 78 } default { 77 } })) {
        $prefix = if ($script:now.tun -eq 'half') { '0.0.0.0/1' } else { '0.0.0.0/0' }
        [pscustomobject]@{ InterfaceIndex = $i; InterfaceAlias = "xray_tun$i"; DestinationPrefix = $prefix; NextHop = '0.0.0.0'; State = 'Alive' }
    }
}
function Get-NetIPAddress {
    param($InterfaceIndex, $AddressFamily)
    if ($script:now.fail -eq 'ip') { throw 'WBEM_E_CALL_CANCELLED' }
    if ($AddressFamily -eq 'IPv4') { [pscustomobject]@{ IPAddress = '192.168.42.99'; AddressState = 'Preferred'; InterfaceIndex = 12; InterfaceAlias = 'Wi-Fi' } }
}
function Get-NetIPInterface { foreach ($n in 'Wi-Fi', 'USB LAN', 'xray_tun77', 'xray_tun78') { [pscustomobject]@{ InterfaceAlias = $n } } }
function Get-NetFirewallInterfaceFilter { process { if ($script:now.fail -eq 'filter') { throw 'simulated' }; [pscustomobject]@{ InterfaceAlias = 'Wi-Fi' } } }
function Get-NetFirewallRule { param($PolicyStore) if ($script:now.fail -eq 'rules') { throw 'simulated' }; foreach ($r in $script:fwRules.Values) { $r.PSObject.Copy() } }
function Enable-NetFirewallRule { param($PolicyStore, $Name) foreach ($n in @($Name)) { $script:fwRules[$n].Enabled = 'True'; $script:calls += "on $(Get-Label $script:fwRules[$n])" } }
function Disable-NetFirewallRule { param($PolicyStore, $Name) foreach ($n in @($Name)) { $script:fwRules[$n].Enabled = 'False'; $script:calls += "off $(Get-Label $script:fwRules[$n])" } }
foreach ($pair in @(@($LanDnsGroup, $script:case.lan), @($KillSwitchGroup, $script:case.kill))) {
    foreach ($n in @($script:fwRules.Keys | Where-Object { $_ -like "$($pair[0])-*" })) {
        if ($pair[1] -eq 'absent') { $script:fwRules.Remove($n) } else { $script:fwRules[$n].Enabled = [string]($pair[1] -eq 'on') }
    }
}
Start-Step
"""
WATCH_DRIVER = r"""
[Console]::SetError([IO.TextWriter]::Null)
foreach ($case in $In.cases) {
    $global:Case = $case
    $global:Trace = New-Object 'System.Collections.Generic.List[object]'
    $dir = Join-Path $PSScriptRoot ('c' + $Out.Count)
    [void][IO.Directory]::CreateDirectory($dir)
    $p = @{ Action = 'Watch'; LogDirectory = $dir; PauseFilePath = (Join-Path $dir 'pause.json'); MaxIterations = 999
            GraceSeconds = $case.grace; PollIntervalSeconds = $case.poll; ManageKillSwitch = $case.manage
            KeepStateOnExit = $case.keep; PortalSuspendMaxSeconds = $case.portalMax; PortalRecheckSeconds = 15 }
    if ($case.portal) { $p.PortalProbeUrl = 'http://probe.example.com/generate_204' }
    $problem = $null
    try { $final = (& (Join-Path $PSScriptRoot 'watcher.ps1') @p | Out-String | ConvertFrom-Json).LastDecision } catch { $problem = "$_ $($_.ScriptStackTrace)"; $final = $null }
    $log = @(foreach ($f in [IO.Directory]::GetFiles($dir, '*.jsonl')) { [IO.File]::ReadAllLines($f) })
    $Out.Add([ordered]@{ checks = $global:Trace.ToArray(); log = $log; final = $final; problem = $problem })
}
"""
LAN_SET = {f"CPPEK-LanDnsGuard-v1-{n}" for n in ("IPv4-UDP53", "IPv4-TCP53", "IPv6-UDP53", "IPv6-TCP53")}
KILL_SET = {"CPPEK-KillSwitch-v1-" + n for n in (
    "IPv4OtherAddresses", "IPv6", "UpstreamOtherTransport", "UpstreamOtherPorts",
    *(suffix for suffix, _ in build_kill_switch.NON_TCP_UDP_PROTOCOLS))}
SETS = {"L": LAN_SET, "K": KILL_SET}
CALM = dict(net="A", tun="up", probe="204", fail="", hand=[], extra=0, wall=0)


def run_watcher(cases):
    world = BASE_MOCKS + HOLD_LOCK + WATCH_WORLD
    if os.name != "nt":
        world += "\nfunction Assert-SafePauseMarkerPath { param($Path) $Path }\n"
    # The second seam saves one more step after the exit path, with what it changed.
    text = product("Watch-WindowsTunnelGuard.ps1",
                   ("# CPPEK-WATCHER-ENTRY\nImport-Module NetSecurity -ErrorAction Stop", world),
                   ("    if ($MaxIterations -gt 0) {\n", "    Save-Step\n    if ($MaxIterations -gt 0) {\n"),
                   ("$mutex.WaitOne(5000)", "$mutex.WaitOne(50)"))
    return run_powershell(WATCH_DRIVER, {"cases": cases}, [("watcher.ps1", text)])


def check(**changes):
    return dict(deepcopy(CALM), **changes)


def watch_case(checks, **options):
    return dict(dict(lan="on", kill="on", manage=True, keep=False, grace=10, poll=5, portal=True, portalMax=30), checks=checks, **options)


def random_watch(rng, hand=None, length=14):
    """Each check keeps the world of the previous one with a few changes, so runs of the same state occur."""
    hand = hand or [f"{verb}:{group}" for group in "LK" for verb in (
        "suspend", "suspend", "resume", "off", "on", "oneoff", "lose", "delete", "foreign", "unforeign", "edit")] + ["nic:", "pause:1", "pause:12", "pause:40", "badpause:"]
    poll = rng.choice((2, 5, 5, 10, 20, 60))
    busy = rng.choice((.06, .25))  # quiet worlds last long enough for the slow rules (expiry, grace)
    world, checks = check(tun=rng.choice(("up", "none")), probe=rng.choice(("204", "302", "000"))), []
    for index in range(rng.randint(4, length)):
        world = dict(world, hand=[], fail="", extra=0)
        for key, values in (("net", "AAABN"), ("tun", ("up", "up", "up", "none", "second", "both", "half")),
                            ("probe", ("204", "204", "302", "307", "200", "000", "500"))):
            if rng.random() < busy:
                world[key] = rng.choice(values).replace("N", "none")
        if rng.random() < .15:
            world["fail"] = rng.choice(("adapter", "route", "ip", "rules", "filter"))
        if rng.random() < .07:
            world["extra"] = rng.choice((20, 200, 4000))
        if index and rng.random() < .3:
            picked = {e[-1]: e for e in rng.sample(hand, rng.choice((1, 1, 1, 2)))}
            world["hand"] = list(picked.values())  # at most one action per rule group between two checks
        checks.append(world)
    return dict(checks=checks, lan=rng.choice(("on", "on", "off", "absent")), kill=rng.choice(("on", "on", "off", "absent")),
                manage=rng.random() < .7, keep=rng.random() < .4, grace=rng.choice((0, 5, 10, 30)), poll=poll,
                portal=rng.random() < .7, portalMax=rng.choice((30, 60)))


def corner_watches():
    """States that random events reach too rarely to rely on in a small batch."""
    portal, dead, calm = check(probe="302"), check(probe="000", tun="none"), [check()] * 3
    yield watch_case([check(probe=code) for code in ("302", "301", "303", "307", "308", "200", "302", "302", "302")]
                     + [check(net="B", probe="302")] * 2)  # expires here, starts again elsewhere
    yield watch_case([portal] * 3 + [dict(portal, net="none")] + [portal] * 8)
    yield watch_case([dead] * 4)  # every probe fails while the tunnel is down
    # The pause ends exactly at a check, then again without any network.
    yield watch_case([check(), check(hand=["pause:10"]), *calm, check(hand=["pause:12"]), *[check(net="none", tun="none")] * 3])
    # Another tunnel, a sleep, a short gap, a clock that was set back: the grace period starts again each time.
    yield watch_case([*calm, check(tun="none"), *[check(tun="second")] * 3, check(net="B", tun="second"), *[check(net="B")] * 4], manage=False)
    yield watch_case([*calm, check(extra=4000), *calm, check(extra=20), *calm, check(extra=-3600), *calm], portal=False)
    yield watch_case([*calm, check(hand=["suspend:K", "suspend:L"]), check(), check(hand=["resume:K", "resume:L"]), *calm])
    # Suspended by hand while the watcher itself has the rules off: no tunnel, then a pause.
    yield watch_case([*calm, check(tun="none"), check(tun="none", hand=["suspend:L"]), *calm])
    yield watch_case([check(), check(hand=["pause:12"]), check(hand=["suspend:K"]), *calm])
    yield watch_case([check()] * 9, lan="absent", kill="absent", poll=10)
    # A network card is added: noticed within a minute. Details that cannot be read are not protection either.
    yield watch_case([*calm, check(hand=["nic:"]), *[check()] * 5], poll=20)
    yield watch_case([check(fail="filter")] * 2, lan="absent", grace=0)
    yield watch_case([*calm, check(probe="302"), *calm, check(tun="both")], poll=20)  # one odd answer, then an unreadable exit
    yield watch_case([*calm, *[check(fail="rules")] * 6, *calm])  # once it has worked, failures do not end it
    # Switched off one by one: wait for the rest. A rule that stays off alone is repaired.
    yield watch_case([*calm, check(hand=["oneoff:L", "oneoff:K"]), *calm])
    yield watch_case([*calm, check(tun="none", hand=["lose:L"]), *calm])
    yield watch_case([*calm, check(hand=["edit:L", "edit:K"]), check(tun="none"), *calm])
    yield watch_case([check(), check(hand=["pause:10"]), check(hand=["foreign:K"]), *calm])  # the opening cannot be ended: keep the record
    yield watch_case([*calm, check(tun="none", hand=["lock:"]), check(tun="none"), *calm, check(hand=["pause:10", "lock:"]), check()])


def smaller_watch(case):
    checks = case["checks"]
    for i in range(len(checks)):
        # Nobody acts before the watcher has started: the first check has no action by hand.
        if len(checks) > 1 and (i or not checks[1]["hand"]):
            yield dict(case, checks=checks[:i] + checks[i+1:])
        for key, value in CALM.items():
            if checks[i][key] != value:
                yield dict(case, checks=checks[:i] + [dict(checks[i], **{key: value})] + checks[i+1:])
    for key, value in watch_case([]).items():
        if key != "checks" and case[key] != value:
            yield dict(case, **{key: value})


def judge_watch(case, result):
    """Replay the case with an independent model of what the documentation promises."""
    if result["problem"]:
        return "the watcher ended with an error: " + result["problem"]
    steps, end = result["checks"][:-1], result["checks"][-1]
    if len(steps) != len(case["checks"]):
        return f"{len(steps)} checks ran, expected {len(case['checks'])}"
    states, failed = {}, set()
    for event in map(json.loads, result["log"]):
        if event["Event"] == "state":
            states[event["Data"]["Iteration"]-1] = event["Data"]["State"]
        elif event["Event"] == "iteration-failed":
            failed.add(event["Data"]["Iteration"]-1)
    state, manage, poll, grace = None, case["manage"], case["poll"], case["grace"]
    held = {"L": False, "K": False}   # None: ambiguous, so no demand is made
    on = {g: set(SETS[g]) if case[k] == "on" else set() for g, k in (("L", "lan"), ("K", "kill"))}
    there = {g: set() if case[k] == "absent" else set(SETS[g]) for g, k in (("L", "lan"), ("K", "kill"))}
    offline, blind, opened, seen_net, portals = False, False, False, None, 0
    elapsed = failures = previous_elapsed = 0
    confirmed_portal = last_unknown = False
    foreign, nic, pause_end, ever_on = {"L": False, "K": False}, False, None, bool(on["K"])
    stable_from, place, calm_from, portal_from, suppressed, last_true, before = [None] * 7
    for i, (c, step) in enumerate(zip(case["checks"], steps)):
        now, where, sliding = step["now"], f"check {i+1}: ", ""
        if i:
            wait = max(30, poll) if failures >= 5 else poll
            elapsed += wait + max(0, c["extra"])
        if step["elapsed"] != elapsed:
            return where + "unexpected poll or backoff delay"
        failures = failures + 1 if i in failed else 0
        for event in c["hand"]:
            verb, _, g = event.partition(":")
            if verb == "pause":
                pause_end = now + int(g)
            elif verb == "badpause":
                pause_end = None
            elif verb == "nic":
                nic = not nic
            elif verb in ("foreign", "unforeign"):
                foreign[g] = verb == "foreign"
            elif verb == "lock":
                if step["calls"]:
                    return where + "rules were changed while another operation holds the lock"
            elif there[g]:
                was = set(on[g])
                if verb in ("suspend", "off"):
                    on[g] = set()
                elif verb in ("resume", "on"):
                    on[g] = set(there[g])
                elif verb == "delete":
                    there[g], on[g] = set(), set()
                else:
                    first = min(there[g])
                    on[g].discard(first)
                    if verb != "oneoff":
                        there[g].discard(first)
                    foreign[g] = foreign[g] or verb == "edit"
                    # Was this group surely on at the last check? Then this may be someone switching it off.
                    if verb == "oneoff" and was == SETS[g] and i and i-1 not in failed and not blind and not foreign[g] \
                            and not offline and (g == "L" or manage):
                        sliding += g
                if verb == "suspend":
                    held[g] = True
                elif verb == "off" and was and not held[g]:
                    held[g] = True if was == there[g] else None
                elif verb in ("resume", "on"):
                    held[g] = False
                elif was and not on[g]:
                    held[g] = None
                if not there[g]:
                    held[g] = False
                if g == "K" and verb in ("suspend", "off", "resume", "on", "delete"):
                    opened = False
        ever_on = ever_on or bool(on["K"])
        for call in step["calls"]:
            g = "L" if "LanDns" in call else "K"
            if "Foreign" in call:
                return where + "a rule that is not ours was changed"
            if g == "K" and not manage:
                return where + "the kill switch was changed without -ManageKillSwitch"
            if held[g] and call.startswith("on "):
                return where + "rules switched off by hand were switched on again"
            if g in sliding and call.startswith("on "):
                return where + "rules were switched on again while someone may be switching them off"
            if g == "L" and call.startswith("on ") and there["L"] != LAN_SET:
                return where + "an incomplete set was switched on"
            opened = call.startswith("off ") if g == "K" else opened
        shown = {g: {n for n in step["on"] if n in SETS[g]} for g in "LK"}
        if pause_end is not None and now >= pause_end:
            pause_end = None  # the expired marker was deleted even if the wall clock later steps back
        paused, unread = pause_end is not None, c["fail"] in ("adapter", "route") or c["fail"] == "ip" and c["net"] != "none" or c["tun"] == "both"
        if unread and not paused and any("LanDns" in call for call in step["calls"]):
            return where + "LAN DNS rules changed although the network could not be read"
        # Grace: how long has the same network and tunnel been seen without a break?
        last_unknown = unread and not paused
        gap_limit = max(15, 3*poll)
        gap = before is not None and (not 0 <= now - before[0] <= gap_limit or elapsed - before[1] > gap_limit)
        spot = (c["net"], c["tun"]) if c["net"] != "none" and c["tun"] in ("up", "second") else None
        ok = i not in failed
        was_state = state
        if ok:
            state = states.get(i, state)
        # Once a network has been seen without a portal, one odd answer is not enough: it takes two.
        looks_like_portal = case["portal"] and c["probe"] in ("200", "301", "302", "303", "307", "308")
        if paused or not unread and c["net"] == "none":
            seen_net = None
        elif unread:
            # An unconfirmed redirect is forgotten. An already confirmed portal on this
            # network still needs a fresh positive answer before it may reopen.
            portals = int(confirmed_portal)
        elif step["probed"]:
            # A failed handoff can stop before the probe. Only count actual answers.
            portals = (2 if c["net"] != seen_net else portals + 1) if looks_like_portal else 0
            seen_net = c["net"]
        in_portal = ok and state == "CaptivePortal"
        if in_portal and (not step["probed"] or not looks_like_portal):
            return where + "portal suspension without a current positive probe"
        if in_portal and was_state != state and portals < 2:
            return where + "one odd probe answer was taken for a portal"
        if ok and not last_unknown:
            confirmed_portal = in_portal
        settled = stable_from is not None and previous_elapsed - stable_from >= grace
        previous_elapsed = elapsed
        if paused or gap or in_portal or (not settled if unread else spot is None or spot != place):
            stable_from, place = None, None
        if spot and not paused and not unread and not in_portal:
            stable_from, place = elapsed if stable_from is None else stable_from, spot
        turned_on = shown["L"] and any(call.startswith("on ") and "LanDns" in call for call in step["calls"])
        # An unreadable check may restart the wait, unless the rules were on already.
        calm_from = None if gap else calm_from  # also after the clock was set back
        calm_from = None if not ok or stable_from is None or unread and not shown["L"] else elapsed if calm_from is None else max(calm_from, stable_from)
        if turned_on and (stable_from is None or elapsed - stable_from < grace):
            return where + "LAN DNS rules came on before the grace period was over"
        if ok:
            repaired = there["L"] == LAN_SET and not foreign["L"] and on["L"] in (set(), LAN_SET)
            if not paused and not unread and spot is None and shown["L"] and held["L"] is False:
                return where + "LAN DNS rules stay on without a tunnel"
            if not unread and shown["L"] and held["L"] is False and (stable_from is None or elapsed - stable_from < grace):
                return where + "LAN DNS rules stay on during a pause, a portal or the grace period"
            if calm_from is not None and elapsed - calm_from >= grace and not unread and repaired and held["L"] is False and shown["L"] != LAN_SET:
                return where + "LAN DNS rules are off although everything is ready"
            # The kill switch may be off only for a live pause marker or fresh portal evidence.
            if c["net"] != "none" and not unread and not paused and suppressed not in (None, c["net"]):
                suppressed = None
            if portal_from and portal_from[1] == c["net"] and looks_like_portal and not unread and not paused and i-1 not in failed \
                    and was_state == "CaptivePortal" != state and elapsed - portal_from[0] < case["portalMax"]:
                return where + "a login page that is still there is no longer treated as one"
            if manage and there["K"] == KILL_SET and not foreign["K"] and held["K"] is False and not shown["K"]:
                portal = looks_like_portal and not unread and not paused and c["net"] != "none"
                portal_from = (elapsed, c["net"]) if portal and (portal_from is None or portal_from[1] != c["net"]) else portal_from if portal else None
                waiting = not ever_on and c["net"] == "none"
                if not (paused or waiting or portal and suppressed is None and elapsed - portal_from[0] < case["portalMax"]):
                    return where + "the kill switch is off without a live pause or portal"
                if ever_on and not step["recordLive"]:
                    return where + "the kill switch is held off without a record for the next run"
            else:
                if portal_from and shown["K"] and not unread and not paused and looks_like_portal and elapsed - portal_from[0] >= case["portalMax"] and c["net"] == portal_from[1]:
                    suppressed = c["net"]
                if not last_unknown:
                    portal_from = None
            if opened and not shown["K"] and not step["record"]:
                return where + "the watcher holds the kill switch off without a record"
            if manage and shown["K"] == KILL_SET and not foreign["K"] and step["record"]:
                return where + "a suspension record is left although the kill switch is on"
        # Armed: something is on, nothing is missing, and the group this watcher manages is not off.
        real = c["fail"] != "filter" and bool(shown["L"] | shown["K"]) and all(
            there[g] == SETS[g] == shown[g] and not nic if shown[g] else not (there[g] and (g == "L" or manage)) for g in "LK")
        if real or last_true is None:
            last_true = elapsed
        elif ok and state == "Armed" and elapsed - last_true >= 60:
            return where + "Armed is reported although the rules do not protect"
        if not real and i == 0 and ok and state == "Armed":
            return where + "Armed is reported although the rules never protected"
        on = shown
        if not unread and not paused and c["net"] != "none":
            before = now, elapsed
        ever_on = ever_on or bool(on["K"])
        offline, blind = c["net"] == "none", unread or not ok
    # Exit: take back what this watcher did to the kill switch, open LAN DNS unless told otherwise.
    for call in end["calls"]:
        g = "L" if "LanDns" in call else "K"
        if "Foreign" in call or g == "K" and not manage or held[g] and call.startswith("on "):
            return "exit changed rules that are not its own: " + call
    left = {g: {n for n in end["on"] if n in SETS[g]} for g in "LK"}
    if manage and ever_on and there["K"] == KILL_SET and not foreign["K"] and held["K"] is False and left["K"] != KILL_SET \
            and not on["K"]:
        return "exit left the kill switch off"
    if case["keep"] or last_unknown:
        if left["L"] != on["L"]:
            return "exit changed LAN DNS rules that it should keep"
    elif left["L"]:
        return "exit left LAN DNS rules on"
    return None


# A sequence of separate SyncOnce runs on one computer: rules, clock, marker and record carry over.
ONCE_DRIVER = r"""
[Console]::SetError([IO.TextWriter]::Null)
foreach ($case in $In.cases) {
    $global:Carry = $null
    $dir = Join-Path $PSScriptRoot ('c' + $Out.Count)
    [void][IO.Directory]::CreateDirectory($dir)
    $runs = @(foreach ($run in $case.runs) {
        $global:Case = $run
        $global:Trace = New-Object 'System.Collections.Generic.List[object]'
        $p = @{ Action = 'SyncOnce'; LogDirectory = $dir; PauseFilePath = (Join-Path $dir 'pause.json'); ManageKillSwitch = $run.manage
                PortalProbeUrl = 'http://probe.example.com/generate_204' }
        $problem = $null
        try { $said = & (Join-Path $PSScriptRoot 'watcher.ps1') @p | Out-String | ConvertFrom-Json } catch { $problem = "$_"; $said = $null }
        [ordered]@{ step = $global:Trace[0]; state = $(if ($said) { $said.Decision.State } else { $null }); problem = $problem }
    })
    $Out.Add($runs)
}
"""


def run_once(cases):
    carry = r"""
if ($global:Carry) { $script:fwRules = $global:Carry.rules; $script:simNow = $global:Carry.now.AddSeconds($script:case.checks[0].extra) }
else { $global:Carry = @{ rules = $script:fwRules } }
$global:Carry.now = $script:simNow
foreach ($e in @($script:now.hand)) { if ($e) { Invoke-ByHand $e } }
"""
    world = BASE_MOCKS + WATCH_WORLD.replace("\nStart-Step\n", "\n") + carry
    world = world.replace("foreach ($pair in", "if (-not $global:Carry) { foreach ($pair in", 1).replace("\nif ($global:Carry)", "}\nif ($global:Carry)", 1)
    if os.name != "nt":
        world += "\nfunction Assert-SafePauseMarkerPath { param($Path) $Path }\n"
    seam = "        Write-WatcherLog $logWriter 'synced' @{\n"
    text = product("Watch-WindowsTunnelGuard.ps1",
                   ("# CPPEK-WATCHER-ENTRY\nImport-Module NetSecurity -ErrorAction Stop", world), (seam, "        Save-Step\n" + seam))
    return run_powershell(ONCE_DRIVER, {"cases": cases}, [("watcher.ps1", text)])


def random_once(rng):
    runs = []
    for index in range(rng.randint(2, 7)):
        world = check(net=rng.choice(("A", "A", "B", "none")), tun=rng.choice(("up", "none", "both")), extra=rng.choice((1, 20, 400)),
                      probe=rng.choice(("204", "302", "000")), hand=rng.choice(([], [], ["pause:10"], ["pause:30"], ["pause:900"], ["badpause:"])))
        runs.append(dict(checks=[world], manage=rng.random() < .6, lan="on", kill=rng.choice(("on", "off"))))
    return dict(runs=runs)


def corner_onces():
    def run(extra, manage, **changes):
        return dict(checks=[check(extra=extra, **changes)], manage=manage, lan="on", kill="on")
    pause = run(1, True, hand=["pause:30"])
    yield dict(runs=[pause, run(10, False), run(19, False), run(1, False)])  # held until it is due, then ended
    yield dict(runs=[pause, run(40, True, net="none")])
    yield dict(runs=[pause, run(40, True, probe="302"), run(20, True, hand=["pause:30"]), run(20, True, hand=["pause:900"]), run(40, False)])


def smaller_once(case):
    runs = case["runs"]
    for i, run in enumerate(runs):
        if len(runs) > 1:
            yield dict(runs=runs[:i] + runs[i+1:])
        for key, value in CALM.items():
            if run["checks"][0][key] != value:
                yield dict(runs=runs[:i] + [dict(run, checks=[dict(run["checks"][0], **{key: value})])] + runs[i+1:])


def judge_once(case, result):
    kill, until, pause_end, clock = case["runs"][0]["kill"] == "on", None, -1, 0
    for i, (run, got) in enumerate(zip(case["runs"], result)):
        c, where = run["checks"][0], f"run {i+1}: "
        if got["problem"]:
            return where + got["problem"]
        clock += c["extra"] if i else 0
        for event in c["hand"]:
            pause_end = clock + int(event[6:]) if event.startswith("pause:") else -1
        paused, was, now_on = clock < pause_end, kill, bool(KILL_SET & set(got["step"]["on"]))
        if now_on and not KILL_SET <= set(got["step"]["on"]):
            return where + "the kill switch is only partly on"
        if paused and run["manage"]:
            if now_on:
                return where + "an active pause did not open the kill switch"
            if was or until is not None:
                until = pause_end
                if not got["step"]["recordLive"]:
                    return where + "a one-shot pause left no record"
        elif now_on and not was:
            if not run["manage"] and (until is None or clock < until):
                return where + "a suspension that is not due was ended without -ManageKillSwitch"
            until = None
        elif not now_on:
            if was:
                return where + "the kill switch was opened without an active pause"
            if until is not None and clock >= until:
                return where + "a pause is over but the kill switch stays off"
            if run["manage"] and c["net"] != "none" and (c["probe"] != "302" or c["tun"] == "both"):
                return where + "-ManageKillSwitch left the kill switch off"
        if got["state"] == "Armed" and not set(got["step"]["on"]) & (LAN_SET | KILL_SET):
            return where + "Armed is reported with no rule on"
        kill = now_on
    return None


# --- Manage-*.ps1: plans, rule comparison, and Install/Suspend/Resume/Remove with faults ----------

MANAGE_MOCKS = r"""
function Assert-Elevated { 'test-operator' }
function Assert-SafeElevatedScriptPath { param([switch]$WarnOnly) }
function Assert-UnlinkedLocalDirectory { param($Path, $Label) $Path }
function Set-PrivateFileAcl { param($FilePath, $OperatorSid) }
function Export-GuardBackup { param($BackupPath, $OperatorSid) 'hash' }
function Stop-KitWatcher { param($OtherGroup) 'not-running' }
function Set-ReleaseMark { param([bool]$Released) }
"""
MANAGE_DRIVER = r"""
[Console]::SetError([IO.TextWriter]::Null)
$global:store = @{}
$global:nic = $false
$global:fault = $null
$global:seen = 0
function Step-Fault {
    # Throws at the chosen call of the chosen cmdlet: before or after it took effect. A quiet fault
    # reports success but does nothing ($true: skip the work).
    param([string]$Op, [bool]$After)
    if ($null -eq $global:fault) { return $false }
    if (-not $After -and $global:fault.op -ne $Op -and $global:fault.PSObject.Properties['then'] -and $global:fault.then -eq $Op) { return $true }
    if ($global:fault.op -ne $Op -or [bool]$global:fault.after -ne $After) { return $false }
    $global:seen += 1
    if ($global:seen -ne $global:fault.at -and -not ($global:fault.sticky -and $global:seen -gt $global:fault.at)) { return $false }
    if ($global:fault.PSObject.Properties['quiet'] -and $global:fault.quiet) { return $true }
    throw "simulated $Op failure"
}
$global:where = ''  # what is wrong with this computer during one step
function Get-Service { param($Name) 'Running', $(if ($global:where -eq 'service') { 'Stopped' } else { 'Running' }) | ForEach-Object { [pscustomobject]@{ Status = $_ } } }
function Get-NetFirewallProfile {
    param($PolicyStore)
    foreach ($n in 'Domain', 'Private', 'Public') {
        $bad = if ($n -eq 'Public') { $global:where }
        [pscustomobject]@{ Name = $n; Enabled = [string]($bad -ne 'firewall-off'); AllowLocalFirewallRules = [string]($bad -ne 'no-local-rules')
            DisabledInterfaceAliases = switch ($bad) { 'left-out' { 'Wi-*' } 'all-left-out' { 'Any' } default { 'NotConfigured' } } }
    }
}
function Get-NetAdapter {
    param([switch]$IncludeHidden, [switch]$Physical)
    [pscustomobject]@{ Name = 'Wi-Fi'; InterfaceIndex = 12; Status = 'Up'; HardwareInterface = $true; InterfaceDescription = 'Wireless' }
    if ($global:where -in 'tunnel', 'half-tunnel') { [pscustomobject]@{ Name = 'xray_tun'; InterfaceIndex = 77; ifIndex = 77; Status = 'Up'; HardwareInterface = $false; InterfaceDescription = 'Wintun' } }
    if ($global:nic) { [pscustomobject]@{ Name = 'USB LAN'; InterfaceIndex = 13; Status = 'Up'; HardwareInterface = $true; InterfaceDescription = 'USB' } }
}
function Get-NetIPInterface { param($InterfaceAlias, $AddressFamily) foreach ($n in 'Wi-Fi', 'USB LAN') { [pscustomobject]@{ InterfaceAlias = $n; Dhcp = if ($global:where -eq 'dhcp') { 'Enabled' } else { 'Disabled' } } } }
function Get-NetRoute {
    param($PolicyStore)
    if ($global:where -in 'tunnel', 'half-tunnel') { [pscustomobject]@{ InterfaceIndex = 77; InterfaceAlias = 'xray_tun'; DestinationPrefix = if ($global:where -eq 'tunnel') { '0.0.0.0/0' } else { '0.0.0.0/1' }; State = 'Alive' } }
}
function Get-CimInstance { throw 'not available' }
function New-StoredRule {
    param($Name, $Group, $Description, $Enabled, $InterfaceAlias, $RemoteAddress, $Protocol, $RemotePort, $LocalPort)
    $any = { param($v) if ($null -eq $v) { 'Any' } else { @($v) } }
    [pscustomobject]@{ Name = $Name; Group = $Group; Description = $Description; Enabled = [string]$Enabled; Direction = 'Outbound'; Action = 'Block'; Profile = 'Any'
        InterfaceAlias = @($InterfaceAlias); RemoteAddress = @($RemoteAddress); LocalAddress = 'Any'; Protocol = (& $any $Protocol); RemotePort = (& $any $RemotePort); LocalPort = (& $any $LocalPort)
        InterfaceType = 'Any'; Program = 'Any'; Package = 'Any'; Service = 'Any'; LocalUser = 'Any'; RemoteUser = 'Any'; RemoteMachine = 'Any'; Authentication = 'NotRequired'; Encryption = 'NotRequired'; OverrideBlockRules = 'False'; Owner = ''; PolicyStoreSourceType = 'Local'; EnforcementStatus = @('ProfileInactive', 'Enforced') }
}
function Get-NetFirewallRule { param($PolicyStore, [switch]$TracePolicyStore) [void](Step-Fault 'Read' $false); foreach ($k in @($global:store.Keys)) { $global:store[$k].PSObject.Copy() } }
function New-NetFirewallRule {
    param($PolicyStore, $Name, $DisplayName, $Group, $Description, $Enabled, $Direction, $Action, $Profile, $InterfaceAlias, $RemoteAddress, $Protocol, $RemotePort, $LocalPort)
    if (Step-Fault 'New' $false) { return }
    $global:store[$Name] = New-StoredRule $Name $Group $Description $Enabled $InterfaceAlias $RemoteAddress $Protocol $RemotePort $LocalPort
    [void](Step-Fault 'New' $true)
}
function Enable-NetFirewallRule { param($PolicyStore, $Name) foreach ($n in @($Name)) { if (-not $global:store.ContainsKey($n)) { throw "No rule $n" }; if (Step-Fault 'Enable' $false) { continue }; $global:store[$n].Enabled = 'True'; [void](Step-Fault 'Enable' $true) } }
function Disable-NetFirewallRule { param($PolicyStore, $Name) foreach ($n in @($Name)) { if (-not $global:store.ContainsKey($n)) { throw "No rule $n" }; if (Step-Fault 'Disable' $false) { continue }; $global:store[$n].Enabled = 'False'; [void](Step-Fault 'Disable' $true) } }
function Remove-NetFirewallRule { param($PolicyStore, $Name) if (Step-Fault 'Remove' $false) { return }; $global:store.Remove($Name); [void](Step-Fault 'Remove' $true) }
foreach ($kind in 'Address', 'Port', 'Interface', 'InterfaceType', 'Application', 'Service') { Set-Item "function:Get-NetFirewall${kind}Filter" { process { $_ } } }
function Get-NetFirewallSecurityFilter { process { $_ } }
function Invoke-Guard {
    param([string]$Script, [string]$Action, $Params)
    $p = @{}
    if ($Params) { foreach ($x in $Params.PSObject.Properties) { $p[$x.Name] = $x.Value } }
    $path = Join-Path $PSScriptRoot $Script
    try { @{ said = (& $path -Action $Action -LogDirectory $PSScriptRoot @p | Out-String | ConvertFrom-Json); error = $null } } catch { @{ said = $null; error = "$_" } }
}
"""
PREVIEW_DRIVER = MANAGE_DRIVER + r"""
foreach ($case in $In.cases) { $Out.Add((Invoke-Guard $case.script 'Preview' $case.params)) }
"""
LIFECYCLE_DRIVER = MANAGE_DRIVER + HOLD_LOCK + r"""
foreach ($case in $In.cases) {
    $global:store = @{}; $global:nic = $false
    $prefix = $case.group
    $Out.Add(@(foreach ($step in $case.steps) {
        $owned = @($global:store.Keys | Where-Object { $_ -notlike '*Foreign' } | Sort-Object)
        switch ($step.event) {
            'foreign' { $global:store["$prefix-Foreign"] = New-StoredRule "$prefix-Foreign" $prefix 'Edited by hand' 'True' 'Wi-Fi' '10.0.0.0/8' 'UDP' '53' }
            'clean'   { $global:store.Remove("$prefix-Foreign") }
            'edit'    { if ($owned.Count) { $global:store[$owned[0]].Description = 'Edited in wf.msc' } }
            'lose'    { if ($owned.Count) { $global:store.Remove($owned[-1]) } }
            'toggle'  { if ($owned.Count) { $global:store[$owned[0]].Enabled = 'False' } }
            'nic'     { $global:nic = -not $global:nic }
        }
        $shot = { @(foreach ($r in $global:store.Values) { "$($r.Name)|$($r.Enabled)|$($r.Description)" }) | Sort-Object }
        $before = @(& $shot)
        $global:fault = $step.fault; $global:seen = 0
        $lock = if ($step.event -in 'busy', 'watch-poll') {
            $hold = if ($step.event -eq 'watch-poll') { 1000 } else { -1 }
            Lock-Elsewhere "Global\$env:WATCH_FIXTURE_ROOT" -HoldMs $hold
        }
        $global:where = $step.where
        $r = Invoke-Guard $case.script $step.action $(if ($step.action -in 'Install', 'Status') { $case.params } elseif ($step.action -eq 'Resume' -and $step.where) { [pscustomobject]@{ RequireActiveTunnel = $true } })
        $global:where = ''
        if ($lock) { Unlock-Elsewhere $lock }
        $global:fault = $null
        $s = $r.said
        [ordered]@{ before = $before; after = @(& $shot); error = $r.error; nic = $global:nic
            # Windows PowerShell 5.1 turns "no value" into {} in JSON, so say $null.
            status = $(if ($s -and $s.PSObject.Properties['Status']) { $s.Status } else { $null })
            armed = $(if ($s -and $s.PSObject.Properties['Armed']) { $s.Armed } else { $null })
            guard = $(if ($s -and $s.PSObject.Properties['GuardState']) { $s.GuardState } elseif ($s -and $s.PSObject.Properties['Policy']) { $s.Policy.GuardState } else { $null }) }
    }))
}
"""
MATCH_DRIVER = MANAGE_DRIVER + r"""
foreach ($case in $In.cases) {
    $global:store = @{}
    foreach ($r in $case.rules) {
        $rule = New-StoredRule $r.Name $case.group $case.owner 'True' $case.aliases $r.RemoteAddresses $r.Protocol $(if (@($r.RemotePorts).Count) { $r.RemotePorts }) $(if (@($r.LocalPorts).Count) { $r.LocalPorts })
        foreach ($x in $r.change.PSObject.Properties) { $rule.($x.Name) = $x.Value }
        $global:store[$r.Name] = $rule
    }
    $r = Invoke-Guard $case.script 'Status' $case.params
    $Out.Add([ordered]@{ error = $r.error; match = if ($r.said) { if ($r.said.PSObject.Properties['ConfigurationMatched']) { $r.said.ConfigurationMatched } else { $r.said.MatchedPlan } } })
}
"""
KILL, LAN = "Manage-WindowsKillSwitch.ps1", "Manage-WindowsLanDnsGuard.ps1"
OWNERS = {KILL: ("CPPEK-KillSwitch-v1", "Cross-platform privacy environment kit: managed uplink guard v1"),
          LAN: ("CPPEK-LanDnsGuard-v1", "Cross-platform privacy environment kit: physical-NIC LAN DNS port 53 guard v1")}


def run_manage(driver, cases, *, shorten_timeout=True):
    files = []
    for name in (KILL, LAN):
        text = (ROOT / name).read_text(encoding="utf-8-sig")
        seam = "Import-Module NetSecurity -ErrorAction Stop" if "Import-Module NetSecurity -ErrorAction Stop" in text else "\n$plan = $null\n"
        mutex = '"Global\\$Group"'
        timeout = [("{ 15000 }", "{ 50 }")] if shorten_timeout else []
        files.append((name, product(name, (seam, MANAGE_MOCKS + "\n$plan = $null\n"), (mutex, '"Global\\$env:WATCH_FIXTURE_ROOT"'), *timeout)))
    return run_powershell(driver, {"cases": cases}, files)


def run_lifecycle(cases):
    return run_manage(LIFECYCLE_DRIVER, cases)


WRONG = ("service", "firewall-off", "no-local-rules", "left-out", "all-left-out", "dhcp")  # no rule can protect like this


def random_lifecycle(rng):
    script = rng.choice((KILL, LAN))
    steps = []
    for index in range(rng.randint(2, 6)):
        fault = None
        if rng.random() < .4:
            fault = dict(op=rng.choice(("New", "Enable", "Disable", "Remove", "Read")), at=rng.randint(1, 6),
                         after=rng.random() < .5, sticky=rng.random() < .3)
            fault["after"] = fault["after"] and fault["op"] != "Read"
            fault["quiet"] = not fault["after"] and fault["op"] != "Read" and rng.random() < .3
        steps.append(dict(fault=fault, where=rng.choice(("", "", "", *WRONG, "tunnel", "half-tunnel")), action="Install" if not index and rng.random() < .8 else rng.choice(("Install", "Suspend", "Resume", "Remove", "Status")),
                          event=rng.choice(("", "", "", "foreign", "clean", "edit", "lose", "toggle", "nic"))))
    params = dict(InterfaceAlias=["Wi-Fi"])
    if script == KILL:
        params.update(UpstreamAddress="8.8.8.8", UpstreamPort=443)
        if rng.random() < .5:
            params["DhcpServer"] = ["192.168.1.1"]
    return dict(script=script, group=OWNERS[script][0], params=params, steps=steps)


def corner_lifecycles():
    """One full life per script, with every kind of failure at the step where it hurts."""
    def fault(op, at=1, **more):
        return dict(dict(op=op, at=at, after=False, sticky=False, quiet=False), **more)
    steps = [*(("Install", "", None, where) for where in WRONG), ("Remove", "", None), ("Install", "", fault("New", 2)), ("Install", "", fault("Enable", 2)), ("Install", "", fault("New", 3, then="Remove")), ("Remove", "", None),
             ("Install", "", fault("New", 2, quiet=True)), ("Install", "", fault("Enable", 2, quiet=True)), ("Install", "busy", None), ("Install", "nic", None),
             ("Install", "nic", None), ("Suspend", "", fault("Disable", quiet=True)), ("Suspend", "busy", None), ("Suspend", "", None),
             ("Resume", "foreign", None), ("Resume", "clean", fault("Enable", quiet=True)), ("Resume", "busy", None), ("Resume", "", None, "half-tunnel"), ("Resume", "", None, "tunnel"),
             ("Suspend", "", None), ("Resume", "lose", None), ("Remove", "busy", None), ("Remove", "", fault("Remove", quiet=True)), ("Remove", "", None), ("Resume", "", None)]
    for script, more in ((KILL, dict(UpstreamAddress="8.8.8.8", UpstreamPort=443)), (LAN, {})):
        yield dict(script=script, group=OWNERS[script][0], params=dict(InterfaceAlias=["Wi-Fi"], **more),
                   steps=[dict(action=step[0], event=step[1], fault=step[2], where=(*step, "")[3]) for step in steps])


def smaller_lifecycle(case):
    steps = case["steps"]
    for i, step in enumerate(steps):
        if len(steps) > 1:
            yield dict(case, steps=steps[:i] + steps[i+1:])
        for key, value in (("fault", None), ("event", ""), ("where", "")):
            if step[key] != value:
                yield dict(case, steps=steps[:i] + [dict(step, **{key: value})] + steps[i+1:])


def judge_lifecycle(case, result):
    owner = OWNERS[case["script"]][1]
    size = 4 if case["script"] == LAN else 15 if "DhcpServer" in case["params"] else 12
    for i, (step, got) in enumerate(zip(case["steps"], result)):
        where = f"step {i+1} {step['action']}: "
        split = [[tuple(r.split("|")) for r in got[k]] for k in ("before", "after")]
        ours = [{n: e == "True" for n, e, d in rows if d == owner} for rows in split]
        other = [[r for r in rows if r[2] != owner] for rows in split]
        before, after = ours
        whole = len(after) == size and all(after.values())
        if other[0] != other[1]:
            return where + "a rule that is not ours was changed"
        if got["guard"] == "armed" and not (whole and not got["nic"]):
            return where + "armed is claimed for an incomplete set"
        action, error = step["action"], got["error"]
        if error and ("cannot be retrieved" in error or "not recognized" in error or "cannot be found on this object" in error):
            return where + "the stub harness is broken: " + error
        if step["event"] == "busy" and action != "Status" and (not error or after != before):
            return where + "another operation holds the lock, yet this one went on"
        unfit = step["where"] in WRONG and (step["where"] != "dhcp" or case["script"] == KILL and "DhcpServer" not in case["params"])
        if action == "Install" and unfit and (not error or after != before):
            return where + f"rules were installed on a computer where they cannot protect ({step['where']})"
        if action == "Resume" and step["where"] not in ("", "tunnel") and after != before:
            return where + "-RequireActiveTunnel switched the rules on without a tunnel"
        if not error and not got["guard"] and action != "Remove":
            return where + "no result was printed"
        if action == "Install" and not (step["fault"] or step["event"] == "busy" or unfit or before or other[0] or got["nic"]) and got["status"] != "installed":
            return where + f"a clean Install failed: {error}"
        if action == "Status" and after != before:
            return where + "a read-only action changed rules"
        if action == "Install":
            if before and after != before and not error:
                return where + "an installed set was changed"
            # Only a rule whose creation is reported as unconfirmed, by name, may remain.
            left = {n for n in set(after) - set(before) if f"Creation of '{n}'" not in (error or "")}
            if error and "incomplete-run-Remove" not in error and left:
                return where + "a failed Install left rules behind without saying so"
            if error and set(before) - set(after):
                return where + "a failed Install deleted earlier rules"
            if got["status"] == "installed" and not (whole and not got["nic"]):
                return where + "installed is claimed for an incomplete set"
        elif action == "Suspend":
            if set(after) != set(before) or any(after[n] and not before[n] for n in after):
                return where + "more than switching off happened"
            if not error and any(after.values()):
                return where + "success is claimed while rules are still on"
            if not error and (got["status"] == "suspended-other-rules-remain") != any(r[1] == "True" for r in other[1]):
                return where + "other rules that are still on are not reported"
        elif action == "Resume":
            if set(after) != set(before) or any(before[n] and not after[n] for n in after):
                return where + "more than switching on happened"
            if after != before and (len(before) != size or other[0]):
                return where + "an incomplete or mixed set was switched on"
            if got["status"] in ("resumed", "already-armed") and not whole:
                return where + "success is claimed while rules are off"
            if got["armed"] and (not whole or got["nic"]):
                return where + "Armed is claimed without full protection"
        elif action == "Remove" and not error:
            if after:
                return where + "success is claimed while rules remain"
            if (got["status"] == "removed-other-rules-remain") != bool(other[1]):
                return where + "remaining rules are not reported"
    return None


KILL_CHANGES = dict(Direction="Inbound", Action="Allow", Profile="Private", Enabled="False", InterfaceAlias=["USB LAN"], LocalAddress="10.9.9.9",
                    InterfaceType="Wireless", Program="C:\\x.exe", Package="S-1-15-2-1", Service="Dnscache", Description="Edited",
                    Protocol="99", RemotePort=["1"], LocalPort=["1"], RemoteAddress=["9.9.9.9"])


# The kill switch does not compare these (see test_kill_switch_status_notices_a_rule_limited_to_one_user).
SECURITY_CHANGES = [dict(LocalUser="D:(A;;CC;;;S-1-5-18)"), dict(RemoteUser="D:(A;;CC;;;S-1-5-18)"), dict(RemoteMachine="D:(A;;CC;;;S-1-5-18)"),
               dict(Authentication="Required"), dict(Encryption="Required"), dict(OverrideBlockRules="True"), dict(Owner="S-1-5-18")]
LAN_CHANGES = [dict(EnforcementStatus=["InterfaceNotFound"])]


def run_match(cases):
    return run_manage(MATCH_DRIVER, cases)


def match_case(script, change=None, which=0, respell=None):
    if script == KILL:
        plan = build_kill_switch.build_plan(["Wi-Fi"], "8.8.8.8", 443, "TCP", ["192.168.1.1"])
        params = dict(InterfaceAlias=["Wi-Fi"], UpstreamAddress="8.8.8.8", UpstreamPort=443, DhcpServer=["192.168.1.1"])
    else:
        plan, params = build_lan_dns_guard.build_plan(["Wi-Fi"]), dict(InterfaceAlias=["Wi-Fi"])
    rules = [dict(rule, change={}) for rule in plan["Rules"]]
    for rule in rules if respell else ():
        respell(rule)
    rules[which % len(rules)]["change"] = change or {}
    return dict(script=script, group=OWNERS[script][0], owner=OWNERS[script][1], aliases=["Wi-Fi"], params=params, rules=rules)


def windows_spelling(rng):
    """The same rule as Windows may read it back: other order, host masks, IPv6 ranges, protocol numbers."""
    same = {"::/1": ("::-7fff:ffff:ffff:ffff:ffff:ffff:ffff:ffff", "0:0:0:0:0:0:0:0/1"),
            "8000::/1": ("8000::-ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff", "8000:0:0:0:0:0:0:0/1"),
            "TCP": ("6", "tcp"), "UDP": ("17",), "ICMPv4": ("1",), "Any": ("256",)}

    def spell(value):
        if value.replace(".", "").isdigit() and "." in value:
            return rng.choice((value, value + "/32", value + "/255.255.255.255"))
        return rng.choice((value, *same.get(value, ())))

    def change(rule):
        rule["RemoteAddresses"] = rng.sample([spell(a) for a in rule["RemoteAddresses"]], len(rule["RemoteAddresses"]))
        rule["RemotePorts"] = rule["RemotePorts"][::-1]
        rule["Protocol"] = spell(rule["Protocol"])
    return change


# --- Kill-switch plans ---------------------------------------------------------------------------

NODE_PLANS = r"""
const data = JSON.parse(require("fs").readFileSync(0, "utf8"));
const app = require(data.app);
process.stdout.write(JSON.stringify(data.cases.map((c) => {
  const r = app.computeKillSwitchPlan({interfaces: c.aliases, upstreamIp: c.up, port: String(c.port), protocol: c.proto, dhcpRaw: c.dhcp.join(","), usesDhcp: true});
  return r.error ? {error: r.error} : {plan: r.previewJson, cmd: app.buildPlannerCommands(r).ksCmd};
})));
"""
RANGE_DRIVER = r"""
$tree = [Management.Automation.Language.Parser]::ParseFile((Join-Path $PSScriptRoot 'kill.ps1'), [ref]$null, [ref]$null)
foreach ($name in 'ConvertFrom-IPv4UInt32', 'Get-ComplementRanges') {
    $found = $tree.Find({ param($x) $x -is [Management.Automation.Language.FunctionDefinitionAst] -and $x.Name -eq $name }, $true)
    . ([scriptblock]::Create($found.Extent.Text))
}
foreach ($c in $In.cases) { $Out.Add(@(Get-ComplementRanges $c.start $c.end $c.without -AsIPv4:$c.ipv4)) }
"""
SUSPEND_DRIVER = MANAGE_DRIVER + r"""
function Disable-NetFirewallRule {
    param($PolicyStore, $Name)
    if ($global:where -eq 'race') { $global:store.Remove($Name) } else { $global:store[$Name].Enabled = 'False' }
}
foreach ($case in $In.cases) {
    $global:store = @{}; $global:where = $case.where
    foreach ($r in $case.rules) { $global:store[$r.name] = New-StoredRule $r.name $case.group $case.owner $r.on 'Wi-Fi' '10.0.0.0/8' 'UDP' '53' }
    $r = Invoke-Guard $case.script 'Suspend' $null
    $Out.Add([ordered]@{ said = $r.said; error = $r.error })
}
"""
SETTINGS_DRIVER = r"""
foreach ($text in $In.cases) { $settings = $null; . ([scriptblock]::Create($text)); $Out.Add($settings) }
"""


def run_node(script, data):
    run = subprocess.run([NODE, "-e", script], input=json.dumps(data).encode(), capture_output=True, timeout=60)
    if run.returncode:
        raise AssertionError(run.stderr.decode("utf-8", "replace")[-3000:])
    return json.loads(run.stdout.decode("utf-8"))


def random_plan(rng):
    edge = ("0.0.0.0", "0.255.255.255", "1.0.0.0", "9.255.255.255", "10.0.0.0", "10.255.255.255", "11.0.0.0", "100.63.255.255", "100.64.0.0",
            "100.127.255.255", "100.128.0.0", "126.255.255.255", "127.0.0.1", "128.0.0.0", "169.254.1.1", "172.15.255.255", "172.16.0.0",
            "172.31.255.255", "172.32.0.0", "192.168.0.0", "192.169.0.0", "198.17.255.255", "198.18.0.0", "198.19.255.255", "198.20.0.0",
            "223.255.255.255", "224.0.0.0", "240.0.0.1", "255.255.255.254", "255.255.255.255")
    junk = ("", "1.2.3", "1.2.3.4.5", "256.1.1.1", "01.2.3.4", "1.2.3.04", "0x8.8.8.8", "134744072", "8.8.8.8/32", "::1", "::ffff:8.8.8.8", "host", "8.8.8.-8")
    names = ("Wi-Fi", "以太网 2", "Joe's LAN", "$env:PATH", "$(exit)", "a;b", "@{x=1}", "vEthernet (WSL)", "a''b", "#x", "any", "-x", "a*", "a[1]",
             "a`b", 'a"b', "n" * 128, "n" * 129)
    private = [".".join(map(str, p)) for p in ((192, 168, 1, 1), (192, 168, 1, 2), (10, 0, 0, 0), (172, 31, 255, 255))]
    public = str(ip_address(rng.choice((8, 45, 104, 203)) << 24 | rng.getrandbits(23)))
    return dict(up=rng.choice((public, public, public, rng.choice(private), rng.choice(private), rng.choice(edge), rng.choice(edge), rng.choice(junk))),
                aliases=rng.sample(names[:10] if rng.random() < .8 else names, rng.randint(1, 3)),
                port=rng.choice((1, 2, 67, 68, 443, 443, 65534, 65535, rng.randint(1, 65535), 0, -1, 65536)), proto=rng.choice(("TCP", "UDP")),
                dhcp=[rng.choice(private + ([rng.choice(edge + junk[1:])] if rng.random() < .15 else [])) for _ in range(rng.choice((0, 0, 1, 2, 3)))])


def bounds(text, number):
    low, _, high = text.partition("-")
    return number(low), number(high or low)


def blocked(plan, packet):
    """Would Windows Firewall drop this packet? A rule blocks when all of its conditions match."""
    version, remote, protocol, remote_port, local_port = packet
    for rule in plan["Rules"]:
        def port_ok(key, port):
            return not rule[key] or protocol in ("TCP", "UDP") and any(a <= port <= b for a, b in (bounds(x, int) for x in rule[key]))

        def address_ok():
            for text in rule["RemoteAddresses"]:
                if "/" in text:
                    net = ip_network(text)
                    if net.version == version and ip_address(remote) in net:
                        return True
                elif version == 4:
                    low, high = bounds(text, lambda x: int(ip_address(x)))
                    if low <= int(ip_address(remote)) <= high:
                        return True
            return False
        if rule["Protocol"] in ("Any", protocol) and port_ok("RemotePorts", remote_port) and port_ok("LocalPorts", local_port) and address_ok():
            return True
    return False


def plan_problem(case, plan, rng):
    """Only the upstream at its port, and DHCP when asked for, may leave."""
    up, servers = int(ip_address(case["up"])), {int(ip_address(d)) for d in case["dhcp"]}
    dhcp = servers | {2**32-1} if servers else set()
    near = sorted({min(max(a + d, 0), 2**32-1) for a in {up, 0, 2**32-1, *dhcp} for d in (-1, 0, 1)} | {rng.getrandbits(32)})
    ports = {0, 1, 53, 67, 68, 443, 65535, case["port"], max(case["port"]-1, 0), min(case["port"]+1, 65535)}
    other = [number for _, number in build_kill_switch.NON_TCP_UDP_PROTOCOLS]
    for address in near:
        for protocol in ("TCP", "UDP", *other):
            for port in ports if protocol in ("TCP", "UDP") else (0,):
                for local in (68, 50000) if protocol == "UDP" else (50000,):
                    want = not (address == up and protocol == case["proto"] and port == case["port"]
                                or address in dhcp and protocol == "UDP" and port == 67 and local == 68)
                    packet = (4, str(ip_address(address)), protocol, port, local)
                    if blocked(plan, packet) != want:
                        return f"{packet} should be {'blocked' if want else 'allowed'}"
    for text in ("::", "::1", "2001:4860::8888", "7fff:ffff::", "8000::", "fe80::1", "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff"):
        if not blocked(plan, (6, text, rng.choice(("TCP", "UDP")), case["port"], 50000)):
            return f"IPv6 {text} is not blocked"
    return None


# --- Single functions of the watcher and of Test-ProxyState --------------------------------------

FUNCTION_DRIVER = r"""
function Get-Source([string]$File, [string[]]$Names) {
    $tree = [Management.Automation.Language.Parser]::ParseFile((Join-Path $PSScriptRoot $File), [ref]$null, [ref]$null)
    @(foreach ($n in $Names) {
        $found = @($tree.FindAll({ param($x) $x -is [Management.Automation.Language.FunctionDefinitionAst] -and $x.Name -eq $n }, $true))
        if ($found.Count -ne 1) { throw "function $n in $File" }
        $found[0].Extent.Text
    }) -join "`n"
}
$TunnelAlias = ''; $AddressFamily = 'any'
$tunnelPattern = $tunnelRegex = [regex]::Match([IO.File]::ReadAllText((Join-Path $PSScriptRoot 'watch.ps1')), "(?m)^\`$tunnelPattern = '(.+)'").Groups[1].Value
if (-not $tunnelPattern) { throw 'no tunnel pattern' }
. ([scriptblock]::Create((Get-Source 'watch.ps1' 'Test-NonPublicIpHost', 'Assert-PortalProbeUrl', 'Get-GuardObservation', 'Get-UpstreamNetworkState', 'Get-AdapterIndexSafe', 'ConvertTo-WatcherTime')))
$routeChecks = @(foreach ($f in 'kill.ps1', 'lan.ps1', 'state.ps1') { [scriptblock]::Create((Get-Source $f 'Test-ActiveTunnelRoutePresent') + "`nTest-ActiveTunnelRoutePresent") })
$probeUrl = [scriptblock]::Create((Get-Source 'state.ps1' 'Test-NonPublicIpHost', 'Assert-ProbeUrl') + "`nAssert-ProbeUrl `$args[0]")
function Read-NetCimQuery([scriptblock]$Query) { & $Query }
function Get-NetAdapter { param([switch]$IncludeHidden) $global:case.adapters }
function Get-NetRoute { param($PolicyStore) $global:case.routes }
function Get-NetIPAddress { param($InterfaceIndex, $AddressFamily) }
function Invoke-WlanInterfaceQuery { $global:case.wlan }
foreach ($c in $In.cases) {
    $global:case = $c
    switch ($c.kind) {
        'url' {
            $a = try { [void](Assert-PortalProbeUrl "http://$($c.host)/x"); $true } catch { $false }
            $b = try { & $probeUrl "https://$($c.host)/x"; $true } catch { $false }
            $Out.Add(@($a, $b))
        }
        'route' { $o = Get-GuardObservation; $Out.Add(@(@($routeChecks | ForEach-Object { & $_ }) + @($o.TunnelActive, $o.Issue))) }
        'time' { $Out.Add(@((ConvertTo-WatcherTime ($c.json | ConvertFrom-Json).expiresAt).ToUnixTimeMilliseconds())) }
        'wlan' { $Out.Add(@((Get-UpstreamNetworkState -Table $c.routes -AllTunnelIndexes @()).HasWlan)) }
    }
}
"""
NOT_PUBLIC = [ip_network(n) for n in (
    "0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16", "198.18.0.0/15",
    "224.0.0.0/3", "::/127", "fc00::/7", "fe80::/10", "fec0::/10", "ff00::/8")]
V4_DEFAULT, V6_DEFAULT = ({"0.0.0.0/0"}, {"0.0.0.0/1", "128.0.0.0/1"}), ({"::/0"}, {"2000::/3"}, {"::/1", "8000::/1"})
WIFI_ROUTE = dict(InterfaceIndex=12, InterfaceAlias="Wi-Fi", DestinationPrefix="0.0.0.0/0", NextHop="192.0.2.1", State="Alive")


def run_functions(cases):
    names = {"watch.ps1": "Watch-WindowsTunnelGuard.ps1", "kill.ps1": KILL, "lan.ps1": LAN, "state.ps1": "Test-ProxyState.ps1"}
    return run_powershell(FUNCTION_DRIVER, {"cases": cases}, [(k, (ROOT / v).read_text(encoding="utf-8-sig")) for k, v in names.items()])


def is_public(address):
    return not any(address.version == net.version and address in net for net in NOT_PUBLIC)


def random_address(rng):
    """Mostly the first, last and neighbouring addresses of the special ranges."""
    if rng.random() < .25:
        return ip_address(0x2001 << 112 | rng.getrandbits(100)) if rng.random() < .5 else ip_address(rng.getrandbits(32))
    net = rng.choice(NOT_PUBLIC)
    value = int(rng.choice((net[0], net[-1]))) + rng.choice((-1, 0, 1))
    address = (ip_address if net.version == 4 else IPv6Address)(min(max(value, 0), 2**net.max_prefixlen - 1))
    return ip_address("8.8.8.8") if net.version == 6 and getattr(address, "ipv4_mapped", None) else address


def url_case(rng):
    address = random_address(rng)
    if address.version == 4:
        n = int(address)
        host = rng.choice((str(address), str(address), str(n), hex(n), ".".join(f"0x{b:x}" for b in address.packed)))
    else:
        host = f"[{rng.choice((str(address), address.exploded, str(address).upper()))}]"
    return dict(kind="url", host=host, want=is_public(address))


def route_case(rng):
    adapters = [dict(Name="Wi-Fi", InterfaceDescription="Wireless", InterfaceIndex=12, ifIndex=12, Status="Up", HardwareInterface=True)]
    for index in range(20, 20 + rng.randint(0, 3)):
        adapters.append(dict(Name=f"{rng.choice(('wintun', 'tun', 'xray_tun', 'vEthernet x'))}{index}", InterfaceDescription="Virtual", InterfaceIndex=index,
                             ifIndex=index, Status=rng.choice(("Up", "Up", "Up", "Disconnected")), HardwareInterface=rng.random() < .1))
    routes, whole = [WIFI_ROUTE], V4_DEFAULT + V6_DEFAULT
    for adapter in adapters:
        prefixes = rng.choice((set(), {"10.0.0.0/8"}, {"0.0.0.0/1"}, {"128.0.0.0/1"}, {"::/1"}, {"8000::/1"}, {"0.0.0.0/1", "8000::/1"}, *whole, *whole)) if adapter["ifIndex"] > 12 else set()
        routes += [dict(InterfaceIndex=adapter["ifIndex"], InterfaceAlias=adapter["Name"], DestinationPrefix=prefix, NextHop="::",
                        State="Dead" if rng.random() < .1 else "Alive") for prefix in sorted(prefixes)]
    return dict(kind="route", adapters=adapters, routes=routes, wlan=[])


def time_case(rng):
    moment = datetime(2026, rng.randint(1, 12), rng.randint(1, 28), rng.randint(0, 23), rng.randint(0, 59), rng.randint(0, 59), tzinfo=timezone.utc)
    offset = rng.choice((None, 0, 480, -330, 840, -720))
    local = moment + timedelta(minutes=offset or 0)
    zone = rng.choice(("", "Z")) if offset is None else f"{'-' if offset < 0 else '+'}{abs(offset)//60:02}:{abs(offset)%60:02}"
    text = local.strftime("%Y-%m-%dT%H:%M:%S") + rng.choice(("", ".5", ".1230000")) + zone
    extra = 500 if ".5" in text else 123 if ".123" in text else 0
    return dict(kind="time", json=json.dumps(dict(expiresAt=text)), want=int(moment.timestamp())*1000 + extra)


def wlan_case(rng):
    yes = ("connected", "已连接", "已連線", "已連接")
    value = rng.choice((*yes, "disconnected", "disconnecting", "not connected", "已断开连接", "未连接", "正在连接", "已中斷連線", "未連線", "authenticating", ""))
    line = f"{' ' * rng.randint(0, 6)}{rng.choice(('State', '状态', '狀態'))}{' ' * rng.randint(0, 9)}{rng.choice((':', '：'))} {value}{' ' * rng.randint(0, 2)}"
    return dict(kind="wlan", routes=[WIFI_ROUTE], want=value in yes, wlan=["", "    Name     : Wi-Fi", "    SSID     : connected", line, "    已连接    : 状态"])


def active_tunnels(case):
    active = []
    for a in case["adapters"]:
        if "tun" in a["Name"] and a["Status"] == "Up" and not a["HardwareInterface"]:
            have = {r["DestinationPrefix"] for r in case["routes"] if r["InterfaceIndex"] == a["ifIndex"] and r["State"] != "Dead"}
            active += [a["Name"]] if any(need <= have for need in V4_DEFAULT + V6_DEFAULT) else []
    return active


def judge_function(case, got):
    if case["kind"] == "route":
        active = active_tunnels(case)
        if got[:3] != [bool(active)] * 3:
            return f"tunnel route checks say {got[:3]}, tunnels with a default route: {active}"
        want = [None, "multiple-tunnel-routes"] if len(active) > 1 else [bool(active), ""]
        return None if got[3:] == want else f"the watcher sees {got[3:]}, expected {want}"
    want = [case["want"]] * len(got)
    return None if got == want else f"{case['kind']}: got {got}, expected {want}"


# --- leak-check.html -----------------------------------------------------------------------------

LEAK_LOGIC = (ROOT / "leak-check.html").read_text(encoding="utf-8").split("/* LOGIC-START", 1)[1].split("*/", 1)[1].split("/* LOGIC-END */", 1)[0]
NODE_LEAK = LEAK_LOGIC + r"""
const data = JSON.parse(require("fs").readFileSync(0, "utf8"));
const list = (x) => x.map(parseIp).filter(Boolean);
process.stdout.write(JSON.stringify({
  ips: data.ips.map(parseIp),
  cards: data.seen.map((s) => judge({...s, web: list(s.web), rtc: list(s.rtc), real: list(s.real)}))
}));
"""


def random_ip_text(rng):
    address = random_address(rng)
    text = rng.choice((str(address), address.exploded if address.version == 6 else str(address)))
    if rng.random() < .5:
        return text
    at = rng.randrange(len(text))
    return rng.choice((text[:at] + rng.choice(":.0gf9 ") + text[at:], text[:at] + text[at+1:], text + "::", text.replace(":", "::", 1), "[" + text + "]", text.upper(), " " + text + " "))


def expected_ip(text):
    clean = text.strip()
    clean = clean[1:] if clean.startswith("[") else clean
    clean = clean[:-1] if clean.endswith("]") else clean
    if re.fullmatch(r"[0-9]{1,3}(\.[0-9]{1,3}){3}", clean):
        clean = ".".join(str(int(part)) for part in clean.split("."))  # the page reads 09 as 9; nothing forbids it
    try:
        address = ip_address(clean)
    except ValueError:
        return None
    if not is_public(address) or address.version == 6 and address not in ip_network("2000::/3"):
        return None
    return address.version, int(address) if address.version == 4 else int(address) >> 64


def seen_problem(seen, cards):
    """Green must be earned: no address of the user, nothing unexplained, nothing unmeasured."""
    web, rtc, real = ({expected_ip(x) for x in seen[k]} for k in ("web", "rtc", "real"))
    about_rtc = [c["level"] for c in cards if "WebRTC" in c["title"]]
    about_web = [c["level"] for c in cards if "WebRTC" not in c["title"]]
    if len(about_rtc) != 1 or len(about_web) != 1 or [c["level"] for c in cards] != sorted((c["level"] for c in cards), key=("bad", "warn", "good").index):
        return "expected one web card and one WebRTC card, worst first"
    if (about_web == ["bad"]) != bool(web & real) or web & real and about_rtc == ["good"] and rtc:
        return "the web card does not match the recorded address"
    if about_web == ["good"] and not (web and {v for v, _ in web} <= {v for v, _ in real}):
        return "the web card is green without a record to compare with"
    if rtc & real and about_rtc != ["bad"] or web and rtc - web - real and about_rtc != ["bad"]:
        return "WebRTC showed another address but the card is not red"
    if about_rtc == ["good"] and not rtc <= web:
        return "the WebRTC card is green with an unexplained address"
    if about_rtc == ["good"] and not rtc and not seen["rtcOff"] and (seen["rtcFailed"] or seen["rtcHost"] or seen["rtcTimedOut"]):
        return "the WebRTC card is green although nothing was measured"
    return None


# --- Tests ---------------------------------------------------------------------------------------

@unittest.skipUnless(SHELL, "PowerShell executable unavailable")
class WatcherInvariants(unittest.TestCase):
    def sample(self, make, count):
        rng = random.Random(f"{SEED}-{self.id().rsplit('.', 1)[-1]}")
        return [make(rng) for _ in range(count * SCALE)]

    def test_random_event_sequences(self):
        """Armed is never claimed for rules that are off (430bdf9, 19f9ba1); rules switched off by hand stay off
        (07c9f94); an opening of the kill switch ends and leaves a record (e0220d9, 56578e8); a failed read opens
        nothing (f3c8721); the grace period, foreign rules and the exit rules hold.
        """
        assert_holds(self, run_watcher, judge_watch, [*corner_watches(), *self.sample(random_watch, 10)], smaller_watch)

    def test_random_sync_once_sequences(self):
        """A one-shot pause leaves a dated record, and a later run ends it on time, never early (e0220d9)."""
        assert_holds(self, run_once, judge_once, [*corner_onces(), *self.sample(random_once, 3)], smaller_once)


@unittest.skipUnless(SHELL, "PowerShell executable unavailable")
class RuleScriptInvariants(unittest.TestCase):
    sample = WatcherInvariants.sample

    def test_random_lifecycle_with_failing_cmdlets(self):
        cases, seen = [*corner_lifecycles(), *self.sample(random_lifecycle, 10)], set()

        def run(batch):
            results = run_lifecycle(batch)
            seen.update(step["status"] for result in results for step in result)
            return results
        assert_holds(self, run, judge_lifecycle, cases, smaller_lifecycle)
        # The batch is only worth something if it reached the real outcomes.
        self.assertLessEqual({"installed", "suspended", "resumed", "removed", "not-installed"}, seen)

    def test_resume_waits_for_one_watch_poll_then_checks_the_tunnel(self):
        # Keep the real Resume deadline. The separate holder releases after one second.
        # The existing busy cases hold until completion and must time out unchanged.
        cases = list(corner_lifecycles())
        for case in cases:
            case["steps"] = [dict(action=action, event=event, where=where, fault=None)
                             for action, event, where in (("Install", "", ""), ("Suspend", "", ""),
                                                          ("Resume", "watch-poll", "half-tunnel"),
                                                          ("Resume", "watch-poll", "tunnel"))]
        results = run_manage(LIFECYCLE_DRIVER, cases, shorten_timeout=False)
        self.assertEqual(len(results), len(cases))
        for case, result in zip(cases, results):
            with self.subTest(script=case["script"]):
                self.assertIsNone(judge_lifecycle(case, result))
                self.assertEqual([step["status"] for step in result],
                                 ["installed", "suspended", "deferred-no-tunnel", "resumed"])
                self.assertEqual(result[2]["before"], result[2]["after"])
                self.assertTrue(result[3]["armed"])

    def test_status_notices_every_changed_field_and_no_other_spelling(self):
        """Generalises b4cf951: what Windows reads back is compared by meaning."""
        rng, cases = random.Random(SEED), []
        for script in (KILL, LAN):
            changes = [{k: v} for k, v in KILL_CHANGES.items()] + SECURITY_CHANGES + (LAN_CHANGES if script == LAN else [])
            cases += [(match_case(script, change, rng.randrange(20)), False) for change in changes]
            cases += [(match_case(script), True)]
        cases += [(match_case(KILL, respell=windows_spelling(rng)), True) for _ in range(2 * SCALE)]
        for (case, want), got in zip(cases, run_match([c for c, _ in cases])):
            self.assertIsNone(got["error"])
            self.assertIs(got["match"], want, f"seed={SEED} {case['script']}: {[(r, r['change']) for r in case['rules'] if r['change']] or case['rules']}")

    def test_plans_agree_and_let_only_the_upstream_out(self):
        rng = random.Random(SEED)
        cases = [random_plan(rng) for _ in range(70 * SCALE)]
        previews = run_manage(PREVIEW_DRIVER, [dict(script=KILL, params=dict(
            InterfaceAlias=c["aliases"], UpstreamAddress=c["up"], UpstreamPort=c["port"], UpstreamProtocol=c["proto"], **({"DhcpServer": c["dhcp"]} if c["dhcp"] else {}))) for c in cases])
        pages = run_node(NODE_PLANS, {"app": str(ROOT / "docs" / "app.js"), "cases": cases}) if NODE else [None] * len(cases)
        accepted, commands = 0, []
        for case, preview, page in zip(cases, previews, pages):
            label = f"seed={SEED} {case}"
            try:
                want = build_kill_switch.build_plan(case["aliases"], case["up"], case["port"], case["proto"], case["dhcp"])
            except ValueError:
                want = None
            self.assertEqual(want is None, preview["error"] is not None, f"{label}: {preview['error']}")
            if page:
                self.assertEqual(want is None, "error" in page, f"{label}: {page.get('error')}")
            if want is None:
                continue
            accepted += 1
            self.assertEqual(preview["said"]["Rules"], want["Rules"], label)
            self.assertCountEqual(preview["said"]["InterfaceAliases"], want["InterfaceAliases"], label)
            self.assertIsNone(plan_problem(case, want, rng), label)
            if page:
                self.assertEqual(page["plan"]["Rules"], want["Rules"], label)
                text = page["cmd"]
                commands.append((case, text[text.index("$settings = @{"):text.index("\n}", text.index("$settings = @{"))+2]))
        self.assertGreater(accepted, len(cases) // 4)
        # The command the page prints must carry exactly these values into PowerShell.
        for (case, _), got in zip(commands, run_powershell(SETTINGS_DRIVER, {"cases": [c for _, c in commands]}) if commands else ()):
            self.assertCountEqual(got["InterfaceAlias"], case["aliases"], f"seed={SEED} {case}")
            self.assertEqual((got["UpstreamAddress"], got["UpstreamPort"], got["UpstreamProtocol"]), (case["up"], case["port"], case["proto"]))
            self.assertEqual(set(got.get("DhcpServer") or ()), set(case["dhcp"]))

    def test_excluded_values_leave_the_same_ranges_as_the_python_planner(self):
        """These ranges become firewall rules. This comparison does not need Windows."""
        rng, cases = random.Random(SEED), []
        for ipv4, end in ((False, 65535), (True, 2**32 - 1)):
            start = 0 if ipv4 else 1
            sets = [[], [start], [end], [start, end], [start, start + 1], [end - 1, end], [end, start + 2, start, start + 2],
                    [443], [443, 445], [443, 444], [0]]
            for _ in range(60 * SCALE):
                near = rng.randint(start, end)
                sets.append([rng.choice((rng.randint(start, end), near, min(near + 1, end), min(near + 2, end), start, end))
                             for _ in range(rng.randint(1, 6))])
            cases += [dict(start=start, end=end, without=values, ipv4=ipv4) for values in sets]
        for case, got in zip(cases, run_powershell(RANGE_DRIVER, {"cases": cases}, [("kill.ps1", (ROOT / KILL).read_text(encoding="utf-8-sig"))]), strict=True):
            render = (lambda n: str(ip_address(n))) if case["ipv4"] else str
            want = build_kill_switch._ranges(case["start"], case["end"], sorted(set(case["without"])), render)
            self.assertEqual(got, want, f"seed={SEED} {case}")

    def test_kill_switch_suspend_results_keep_their_fields(self):
        names = sorted(KILL_SET)
        group, owner = OWNERS[KILL]
        cases = [dict(script=KILL, group=group, owner=owner, where=where, rules=[dict(name=n, on=n in on) for n in names] if on is not None else [])
                 for where, on in (("", None), ("", ()), ("", names), ("", names[:1]), ("race", names))]
        # In the last case another program deletes each rule right after it was switched off.
        want = [("not-installed", "not-installed", [], 0), ("already-suspended", "suspended", [], 12), ("suspended", "suspended", names, 12),
                ("suspended", "suspended", names[:1], 12), ("not-installed", "not-installed", [], 0)]
        for (status, guard, suspended, count), got in zip(want, run_manage(SUSPEND_DRIVER, cases), strict=True):
            self.assertIsNone(got["error"])
            said = got["said"]
            self.assertEqual(list(said), ["Status", "GuardState", "SuspendedRules", "OwnedRuleCount", "LogPath"])
            self.assertEqual((said["Status"], said["GuardState"], sorted(said["SuspendedRules"]), said["OwnedRuleCount"]), (status, guard, suspended, count))
            self.assertTrue(said["LogPath"])

    def test_addresses_routes_times_and_wlan_states(self):
        """Probe URLs never point inside; split defaults of two tunnels are never joined; a time without a zone
        is UTC (e0220d9); only the connected states of each language count as connected (56578e8).
        """
        rng = random.Random(SEED)
        cases = [make(rng) for make, n in ((url_case, 100), (route_case, 60), (time_case, 40), (wlan_case, 40)) for _ in range(n * SCALE)]
        # The routes are only worth something if they show no, one and several tunnels.
        self.assertLessEqual({0, 1, 2}, {len(active_tunnels(c)) for c in cases if c["kind"] == "route"})
        assert_holds(self, run_functions, judge_function, cases)


@unittest.skipUnless(NODE, "Node.js unavailable")
class PageInvariants(unittest.TestCase):
    def test_leak_page_never_turns_green_without_evidence(self):
        """Generalises ef4f7d6: an address that was not compared, or a check that did not run, is not a pass."""
        rng = random.Random(SEED)
        ips = [random_ip_text(rng) for _ in range(1500 * SCALE)]
        pool = ("45.1.1.1", "45.1.1.2", "2001:4860::1", "2001:4860::2", "2001:4860:0:1::1", "8.8.8.8")
        seen = [dict({k: rng.sample(pool, rng.choice((0, 1, 1, 2))) for k in ("web", "rtc", "real")},
                     **{k: rng.random() < .25 for k in ("rtcOff", "rtcFailed", "rtcHost", "rtcTimedOut")}) for _ in range(1500 * SCALE)]
        for case in seen:
            case["rtc"] = [] if case["rtcOff"] else case["rtc"]  # without WebRTC there is no WebRTC address
        got = run_node(NODE_LEAK, {"ips": ips, "seen": seen})
        for text, result in zip(ips, got["ips"]):
            found = None
            if result:
                part = [int(x, 16) for x in result["key"].split(":")] if result["v"] == 6 else None
                found = (6, sum(x << 16*(3-i) for i, x in enumerate(part))) if part else (4, int(ip_address(result["key"])))
            self.assertEqual(found, expected_ip(text), f"seed={SEED} {text!r}")
        for case, cards in zip(seen, got["cards"]):
            self.assertIsNone(seen_problem(case, cards), f"seed={SEED} {case} {cards}")

    def test_page_exports_what_python_exports(self):
        flags = ("external_first_xray", "global_proxy", "claude_ecosystem")
        cases = [(name, dict(zip(flags, bits))) for name in ("v2rayn", "v2rayng", "clash", "singbox", " V2rayN ", "CLASH", "surge", "")
                 for bits in product_of((False, True), repeat=3)]
        script = """const d = JSON.parse(require("fs").readFileSync(0, "utf8")), app = require(d.app);
process.stdout.write(JSON.stringify(d.cases.map(([f, o]) => { try { const r = app.exportClientRules(f, {externalFirstXray: o.external_first_xray, globalProxy: o.global_proxy, claudeEcosystem: o.claude_ecosystem}); return [r.content, r.ext]; } catch (e) { return null; } })));"""
        for (name, options), got in zip(cases, run_node(script, {"app": str(ROOT / "docs" / "app.js"), "cases": cases})):
            try:
                want = list(build_routing.export_client_rules(name, **options))
            except ValueError:
                want = None
            if name:  # the page reads an empty format as its default
                self.assertEqual(got, want, (name, options))


@unittest.skipUnless(SHELL, "PowerShell executable unavailable")
class KnownCounterexamples(unittest.TestCase):
    """Regressions replayed alongside known-good controls in the same PowerShell process."""
    @classmethod
    def setUpClass(cls):
        portal, one_rule_set = check(probe="302"), dict(lan="absent", poll=10, grace=0, portal=False)
        login = [check(probe="302", hand=["pause:5"]), portal]  # a pause to log in; the portal is still there when it ends
        calm = [check(), check(), check()]  # the LAN DNS rules are on from the third check
        cls.cases = dict(
            clock=watch_case(login + [check(probe="302", extra=-3600)] + [portal] * 8),
            clock_control=watch_case(login + [portal] * 9),
            skewed_sleep=watch_case(calm + [check(extra=300, wall=-300)] + [check()] * 2, portal=False),
            bounce=watch_case([check(tun="none", probe="302"), check(net="B", tun="none", fail="rules"),
                               check(tun="none", probe="302"), check(tun="none", probe="302")], grace=0),
            forward=watch_case([check(), check(wall=10), check(), check()], grace=15),
            write_retry=watch_case([check(hand=["pause:60"], fail="record"), check(), check()]),
            unknown_exit=watch_case([check(), check(tun="both", fail="rules")], grace=0, portal=False),
            switch_retry=watch_case([check(), check(net="B", tun="none", fail="rules"),
                                     check(net="B", tun="none", probe="302"), check(net="B")], grace=0),
            login_retry=watch_case([check(tun="none", probe="302"), check(tun="none", fail="route")]
                                   + [check(tun="none", probe="302")] * 6, grace=0),
            login_cleared=watch_case([check(tun="none", probe="302"), check(tun="none", fail="route"),
                                      check(tun="none", probe="000")], grace=0),
            card=watch_case([check(), check(extra=-3600), check(hand=["nic:"])] + [check()] * 7, **one_rule_set),
            card_control=watch_case([check(), check(), check(hand=["nic:"])] + [check()] * 7, **one_rule_set),
            resume=watch_case([check(hand=["pause:60"]), check(hand=["resume:K"])]),
            resume_control=watch_case([check(hand=["pause:60"]), check()]),
            own_pause=watch_case([check(), check(hand=["foreign:K", "foreign:L", "pause:5"]),
                                  check(hand=["unforeign:K", "unforeign:L"])], grace=0, portal=False),
            adapter_error=watch_case([check(fail="adapter"), check(hand=["off:L"]), check(), check()]),
            blind=watch_case([check(tun="both"), check(hand=["off:L"]), check(), check()]),
            foreign=watch_case(calm + [check(hand=["foreign:L"]), check(hand=["off:L"]), check(hand=["unforeign:L"])]),
            offline=watch_case([check(net="none", tun="none"), check(hand=["off:K"]), check()]),
            one_by_one=watch_case(calm + [check(hand=["oneoff:L"]), check(), check(hand=["oneoff:L"])]),
            one_by_one_control=watch_case(calm + [check(hand=["oneoff:L"]), check(), check(), check(hand=["oneoff:L"])]),
            off_control=watch_case(calm + [check(hand=["off:L"]), check(), check(), check()]),
            grace=watch_case(calm + [check(net="B", fail="rules"), check(net="B", fail="route"), check(net="B")]),
            after_pause=watch_case([check(hand=["pause:5"]), check(fail="rules"), *[check(fail="route")] * 2, check()], grace=15),
            after_pause_control=watch_case([check(hand=["pause:5"]), check(), *[check(fail="route")] * 2, check()], grace=15),
            grace_control=watch_case(calm + [check(net="B")]))
        cls.results = dict(zip(cls.cases, run_watcher(list(cls.cases.values()))))
        user = {"LocalUser": "D:(A;;CC;;;S-1-5-18)"}
        cls.match = [r["match"] for r in run_match([match_case(KILL, user), match_case(LAN, user), match_case(KILL)])]
        cls.urls = run_functions([dict(kind="url", host=h) for h in ("[::ffff:192.168.1.1]", "192.168.1.1", "[2001:4860::1]")])
        for name, result in cls.results.items():
            problem = judge_watch(cls.cases[name], result) if name.endswith("control") else result["problem"]
            if problem:
                raise AssertionError(f"{name}: {problem}")
        if not KILL_SET <= cls.on("clock_control", 10) or cls.match[1:] != [False, True] or cls.urls[1:] != [[False] * 2, [True] * 2]:
            raise AssertionError("a control case failed")

    @classmethod
    def on(cls, name, index):
        return set(cls.results[name]["checks"][index]["on"])

    def assert_fine(self, name):
        self.assertIsNone(judge_watch(self.cases[name], self.results[name]))

    def test_elapsed_gap_restarts_grace_even_when_the_wall_clock_masks_sleep(self):
        self.assert_fine("skewed_sleep")
        self.assertLessEqual(LAN_SET, self.on("skewed_sleep", 2))
        for index in (3, 4):
            self.assertTrue(LAN_SET.isdisjoint(self.on("skewed_sleep", index)))
        self.assertLessEqual(LAN_SET, self.on("skewed_sleep", 5))

    def test_failed_handoff_then_return_rechecks_the_confirmed_portal(self):
        self.assert_fine("bounce")
        checks = self.results["bounce"]["checks"]
        self.assertFalse(checks[1]["probed"])
        for index in (2, 3):
            self.assertTrue(checks[index]["probed"])
            self.assertTrue(checks[index]["recordLive"])
            self.assertTrue(KILL_SET.isdisjoint(self.on("bounce", index)))

    def test_forward_clock_correction_cannot_shorten_grace(self):
        self.assert_fine("forward")
        for index in range(3):
            self.assertTrue(LAN_SET.isdisjoint(self.on("forward", index)))
        self.assertLessEqual(LAN_SET, self.on("forward", 3))

    def test_failed_record_write_is_retried_next_poll(self):
        first, second, third, end = self.results["write_retry"]["checks"]
        self.assertFalse(first["record"])
        self.assertTrue(second["recordLive"])
        self.assertTrue(third["recordLive"])
        self.assertFalse(second["calls"])
        self.assertTrue(KILL_SET.isdisjoint(self.on("write_retry", 1)))
        self.assertFalse(end["record"])
        self.assertLessEqual(KILL_SET, set(end["on"]))

    def test_unknown_inventory_survives_a_simultaneous_sync_failure_on_exit(self):
        self.assert_fine("unknown_exit")
        self.assertTrue(any(json.loads(line)["Event"] == "iteration-failed"
                            for line in self.results["unknown_exit"]["log"]))
        self.assertLessEqual(LAN_SET, self.on("unknown_exit", -1))
        self.assertFalse(self.results["unknown_exit"]["checks"][-1]["calls"])

    def test_failed_handoff_retries_the_new_network_probe_without_a_tunnel(self):
        self.assert_fine("switch_retry")
        self.assertTrue(KILL_SET.isdisjoint(self.on("switch_retry", 2)))
        self.assertTrue(self.results["switch_retry"]["checks"][2]["recordLive"])
        self.assertLessEqual(KILL_SET | LAN_SET, self.on("switch_retry", 3))

    def test_portal_recheck_after_unknown_requires_fresh_evidence_and_keeps_original_deadline(self):
        self.assert_fine("login_cleared")
        self.assertLessEqual(KILL_SET, self.on("login_cleared", 2))
        self.assert_fine("login_retry")
        self.assertLessEqual(KILL_SET, self.on("login_retry", 1))
        for index in range(2, 6):
            self.assertTrue(KILL_SET.isdisjoint(self.on("login_retry", index)))
            self.assertTrue(self.results["login_retry"]["checks"][index]["recordLive"])
        for index in (6, 7):
            self.assertLessEqual(KILL_SET, self.on("login_retry", index))

    def test_two_hours_of_watching_recover_after_network_changes(self):
        # Run the actual Watch loop with a virtual clock and a fresh rule inventory per poll.
        samples = [check() for _ in range(121)]
        samples[20] = check(extra=-3600)
        samples[40] = check(fail="route")
        samples[60] = check(tun="none")
        samples[80] = check(hand=["pause:60"])
        samples[100] = check(extra=3600)
        case = watch_case(samples, poll=60, grace=15, portal=False)
        result, = run_watcher([case])
        self.assertIsNone(judge_watch(case, result))
        for index, step in enumerate(result["checks"][:-1]):
            if index != 80:
                self.assertLessEqual(KILL_SET, set(step["on"]), index)
            if index in {0, 20, 60, 61, 80, 81, 100}:
                self.assertTrue(LAN_SET.isdisjoint(step["on"]), index)
            else:
                self.assertLessEqual(LAN_SET, set(step["on"]), index)

    def test_portal_suspension_ends_after_the_clock_was_set_back(self):
        # Regression: the age of the suspension is taken from the wall clock, so after a step back of one hour
        # the kill switch stays open for an hour more instead of -PortalSuspendMaxSeconds (30 s here).
        self.assert_fine("clock")
        self.assertTrue(KILL_SET.isdisjoint(self.on("clock", 6)))
        self.assertLessEqual(KILL_SET, self.on("clock", 7))  # exactly 30 s after entry
        self.assertLessEqual(KILL_SET, self.on("clock", 10))  # 45 s of real time after the portal was seen

    def test_a_new_network_card_is_noticed_after_the_clock_was_set_back(self):
        # Regression: the next full look at the rules is due at a wall-clock time, so after a step back of one
        # hour the watcher says Armed for an hour more although a card without rules is in use. Only
        # when nothing else changes: with the LAN DNS rules installed the restarted grace period hides it.
        self.assert_fine("card")

    def test_record_is_written_again_after_resume_during_a_pause(self):
        # Regression: Resume deletes the record, the watcher opens the kill switch again for the same pause,
        # but writes no new record for up to 150 s. If it is killed in that time, no later run knows
        # that it must re-arm.
        self.assert_fine("resume")

    def test_rules_switched_off_while_the_network_is_unreadable_stay_off(self):
        # Regression: until its first readable check the watcher has not noted that the rules were on,
        # so switching them off by hand is not recognised and they come on again.
        self.assert_fine("blind")
        self.assert_fine("adapter_error")

    def test_kill_switch_switched_off_while_the_computer_is_offline_stays_off(self):
        # Regression: the same for the kill switch when the watcher starts without any network.
        self.assert_fine("offline")

    def test_every_partial_switch_off_gets_one_check_of_patience(self):
        # Regression: after a repair the watcher still remembers the repaired rule as off, so when the same
        # rule is the first of the next switch-off it is switched on at once instead of a check later.
        self.assert_fine("one_by_one")

    def test_rules_switched_off_while_a_foreign_rule_exists_stay_off(self):
        # Regression: a foreign rule in the group makes the watcher forget that the rules were on.
        self.assert_fine("foreign")
        self.assert_fine("own_pause")
        self.assertLessEqual(KILL_SET | LAN_SET, self.on("own_pause", 2))

    def test_unreadable_checks_do_not_count_as_grace_on_a_new_network(self):
        # Regression: when the check that sees the new network fails later on, the state is still Armed, so the
        # unreadable check after it does not restart the grace period. The DNS rules stay on throughout.
        # Needs -GraceSeconds 10 or a longer poll: with 15 s and 5 s the gap limit restarts the wait.
        self.assert_fine("grace")

    def test_unreadable_checks_do_not_count_as_grace_after_a_pause(self):
        # Regression: the same gap in the code after a pause or a time offline, here with the default times:
        # the rules come on at the first check that can read the network again.
        self.assert_fine("after_pause")

    def test_kill_switch_status_notices_a_rule_limited_to_one_user(self):
        # Regression: Test-RulesMatch of the kill switch does not read the security filter (the LAN DNS guard
        # does), so a rule that blocks only one account still matches the plan.
        self.assertIs(self.match[0], False)

    def test_probe_urls_reject_private_addresses_written_as_ipv6(self):
        # Regression: the IPv4 address inside ::ffff:a.b.c.d is not checked, in both scripts.
        self.assertEqual(self.urls[0], [False, False])
        hosts = ("[::ffff:c0a8:101]", "[::ffff:127.0.0.1]", "[::ffff:8.8.8.8]")
        self.assertEqual(run_functions([dict(kind="url", host=h) for h in hosts]),
                         [[False, False], [False, False], [True, True]])


if __name__ == "__main__":
    unittest.main()
