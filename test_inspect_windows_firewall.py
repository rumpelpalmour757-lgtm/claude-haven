"""Inspect outbound application rules using only mocked PowerShell commands."""

import json
from pathlib import Path
import shutil
import subprocess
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
        $node.Name -in @('Invoke-LocalFirewallProbe', 'Get-FilterIndex', 'Get-RuleFilter', 'Add-AllowProgramCheck', 'Get-EnabledOutboundRuleSummary')
}, $false)
foreach ($fn in $functions) { . ([scriptblock]::Create($fn.Extent.Text)) }

$warnings = New-Object 'System.Collections.Generic.List[string]'
$script:lookups = 0
$script:portLookups = 0
$script:bulk = 'denied'
$script:unreadable = $false
function New-TestRule {
    param($Key, $Name = 'fixture-private-rule', $DisplayName = 'unrelated', $Group = 'fixture-private-group', $Action = 'Allow', $Enabled = $true, $Direction = 'Outbound')
    [pscustomobject]@{
        Key = $Key; InstanceID = $Key; Name = $Name; DisplayName = $DisplayName; Group = $Group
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
# With -PolicyStore the real commands return the filters of every rule at once, tagged with InstanceID.
function Get-NetFirewallPortFilter {
    [CmdletBinding()]
    param([Parameter(ValueFromPipeline)]$Rule, $PolicyStore)
    process {
        if ($PolicyStore) {
            if ($script:bulk -eq 'denied') { throw 'fixture-private-bulk-error' }
            return [pscustomobject]@{ InstanceID = 'block'; RemotePort = @('53', '853') }
        }
        $script:portLookups++
        [pscustomobject]@{ RemotePort = '53' }
    }
}
function Get-NetFirewallApplicationFilter {
    [CmdletBinding()]
    param([Parameter(ValueFromPipeline)]$Rule, $PolicyStore)
    process {
        if ($PolicyStore) {
            if ($PolicyStore -ne 'ActiveStore') { throw 'Expected the same store as the rules' }
            if ($script:bulk -eq 'denied') { throw 'fixture-private-bulk-error' }
            # 'failed' and 'empty' are missing here, so they must be looked up on their own.
            foreach ($key in 'name-only', 'store-allcap', 'cage-proxy', 'client', 'service', 'lookalikes', 'missing', 'invalid') {
                foreach ($filter in @(Get-TestFilter $key)) {
                    if ($script:bulk -ne 'untagged') { $filter | Add-Member InstanceID $key }
                    $filter
                }
            }
            return
        }
        $script:lookups++
        Get-TestFilter $Rule.Key
    }
}
function Get-TestFilter {
    param($Key)
        switch ($Key) {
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

    def test_reading_all_filters_at_once_gives_the_same_counts(self):
        # A failed or untagged bulk read falls back to one lookup per rule.
        for bulk, lookups, port_lookups in (("ok", 2, 0), ("denied", 10, 1), ("untagged", 10, 0)):
            with self.subTest(bulk=bulk):
                data = self.run_fixture(f"$script:bulk = '{bulk}'" + r"""
$summary = Get-EnabledOutboundRuleSummary
[pscustomobject]@{ Summary = $summary; Lookups = $script:lookups; Ports = $script:portLookups } | ConvertTo-Json -Depth 5
""")
                summary = data["Summary"]
                self.assertEqual((data["Lookups"], data["Ports"]), (lookups, port_lookups))
                self.assertEqual(summary["ProgramChecks"], {"ClaudeExe": 1, "CoworkSvcExe": 1, "Unavailable": 4})
                self.assertEqual(summary["Counts"], {"Allow": 10, "Block": 1, "Other": 0})
                self.assertEqual(summary["Port53OutboundBlockCount"], 1)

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


if __name__ == "__main__":
    unittest.main()
