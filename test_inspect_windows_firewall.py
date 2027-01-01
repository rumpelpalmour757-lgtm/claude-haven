"""Inspect outbound application rules using only mocked PowerShell commands."""

import json
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parent
SHELL = shutil.which("powershell.exe") or shutil.which("pwsh")
FIXTURE = r"""
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$path = Join-Path (Get-Location).Path 'Inspect-WindowsFirewall.ps1'
$tokens = $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile($path, [ref]$tokens, [ref]$errors)
if ($errors.Count) { throw $errors[0] }
$functions = $ast.FindAll({
    param($node)
    $node -is [Management.Automation.Language.FunctionDefinitionAst] -and
        $node.Name -in @('Invoke-LocalFirewallProbe', 'Add-AllowProgramCheck', 'Get-EnabledOutboundRuleSummary')
}, $false)
foreach ($fn in $functions) { . ([scriptblock]::Create($fn.Extent.Text)) }

$warnings = New-Object 'System.Collections.Generic.List[string]'
$script:lookups = 0
$script:unreadable = $false
function New-TestRule {
    param($Key, $Name = 'fixture-private-rule', $DisplayName = 'unrelated', $Group = 'fixture-private-group', $Action = 'Allow', $Enabled = $true, $Direction = 'Outbound')
    [pscustomobject]@{
        Key = $Key; Name = $Name; DisplayName = $DisplayName; Group = $Group
        Action = $Action; Enabled = $Enabled; Direction = $Direction
    }
}
function Get-NetFirewallRule {
    param($PolicyStore, $Direction, $Enabled)
    if ($script:unreadable) { throw 'fixture-private-policy-error' }
    if ($PolicyStore -ne 'ActiveStore' -or $Direction -ne 'Outbound' -or $Enabled -ne 'True') {
        throw 'Expected a restricted outbound query'
    }
    New-TestRule 'name-only' -DisplayName 'Claude legacy'
    New-TestRule 'store-allcap' -Name 'AnthropicPBC.Claude_19.56994.1.0_x64__fixture-private-Out-Allow-AllCapabilities' -DisplayName 'AnthropicPBC.Claude_fixture-private'
    New-TestRule 'cage-proxy' -Name 'ClaudeCage-Mihomo-Outbound' -DisplayName 'ClaudeCage-Mihomo-Outbound'
    New-TestRule 'client'
    New-TestRule 'service'
    New-TestRule 'lookalikes'
    New-TestRule 'failed'
    New-TestRule 'empty'
    New-TestRule 'missing'
    New-TestRule 'invalid'
    New-TestRule 'block' -Action 'Block'
    New-TestRule 'disabled' -Enabled $false
    New-TestRule 'inbound' -Direction 'Inbound'
}
function Get-NetFirewallPortFilter { process { [pscustomobject]@{ RemotePort = '53' } } }
function Get-NetFirewallApplicationFilter {
    [CmdletBinding()]
    param([Parameter(ValueFromPipeline)]$Rule)
    process {
        $script:lookups++
        switch ($Rule.Key) {
            'name-only' { [pscustomobject]@{ Program = 'Any' } }
            'store-allcap' { [pscustomobject]@{ Program = 'Any' } }
            'cage-proxy' { [pscustomobject]@{ Program = 'C:\fixture-private\mihomo.exe' } }
            'client' {
                [pscustomobject]@{ Program = 'C:\fixture-private\app\CLAUDE.EXE' }
                [pscustomobject]@{ Program = 'Claude.exe' }
            }
            'service' { [pscustomobject]@{ Program = '"C:/fixture-private folder/app/Cowork-Svc.exe"' } }
            'lookalikes' {
                [pscustomobject]@{ Program = 'C:\Claude.exe\other.exe' }
                [pscustomobject]@{ Program = 'C:\fixture-private\notclaude.exe' }
                [pscustomobject]@{ Program = 'C:\fixture-private\cowork-svc.exe.bak' }
            }
            'failed' { throw 'fixture-private-filter-error' }
            'empty' { }
            'missing' { [pscustomobject]@{ Package = 'fixture-private' } }
            'invalid' { [pscustomobject]@{ Program = $null } }
            default { throw 'Unexpected application lookup' }
        }
    }
}
"""

# For a run of the whole script: every cmdlet it uses is replaced, so no real setting is read.
FULL_MOCKS = r"""
function Get-NetFirewallProfile { param($PolicyStore) }
function Get-Service { param($Name) [pscustomobject]@{ Status = 'Running' } }
function Get-NetConnectionProfile { }
function Get-NetAdapter { param([switch]$IncludeHidden) }
function Test-Path { param($LiteralPath) $false }
function Stop-Query($Cmdlet, $Id, $Category) {
    $Cmdlet.ThrowTerminatingError([Management.Automation.ErrorRecord]::new([Exception]::new('fixture-private-error'), $Id, $Category, $null))
}
function Get-NetFirewallRule {
    [CmdletBinding()]
    param($PolicyStore, $Direction, $Enabled)
    if ($PolicyStore -ne 'PersistentStore') { return }
    switch ("$($Scenario.Rules)") {
        'not-found' { Stop-Query $PSCmdlet 'CmdletizationQuery_NotFound' 'ObjectNotFound' }
        'failure'   { Stop-Query $PSCmdlet 'fixture-private-failure' 'PermissionDenied' }
        default {
            foreach ($rule in $Scenario.Rules) {
                $group, $on = $rule -split '\|'
                [pscustomobject]@{ Group = $group; Enabled = $on; Direction = 'Outbound' }
            }
        }
    }
}
function Get-WinEvent {
    [CmdletBinding()]
    param($FilterHashtable, $MaxEvents)
    if ($MaxEvents -ne 201 -or $FilterHashtable.Id -ne 4003) { throw 'Expected a limited query' }
    switch ($Scenario.Events) {
        'none'    { Stop-Query $PSCmdlet 'NoMatchingEventsFound' 'ObjectNotFound' }
        'failure' { Stop-Query $PSCmdlet 'fixture-private-failure' 'PermissionDenied' }
        default   { foreach ($n in 1..$Scenario.Events) { [pscustomobject]@{ Id = 4003 } } }
    }
}
"""


@unittest.skipUnless(SHELL, "PowerShell executable unavailable")
class FirewallInventoryTests(unittest.TestCase):
    def run_fixture(self, body):
        result = subprocess.run(
            [SHELL, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", FIXTURE + body],
            cwd=ROOT, capture_output=True, text=True, timeout=30,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("fixture-private", result.stdout + result.stderr)
        return json.loads(result.stdout)

    def test_program_matches_are_per_rule_and_independent_of_name_hints(self):
        data = self.run_fixture(r"""
$summary = Get-EnabledOutboundRuleSummary
[pscustomobject]@{ Summary = $summary; Lookups = $script:lookups } | ConvertTo-Json -Depth 5
""")
        summary = data["Summary"]
        self.assertEqual(summary["Counts"], {"Allow": 10, "Block": 1, "Other": 0})
        self.assertEqual(data["Lookups"], 10)
        self.assertEqual(summary["Port53OutboundBlockCount"], 1)
        self.assertEqual(summary["MsixClaudeAllowCount"], 2)
        self.assertEqual(summary["MsixClaudeAllCapabilitiesAllowCount"], 1)
        self.assertEqual(summary["ProgramChecks"], {"ClaudeExe": 1, "CoworkSvcExe": 1, "Unavailable": 4})

    def test_unreadable_rule_store_does_not_return_zero_counts(self):
        data = self.run_fixture(r"""
$script:unreadable = $true
$summary = Invoke-LocalFirewallProbe 'ActiveStore outbound rules' { Get-EnabledOutboundRuleSummary }
[pscustomobject]@{ Summary = $summary; Warnings = $warnings.ToArray() } | ConvertTo-Json -Depth 5
""")
        self.assertIsNone(data["Summary"])
        self.assertEqual(data["Warnings"], ["ActiveStore outbound rules unavailable"])

    def test_failed_collection_has_no_placeholder_and_real_zero_is_preserved(self):
        data = self.run_fixture(r"""
$profiles = @(Invoke-LocalFirewallProbe -AsCollection 'Profiles' { throw 'fixture-private-error' })
$count = Invoke-LocalFirewallProbe 'Count' { 0 }
[pscustomobject]@{ Profiles = $profiles; Count = $count; Warnings = $warnings.ToArray() } | ConvertTo-Json -Depth 5
""")
        self.assertEqual(data["Profiles"], [])
        self.assertEqual(data["Count"], 0)
        self.assertEqual(data["Warnings"], ["Profiles unavailable"])

    def run_whole_script(self, scenario):
        text = (ROOT / "Inspect-WindowsFirewall.ps1").read_text(encoding="utf-8-sig")
        for old, new in (
            ("[System.Environment]::OSVersion.Platform -ne [System.PlatformID]::Win32NT", "$false"),
            ("\n$warnings = New-Object", f"\n$Scenario = {scenario}\n{FULL_MOCKS}\n$warnings = New-Object"),
        ):
            self.assertEqual(text.count(old), 1, old)
            text = text.replace(old, new)
        with tempfile.TemporaryDirectory() as tmp:
            script = Path(tmp) / "inspect.ps1"
            script.write_text(text, encoding="utf-8-sig")
            result = subprocess.run(
                [SHELL, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", str(script)],
                capture_output=True, timeout=30,
            )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn(b"fixture-private", result.stdout + result.stderr)
        return json.loads(result.stdout.decode("utf-8-sig"))

    def test_managed_rules_are_counted_by_group_and_state(self):
        lan, kill = "CPPEK-LanDnsGuard-v1", "CPPEK-KillSwitch-v1"
        unavailable = ["PersistentStore managed guard rules unavailable"]
        for rules, counts, warnings in [
            ([], (0, 0, 0, 0), []),
            (["Other|True"], (0, 0, 0, 0), []),
            ([f"{lan}|True"], (1, 0, 0, 0), []),
            ([f"{kill}|False"], (0, 0, 0, 1), []),
            ([f"{lan}|True", f"{kill.lower()}|True", f"{kill}|False", "Other|True", f"{lan}|False", f"{kill}|True", f"{lan}|False", f"{lan}|False"],
             (1, 3, 2, 1), []),
            ("not-found", (0, 0, 0, 0), []),
            ("failure", None, unavailable),
        ]:
            with self.subTest(rules=rules):
                value = f"'{rules}'" if isinstance(rules, str) else "@(" + ", ".join(f"'{rule}'" for rule in rules) + ")"
                data = self.run_whole_script(f"@{{ Rules = {value}; Events = 'none' }}")
                names = ["LanDnsGuardEnabled", "LanDnsGuardDisabled", "KillSwitchEnabled", "KillSwitchDisabled"]
                self.assertEqual(data["ManagedGuardRules"] and list(data["ManagedGuardRules"].items()),
                                 counts and list(zip(names, counts)))
                self.assertEqual(data["Warnings"], warnings)

    def test_wlan_resets_are_counted_up_to_the_limit_or_marked_unavailable(self):
        for events, status, count, truncated in [
            ("201", "observed", 201, True),
            ("200", "observed", 200, False),
            ("1", "observed", 1, False),
            ("'none'", "observed", 0, False),
            ("'failure'", "unavailable", None, None),
        ]:
            with self.subTest(events=events):
                data = self.run_whole_script(f"@{{ Rules = @(); Events = {events} }}")
                self.assertEqual(list(data["WlanAutoConfig4003"].items()), [
                    ("Status", status), ("LookbackHours", 24), ("Last24hCount", count), ("Truncated", truncated)])
                self.assertEqual([w[:w.index(" WLAN")] for w in data["Warnings"]], [f"Observed {count}"] if count else [])


if __name__ == "__main__":
    unittest.main()
