"""Offline Windows guard checks. Set HAVEN_TEST_SEED to replay another sequence."""

from datetime import datetime, timedelta, timezone
from ipaddress import IPv6Address, IPv6Network
import json
import os
import random
import re
import unittest
from unittest.mock import patch

import build_kill_switch
import test_tunnel_guard_watcher as watcher
import wifi_observation as wifi


SEED = int(os.environ.get("HAVEN_TEST_SEED", "1729"), 0)
LAN = "Manage-WindowsLanDnsGuard.ps1"
KILL = "Manage-WindowsKillSwitch.ps1"


def read_helpers(filename, *names):
    """Load just the named read-only functions into the existing watcher fixture."""
    source = (watcher.ROOT / filename).read_text(encoding="utf-8-sig")
    blocks = []
    for name in names:
        (block,) = re.findall(rf"^function {re.escape(name)} \{{.*?^\}}", source, re.M | re.S)
        blocks.append(block)
    return "\n".join(blocks) + "\n"


class AdapterProperties(unittest.TestCase):
    def test_ipv6_plan_partitions_the_address_space(self):
        # b4cf951: Windows requires two /1 prefixes even when IPv4 settings vary.
        rng = random.Random(SEED)
        for i in range(32):
            port = rng.choice([1, 65535, rng.randint(2, 65534)])
            servers = rng.sample(["192.168.1.1", "172.16.0.1"], rng.randrange(3))
            plan = build_kill_switch.build_plan(["fixture"], "10.0.0.7", port, rng.choice(["UDP", "TCP"]), servers)
            with self.subTest(seed=SEED, case=i):
                (rule,) = [r for r in plan["Rules"] if r["Name"].endswith("-IPv6")]
                networks = [IPv6Network(s) for s in rule["RemoteAddresses"]]
                self.assertEqual([n.prefixlen for n in networks], [1, 1])
                for value in [0, 2**127 - 1, 2**127, 2**128 - 1, rng.getrandbits(128)]:
                    self.assertEqual(sum(IPv6Address(value) in n for n in networks), 1)

    def test_windows_adapter_order_identity_and_unknown_status(self):
        # 01ab44c: compare the entire active set, including an adapter replaced at the same index.
        rng = random.Random(SEED)

        def read(level, row):
            alias, description, row.flags, row.oper_status, row.guid[0] = cards[row.index]
            row.alias[:len(alias)] = list(map(ord, alias))
            row.description[:len(description)] = list(map(ord, description))
            return 0

        def inventory():
            return [(index, "") for index in order]

        with patch.object(wifi, "_entry_reader", return_value=read), \
                patch.object(wifi.socket, "if_nameindex", side_effect=inventory), \
                patch.object(wifi, "_read", side_effect=AssertionError("unexpected system command")):
            for i in range(48):
                lan, first, second = order = rng.sample(range(1, 65536), 3)
                cards = {lan: ["Meta", "", 1, 1, 0], first: ["xray_tun", "", 0, 1, 1],
                         second: ["fixture", "Wintun Userspace Tunnel", 0, 1, 2]}
                changed = rng.choice((first, second))
                with self.subTest(seed=SEED, case=i, index=changed):
                    before = wifi._windows_native_token()
                    self.assertTrue(before)
                    rng.shuffle(order)
                    self.assertEqual(wifi._windows_native_token(), before)
                    cards[changed][4] += 1
                    self.assertNotEqual(wifi._windows_native_token(), before)
                    cards[changed][3] = rng.choice((3, 4, 5))
                    self.assertIsNone(wifi._windows_native_token())
                    cards[changed][3] = rng.choice((2, 6, 7))
                    remaining = wifi._windows_native_token()
                    self.assertTrue(remaining)
                    self.assertNotEqual(remaining, before)
                    cards[first][3] = cards[second][3] = 2
                    self.assertEqual(wifi._windows_native_token(), b"")
                    cards[lan][3] = 2
                    self.assertIsNone(wifi._windows_native_token())


@unittest.skipUnless(watcher.SHELL, "PowerShell is required for the mocked watcher")
class GuardProperties(unittest.TestCase):
    def check_batch(self, cases, script):
        # Run the real functions in one process, using the existing fake cmdlets.
        # Input is data, never interpolated into PowerShell. Exit before the watcher entry point.
        def write_cases(root):
            data = [inputs for inputs, _ in cases]
            (root / "cases.json").write_text(json.dumps({"cases": data}), encoding="utf-8")

        batch = r"""
$rows = (Get-Content -LiteralPath (Join-Path $LogDirectory 'cases.json') -Raw -Encoding UTF8 | ConvertFrom-Json).cases
""" + script + "\nexit 0\n"
        code, out, err, calls, _ = watcher.TunnelGuardWatcherTests().run_watcher(
            ["-Action", "Evaluate"], extra_mock=batch, setup=write_cases)
        self.assertEqual(code, 0, err)
        self.assertEqual(calls, [])
        actual = out.splitlines()
        self.assertEqual(len(actual), len(cases), err)
        for (inputs, expected), result in zip(cases, actual):
            with self.subTest(seed=SEED, inputs=inputs):
                self.assertEqual(json.loads(result), expected)

    def test_grace_boundary_and_probe_order(self):
        # 2f61b11: failed probes are inconclusive. A 204 takes precedence in either order.
        rng = random.Random(SEED)
        cases = []
        for grace in [0, 1, 15, 120] + rng.sample(range(2, 120), 20):
            codes = ["000", rng.choice(("000", "404", "503"))]
            if grace:
                cases.append(([grace, grace - 0.25, codes], ["Unknown", "Settling", 1, "Armed"]))
            cases.append(([grace, grace, codes], ["Unknown", "Armed", 0, "Armed"]))
            redirect = rng.choice(("200", "301", "302", "303", "307", "308"))
            pair = [redirect, "204"]
            rng.shuffle(pair)
            cases.append(([grace, grace + 0.25, pair], ["Open", "Armed", 0, "Armed"]))
            cases.append(([grace, grace, ["000", redirect]], ["Portal", "CaptivePortal", 0, "Suspended"]))
        self.check_batch(cases, r"""
foreach ($row in $rows) {
    $script:probeQueue.Clear()
    foreach ($code in $row[2]) { $script:probeQueue.Enqueue($code) }
    $portal = Test-CaptivePortal204 -ProbeUrls @('fixture-a', 'fixture-b')
    $d = Resolve-GuardDecision -HasUpstream $true -TunnelActive $true -ManageKillSwitch $true `
        -PauseActive $false -PortalStatus $portal -GraceSeconds ($row[0]) -SecondsSinceSettle ($row[1])
    ConvertTo-Json -Compress -InputObject @($portal, $d.State, $d.GraceSecondsRemaining, $d.DesiredKillSwitch)
}
""")

    def test_effective_status_requires_enforcement_even_with_idle_profiles(self):
        # 15590f8: CIM and display names can appear together, in any order.
        rng = random.Random(SEED)
        cases = [({}, False), ({"EnforcementStatus": []}, False)]
        for _ in range(32):
            idle = rng.choices(["ProfileInactive", "InactiveProfile", 5], k=rng.randint(1, 3))
            active = idle + [rng.choice(["Full", "Enforced", 1])]
            for states, ok in ((idle, False), (active, True), (active + ["InterfaceResolutionEmpty"], False)):
                rng.shuffle(states)
                cases.append(({"EnforcementStatus": states}, ok))
        self.check_batch(cases, read_helpers(LAN, "Test-RuleInForce") + r"""
foreach ($row in $rows) {
    ConvertTo-Json -Compress -InputObject (Test-RuleInForce -Rule $row)
}
""")

    def test_ip_interface_inventory_in_both_managers(self):
        # 893a456: only a successful, nonempty inventory can identify an unbound Up adapter.
        rng = random.Random(SEED)
        cases = []
        for _ in range(16):
            names = [f"NIC-{n}" for n in rng.sample(range(10, 99), 5)]
            cards = [{"Name": name, "Status": "Up" if i < 4 else "Disabled"} for i, name in enumerate(names)]
            rng.shuffle(cards)
            known = [names[0].lower(), names[1], names[1]]
            rng.shuffle(known)
            for inventory, expected in ((known, sorted(names[2:4])), ([], []), (None, [])):
                cases.append(({"cards": cards, "known": inventory}, expected))
        for source in (LAN, KILL):
            with self.subTest(source=source):
                self.check_batch(cases, read_helpers(source, "Get-AdaptersWithoutIpInterface") + r"""
function Get-NetIPInterface {
    if ($null -eq $row.known) { throw 'simulated inventory error' }
    foreach ($name in $row.known) { [pscustomobject]@{ InterfaceAlias = $name } }
}
foreach ($row in $rows) {
    $missing = @(Get-AdaptersWithoutIpInterface -Adapters $row.cards | Sort-Object)
    ConvertTo-Json -Compress -InputObject $missing
}
""")

    def test_record_owner_and_expiry_at_the_same_instant_in_different_zones(self):
        # ef46b7c, e0220d9: distinguish a missing owner from a foreign one and expire one-shot records at equality.
        rng = random.Random(SEED)
        now = datetime(2026, 12, 2, 12, tzinfo=timezone.utc)  # BASE_MOCKS.simNow
        cases = []
        for seconds in [-1, 0, 1] + rng.sample(range(-3600, 3601), 9):
            instant = now + timedelta(seconds=seconds)
            zone = timezone(timedelta(minutes=30 * rng.randint(-20, 24)))
            for expiry in (instant.astimezone(zone).isoformat(), instant.replace(tzinfo=None).isoformat()):
                for fields, foreign, stale in (({}, False, True), ({"owner": "another-app"}, True, False),
                                               ({"owner": "CPPEK-TunnelGuard-v1", "oneShot": True}, False, seconds <= 0)):
                    contents = json.dumps(dict(fields, expiresAt=expiry))
                    cases.append((contents, [True, foreign, seconds <= 0, stale]))
        self.check_batch(cases, r"""
function Test-RecordOwnerAlive { throw 'unexpected process lookup' }
$path = Join-Path $LogDirectory 'fixture.json'
foreach ($row in $rows) {
    [IO.File]::WriteAllText($path, $row)
    $record = Read-KillSwitchSuspensionRecord -Path $path
    ConvertTo-Json -Compress -InputObject @($record.Valid, $record.Foreign, $record.Expired, $record.Stale)
}
""")

    def test_unrelated_rules_stay_distinct_from_remaining_group_rules(self):
        # b4cf951: read the state after a simulated removal, without executing a removal.
        rng = random.Random(SEED)
        cases = []
        group = "CPPEK-KillSwitch-v1"
        for _ in range(24):
            names = [f"{group}-Extra-{n}" for n in rng.sample(range(10, 99), rng.randint(1, 5))]
            rules = [{"Name": name, "Group": "other"} for name in names]
            rules.extend([{"Name": "OtherMember", "Group": group}, {"Name": "Unrelated", "Group": "other"}])
            rng.shuffle(rules)
            cases.append((rules, {"state": "not-installed", "remaining": sorted(names) + ["OtherMember"]}))
        # Load the actual status dependency in both #18 and the newer manager.
        # Require one recognized implementation. A missing getter must fail the test.
        status = read_helpers(KILL, "Get-GuardStatus")
        (getter,) = re.findall(r"\b(Get-GuardStateFromRules|Get-GuardProtection)\b", status)
        helpers = read_helpers(KILL, "Get-PolicySet", "Test-OwnedRule", getter) + status
        self.check_batch(cases, helpers + r"""
$Group = $KillSwitchGroup
$KnownNames = $KillSwitchKnownNames
$Owner = $KillSwitchOwner
function Get-NetFirewallRule { param($PolicyStore) $script:fixtureRules }
function Get-CimInstance { throw 'no host information in fixture' }
foreach ($row in $rows) {
    $script:fixtureRules = $row
    $status = Get-GuardStatus -Plan $null
    ConvertTo-Json -Compress -InputObject @{state=$status.GuardState; remaining=$status.ForeignOrUnexpectedRules}
}
""")

    def test_path_or_log_failure_obeys_action_and_never_stops_watcher_logging_loop(self):
        # d059ca0 / 334f955 / f3c8721. Only the helper bodies are loaded.
        # No entry point, policy setter, file ACL or firewall change is invoked.
        rng = random.Random(SEED)
        cases = []
        for action in ("Install", "Resume", "Remove", "Suspend"):
            must_stop = action in ("Install", "Resume")
            for _ in range(6):
                cases.append(([action, f"fixture-{rng.getrandbits(48):x}"], [must_stop, must_stop, False]))
        rng.shuffle(cases)
        for source in (LAN, KILL):
            entry = (watcher.ROOT / source).read_text(encoding="utf-8-sig")
            call, = re.findall(r"^Assert-SafeElevatedScriptPath -WarnOnly:.*$", entry, re.M)
            helpers = read_helpers(source, "Assert-SafeElevatedScriptPath", "Write-GuardLog")
            with self.subTest(source=source):
                self.check_batch(cases, helpers + r"""
function Assert-UnlinkedLocalDirectory { param($Path, $Label) throw $row[1] }
function Test-Failure {
    param([string]$Action)
    $Group = $Owner = 'fixture'
    $pathFailed = $writeFailed = $watchFailed = $false
    $script:logPath = 'unused'
    $logWriter = [pscustomobject]@{}
    $logWriter | Add-Member -MemberType ScriptMethod -Name WriteLine -Value { throw [IO.IOException]::new('busy') }
    try { """ + call + r""" } catch { $pathFailed = $true }
    try { Write-GuardLog 'fixture' @{} } catch { $writeFailed = $true }
    try { Write-WatcherLog $logWriter 'fixture' @{} } catch { $watchFailed = $true }
    ConvertTo-Json -Compress -InputObject @($pathFailed, $writeFailed, $watchFailed)
}
foreach ($row in $rows) { Test-Failure -Action $row[0] }
""")

    def test_only_one_adapter_can_supply_both_route_halves(self):
        # 01ab44c: moving one half to another adapter must invalidate the pair.
        rng = random.Random(SEED)
        cases = []
        for family, pair in (("ipv4", ["0.0.0.0/1", "128.0.0.0/1"]), ("ipv6", ["::/1", "8000::/1"])):
            for _ in range(8):
                first, second = rng.sample(range(20, 1000), 2)
                adapters = [{"Name": name, "InterfaceIndex": index, "Status": "Up", "HardwareInterface": False}
                            for name, index in (("xray_tun", first), ("tailscale0", second))]
                rng.shuffle(adapters)
                for owners, expected in [([first, first], [True, ""]), ([first, second], [False, ""]),
                                         ([first, first, second, second], [None, "multiple-tunnel-routes"])]:
                    routes = [{"InterfaceIndex": index, "DestinationPrefix": pair[i % 2], "State": "Alive"}
                              for i, index in enumerate(owners)]
                    routes.append({"InterfaceIndex": first, "DestinationPrefix": pair[1], "State": "Dead"})
                    rng.shuffle(routes)
                    cases.append(([family, adapters, routes], expected))
        self.check_batch(cases, r"""
function Get-NetAdapter { param([switch]$IncludeHidden) $row[1] }
function Get-NetRoute { param($PolicyStore) $row[2] }
foreach ($row in $rows) {
    $AddressFamily = $row[0]
    $observation = Get-GuardObservation
    ConvertTo-Json -Compress -InputObject @($observation.TunnelActive, $observation.Issue)
}
""")

    def test_interrupted_grace_requires_a_fresh_stable_window(self):
        # 01ab44c, f3c8721: losing a reading mid-grace must restart the clock, even on the same Wi-Fi.
        rng = random.Random(SEED)
        period = rng.randint(2, 10)
        ticks = rng.randint(2, 5)
        errors = ["adapter-error", "route-error", "ip-error", "both"]
        rng.shuffle(errors)
        trace = []
        for error in errors:
            trace.append(("gone", "TunnelInactive"))
            trace.extend([("up", "Settling")] * rng.randint(1, ticks))
            trace.append((error, "ObservationUnknown"))
            for start in ("up", "wake", "switch", "replaced"):
                steady = "up" if start == "wake" else start
                trace.append((start, "Settling"))
                trace.extend([(steady, "Settling")] * (ticks - 1))
                trace.append((steady, "Armed"))

        def read_states(root):
            path = next(root.glob("CPPEK-TunnelGuard-*.jsonl"), None)
            if path is None:
                return {}  # Check the exit status and stderr before looking for transitions.
            log = path.read_text(encoding="utf-8")
            events = [json.loads(line) for line in log.splitlines()]
            self.assertNotIn("iteration-failed", [event["Event"] for event in events])
            return {event["Data"]["Iteration"]: event["Data"]["State"]
                    for event in events if event["Event"] == "state"}

        harness = watcher.TunnelGuardWatcherTests()
        code, _, err, calls, _ = harness.run_watcher(
            ["-Action", "Watch", "-GraceSeconds", str(period * ticks), "-PollIntervalSeconds", str(period),
             "-MaxIterations", str(len(trace)), "-KeepStateOnExit", "-ManageKillSwitch"],
            env_overrides={"WATCH_SCENARIO": ",".join(mode for mode, _ in trace)},
            after=read_states, extra_mock=harness.TUN_SCENARIO + r"""
$script:fixtureAddresses = ${function:Get-NetIPAddress}
function Get-NetIPAddress {
    [CmdletBinding()]
    param($InterfaceIndex, $AddressFamily)
    if ($script:samples[$script:step] -eq 'ip-error') {
        Write-Error -Category OperationStopped -Message 'simulated interrupted query'
    }
    if ($AddressFamily -eq 'IPv6') {
        Write-Error -Category ObjectNotFound -Message 'no IPv6 address'
    }
    & $script:fixtureAddresses -InterfaceIndex $InterfaceIndex -AddressFamily $AddressFamily
}
function Invoke-WlanInterfaceQuery {
    # 56578e8: a network change can have the same lease, route and adapter.
    $ssid = if ($script:samples[$script:step] -in @('switch', 'replaced')) { 'B' } else { 'A' }
    @('狀態：已連線', "SSID：$ssid")
}
""")
        self.assertEqual(code, 0, err)
        self.assertNotIn(harness.KS_RULE_DISABLE, calls)
        state = None
        for i, (mode, expected) in enumerate(trace, 1):
            # The watcher logs transitions only.
            state = harness.after_result.get(i, state)
            with self.subTest(seed=SEED, iteration=i, mode=mode):
                self.assertEqual(state, expected)


if __name__ == "__main__":
    unittest.main()
