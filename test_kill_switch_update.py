"""Moving the kill switch to another upstream must never open more than the old or the new one."""
import ipaddress
import json
import os
import re
import shutil
import unittest

from test_kill_switch_powershell import KillSwitchPowerShellTests


SHELL = shutil.which("powershell.exe" if os.name == "nt" else "pwsh")
OLD, NEW, DHCP = ("8.8.8.8", "TCP", 443), ("9.9.9.9", "UDP", 8443), "192.168.1.1"
NAMES = {"1": "ICMPv4", "6": "TCP", "17": "UDP"}
# Every change is written down right after it was made, so a check can look at each moment in between.
MOCK = r"""
$script:calls = 0
function Write-Trace {
    $rows = @(foreach ($r in $script:rules.Values) {
        [ordered]@{ n = $r.Name; on = $r.Enabled; a = @($r.RemoteAddress); p = [string]$r.Protocol; rp = @($r.RemotePort); lp = @($r.LocalPort) }
    })
    [IO.File]::AppendAllText((Join-Path $LogDirectory 'trace.jsonl'), (ConvertTo-Json -InputObject $rows -Depth 4 -Compress) + "`n")
}
function Set-NetFirewallRule {
    param($PolicyStore, $Name, $RemoteAddress, $Protocol, $RemotePort)
    if ($PolicyStore -ne 'PersistentStore') { throw 'Unexpected store.' }
    $script:calls += 1
    $fail = [int]$env:KS_FAIL_AT
    if ($fail -and ($script:calls -eq $fail -or ($env:KS_FAIL_ON -eq '1' -and $script:calls -gt $fail))) { throw 'Simulated firewall failure' }
    $rule = $script:rules[$Name]
    $rule.RemoteAddress = @($RemoteAddress)
    if ($Protocol) { $rule.Protocol = $Protocol }
    if ($RemotePort) { $rule.RemotePort = @($RemotePort) }
    Write-Trace
    if ($script:calls -eq [int]$env:KS_CTRL_C_AT) {
        /bin/kill -INT $PID
        Start-Sleep -Seconds 20
    }
}
$seed = New-PlanFor -InterfaceAlias 'Wi-Fi' -UpstreamAddress '8.8.8.8' -UpstreamPort 443 -UpstreamProtocol 'TCP' -DhcpServer $(if ($env:KS_DHCP) { $env:KS_DHCP })
foreach ($r in $seed.Rules) {
    $state = if ($env:KS_SUSPENDED) { 'False' } else { 'True' }
    $script:rules[$r.Name] = New-MockKsRule $r.Name $Group $Owner $state @('Wi-Fi') $r.Protocol $r.RemoteAddresses $r.RemotePorts $r.LocalPorts
}
if ($env:KS_SEED) {
    foreach ($row in ($env:KS_SEED | ConvertFrom-Json)) {
        $rule = $script:rules[$row.n]
        $rule.RemoteAddress = @($row.a); $rule.Protocol = $row.p; $rule.RemotePort = @($row.rp)
    }
}
if ($env:KS_DROP) { $script:rules.Remove("$Group-$env:KS_DROP") }
if ($env:KS_EDIT_DHCP) { $script:rules["$Group-DhcpTcp"].RemotePort = @('67') }
if ($env:KS_EDIT) { $script:rules["$Group-ExceptionProtoGRE"].RemoteAddress = @('1.1.1.1') }
Write-Trace
"""


def covers(ranges, value):
    if ranges == ["Any"]:
        return True
    for part in ranges:
        low, _, high = part.partition("-")
        if int(low) <= value <= int(high or low):
            return True
    return False


def blocked(rules, address, protocol, port, local=50000):
    number = int(ipaddress.IPv4Address(address))
    for rule in rules:
        kind = NAMES.get(rule["p"], rule["p"])
        if rule["on"] != "True" or kind not in ("Any", protocol):
            continue
        for part in rule["a"]:
            if ":" in part:
                continue
            low, _, high = part.partition("-")
            if int(ipaddress.IPv4Address(low)) <= number <= int(ipaddress.IPv4Address(high or low)):
                if covers(rule["rp"], port) and covers(rule["lp"], local):
                    return True
    return False


def plain(text):
    """PowerShell 7 colours and wraps an error at the console width, with a bar on every line."""
    return " ".join(re.sub(r"\x1b\[[0-9;]*m", "", text).replace("|", " ").split())


@unittest.skipUnless(SHELL, "PowerShell is not installed")
class UpstreamUpdateTests(unittest.TestCase):
    powershell = SHELL

    def update(self, args="-UpstreamAddress '9.9.9.9' -UpstreamPort 8443 -UpstreamProtocol UDP", action="Update", **env):
        proc = KillSwitchPowerShellTests._run_mocked_kill_switch(
            self, f"-Action {action} {args}", late_setup=MOCK, env_overrides={k: str(v) for k, v in env.items()},
            after=lambda root: [json.loads(line) for line in (root / "trace.jsonl").read_text("utf-8").splitlines()])
        return proc, self.after_result

    def reachable(self, rules, endpoint):
        return not blocked(rules, *endpoint)

    def check_moments(self, trace):
        others = [("1.1.1.1", "TCP", 443), ("8.8.8.8", "TCP", 80), ("8.8.8.8", "UDP", 443), ("9.9.9.9", "UDP", 443),
                  ("9.9.9.9", "TCP", 8443), ("8.8.8.8", "UDP", 8443), ("9.9.9.9", "TCP", 443), (DHCP, "UDP", 53)]
        for i, rules in enumerate(trace):
            self.assertEqual([e for e in others if self.reachable(rules, e)], [], f"after change {i}")
            self.assertFalse(self.reachable(rules, OLD) and self.reachable(rules, NEW), f"after change {i}")

    def test_switch_closes_first_then_opens_only_the_new_upstream(self):
        for dhcp in ("", DHCP):
            with self.subTest(dhcp=dhcp):
                proc, trace = self.update(KS_DHCP=dhcp)
                self.assertEqual(proc.returncode, 0, proc.stderr)
                self.assertEqual(json.loads(proc.stdout)["Status"], "updated")
                self.assertEqual(json.loads(proc.stdout)["GuardState"], "armed")
                self.check_moments(trace)
                self.assertEqual([self.reachable(r, OLD) for r in trace], [True] + [False] * (len(trace) - 1))
                self.assertEqual([self.reachable(r, NEW) for r in trace], [False] * (len(trace) - 1) + [True])
                if dhcp:  # Lease renewal keeps working at every moment.
                    self.assertFalse(any(blocked(r, DHCP, "UDP", 67, 68) for r in trace))

    def test_any_single_failure_returns_to_the_old_upstream(self):
        _, trace = self.update(KS_DHCP=DHCP)
        for at in range(1, len(trace)):
            with self.subTest(failed_change=at):
                proc, seen = self.update(KS_DHCP=DHCP, KS_FAIL_AT=at)
                self.assertNotEqual(proc.returncode, 0)
                self.assertIn("Rollback: completed", plain(proc.stderr))
                self.check_moments(seen)
                by_name = lambda rows: {r["n"]: (r["p"], sorted(r["a"]), sorted(r["rp"]), r["on"]) for r in rows}
                self.assertEqual(by_name(seen[-1]), by_name(seen[0]))

    def test_lasting_failure_stays_blocked_instead_of_opening_anything(self):
        for at in (2, 5, 12):
            with self.subTest(failed_change=at):
                proc, seen = self.update(KS_FAIL_AT=at, KS_FAIL_ON=1)
                self.assertNotEqual(proc.returncode, 0)
                self.assertIn("may stay blocked", plain(proc.stderr))
                self.check_moments(seen)
                self.assertFalse(self.reachable(seen[-1], OLD) or self.reachable(seen[-1], NEW))

    def test_a_change_cut_off_halfway_is_seen_and_can_be_finished(self):
        # Power loss or a closed window: no code runs afterwards, only the rules remain.
        for dhcp, paused in (("", ""), (DHCP, 1)):
            _, trace = self.update(KS_DHCP=dhcp, KS_SUSPENDED=paused)
            if not dhcp:  # Windows may read the whole range back as Any, so it is never written.
                (closed,) = [r["a"] for r in trace[1] if r["n"].endswith("-IPv4OtherAddresses")]
                self.assertEqual(closed, ["0.0.0.0-127.255.255.255", "128.0.0.0-255.255.255.255"])
            for at in (1, len(trace) // 2):
                with self.subTest(dhcp=dhcp, paused=paused, stopped_after=at):
                    env = dict(KS_DHCP=dhcp, KS_SUSPENDED=paused, KS_SEED=json.dumps(trace[at]))
                    status = json.loads(self.update("", "Status", **env)[0].stdout)
                    self.assertEqual(status["GuardState"], "suspended" if paused else "partial")
                    self.assertEqual(status["MissingRules"], ["CPPEK-KillSwitch-v1-UnfinishedUpdate"])
                    proc, seen = self.update("", "Resume", **env)
                    self.assertIn("-Action Update again", plain(proc.stderr))
                    self.assertEqual(seen[-1], seen[0])
                    proc, seen = self.update("-UpstreamAddress '9.9.9.9'", **env)
                    self.assertIn("-Action Update again", plain(proc.stderr))
                    self.assertEqual(len(seen), 1)
                    for target, args in ((NEW, ()), (OLD, ("-UpstreamAddress '8.8.8.8' -UpstreamPort 443 -UpstreamProtocol TCP",))):
                        proc, seen = self.update(*args, **env)
                        self.assertEqual(proc.returncode, 0, proc.stderr)
                        self.assertEqual(json.loads(proc.stdout)["GuardState"], "suspended" if paused else "armed")
                        if not paused:
                            self.check_moments(seen)
                            self.assertEqual([self.reachable(r, target) for r in seen], [False] * (len(seen) - 1) + [True])
        proc, seen = self.update(KS_DHCP=DHCP, KS_SEED=json.dumps(trace[1]), KS_EDIT_DHCP=1)
        self.assertNotEqual(proc.returncode, 0)
        self.assertEqual(len(seen), 1)

    def test_an_upstream_blocked_as_one_single_address_is_seen_too(self):
        # Between two DHCP exceptions the blocked range can be exactly one address.
        _, trace = self.update("-UpstreamAddress '8.8.8.8'")
        for form in ("8.8.8.8", "8.8.8.8/32", "8.8.8.8/255.255.255.255"):
            with self.subTest(form=form):
                for row in trace[0]:
                    if row["n"].endswith("-IPv4OtherAddresses"):
                        row["a"] = ["0.0.0.0-8.8.8.6", form, "8.8.8.10-255.255.255.255"]
                seed = json.dumps(trace[0])
                status = json.loads(self.update("", "Status", KS_SEED=seed)[0].stdout)
                self.assertEqual(status["MissingRules"], ["CPPEK-KillSwitch-v1-UnfinishedUpdate"])
                self.assertEqual(status["GuardState"], "partial")

    def test_cut_off_and_a_rule_missing_gives_one_instruction(self):
        _, trace = self.update()
        env = dict(KS_SEED=json.dumps(trace[1]), KS_DROP="ExceptionProtoGRE")
        for action, args in (("Resume", ""), ("Update", "-UpstreamAddress '9.9.9.9'"),
                             ("Update", "-UpstreamAddress '9.9.9.9' -UpstreamPort 8443 -UpstreamProtocol UDP")):
            with self.subTest(action=action, args=args):
                error = plain(self.update(args, action, **env)[0].stderr)
                self.assertIn("-Action Remove, then -Action Install", error)
                self.assertNotIn("-Action Update again", error)

    @unittest.skipIf(os.name == "nt", "sends a real SIGINT")
    def test_ctrl_c_returns_to_the_old_upstream(self):
        for at in (1, 4):
            with self.subTest(pressed_after_change=at):
                proc, seen = self.update(KS_DHCP=DHCP, KS_CTRL_C_AT=at)
                self.assertIn("-Action Update again", plain(proc.stderr))
                self.assertIn("The old upstream is back", plain(proc.stderr))
                self.assertGreater(len(seen), at + 1)
                self.check_moments(seen)
                self.assertTrue(self.reachable(seen[-1], OLD))
                self.assertFalse(self.reachable(seen[-1], NEW))

    def test_same_upstream_damaged_rules_and_other_parameters_change_nothing(self):
        proc, trace = self.update("-UpstreamAddress '8.8.8.8'")
        self.assertEqual((proc.returncode, json.loads(proc.stdout)["Status"]), (0, "already-current"))
        self.assertEqual(len(trace), 1)
        for args, env in (("-UpstreamAddress '9.9.9.9'", {"KS_EDIT": 1}), ("", {}),
                          ("-UpstreamAddress '9.9.9.9' -DhcpServer '192.168.1.9'", {}),
                          ("-UpstreamAddress '127.0.0.1'", {})):
            with self.subTest(args=args, **env):
                proc, trace = self.update(args, **env)
                self.assertNotEqual(proc.returncode, 0)
                self.assertEqual(len(trace), 1)

    def test_suspended_rules_stay_suspended(self):
        proc, trace = self.update(KS_SUSPENDED=1)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertEqual(json.loads(proc.stdout)["GuardState"], "suspended")
        self.assertEqual({r["on"] for r in trace[-1]}, {"False"})


if __name__ == "__main__":
    unittest.main()
