"""List listening proxy ports with the whole inventory script, using only mocked PowerShell commands."""

import json
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parent
SHELL = shutil.which("powershell.exe") or shutil.which("pwsh")
# Every cmdlet that lists something on this computer is replaced.
MOCKS = r"""
function Get-CimInstance { param($ClassName) [pscustomobject]@{ Caption = 'Windows'; Version = '10'; OSArchitecture = '64-bit'; BuildNumber = '1' } }
function Get-Process {
    [CmdletBinding()] param()
    [pscustomobject]@{ ProcessName = 'explorer'; Id = 5; Path = $null }
    if ($Scenario -ne 'no-process') {
        [pscustomobject]@{ ProcessName = 'xray'; Id = 10; Path = $null }
        [pscustomobject]@{ ProcessName = 'mihomo'; Id = 11; Path = $null }
    }
}
function Get-Service { [CmdletBinding()] param() }
function Get-ScheduledTask { [CmdletBinding()] param() }
function Get-NetAdapter { [CmdletBinding()] param([switch]$IncludeHidden) }
function Get-DnsClientServerAddress { [CmdletBinding()] param() }
function Get-ItemProperty { [CmdletBinding()] param($LiteralPath) [pscustomobject]@{ ProxyEnable = 0 } }
function Test-Path { param($LiteralPath) $false }
function Get-ChildItem { [CmdletBinding()] param($LiteralPath, [switch]$File) }
function Stop-Query($Cmdlet, $Id, $Category) {
    $Cmdlet.ThrowTerminatingError([Management.Automation.ErrorRecord]::new([Exception]::new('fixture-private-error'), $Id, $Category, $null))
}
function New-Endpoint($Address, $Port, $Owner) { [pscustomobject]@{ LocalAddress = $Address; LocalPort = $Port; OwningProcess = $Owner } }
function Get-NetTCPConnection {
    [CmdletBinding()] param($State)
    if ($State -ne 'Listen') { throw 'Expected listeners only' }
    switch ($Scenario) {
        'rows' {
            New-Endpoint '127.0.0.1' 10808 10
            New-Endpoint '::1' 10808 10
            New-Endpoint '0.0.0.0' 10808 10
            New-Endpoint 'not-an-address' 10809 10
            New-Endpoint '127.0.0.1' 7890 11
            New-Endpoint '127.0.0.1' 445 5
        }
        'not-found'       { Stop-Query $PSCmdlet 'CmdletizationQuery_NotFound' 'ObjectNotFound' }
        'not-found-state' { Stop-Query $PSCmdlet 'CmdletizationQuery_NotFound_State' 'ObjectNotFound' }
        'failure'         { Stop-Query $PSCmdlet 'CmdletizationQuery_NotFound' 'PermissionDenied' }
        'other-id'        { Stop-Query $PSCmdlet 'Other' 'ObjectNotFound' }
        default           { throw 'The list is not needed without a proxy process' }
    }
}
function Get-NetUDPEndpoint {
    [CmdletBinding()] param()
    switch ($Scenario) {
        'rows' { New-Endpoint '127.0.0.1' 53 11; New-Endpoint '127.0.0.1' 53 11; New-Endpoint '' 54 11; New-Endpoint '::' 137 5 }
        'not-found'       { Stop-Query $PSCmdlet 'CmdletizationQuery_NotFound' 'ObjectNotFound' }
        'not-found-state' { Stop-Query $PSCmdlet 'CmdletizationQuery_NotFound_State' 'ObjectNotFound' }
        'failure'         { Stop-Query $PSCmdlet 'CmdletizationQuery_NotFound' 'PermissionDenied' }
        'other-id'        { Stop-Query $PSCmdlet 'Other' 'ObjectNotFound' }
        default           { throw 'The list is not needed without a proxy process' }
    }
}
"""


@unittest.skipUnless(SHELL, "PowerShell executable unavailable")
class ProxyEndpointTests(unittest.TestCase):
    def inspect(self, scenario):
        text = (ROOT / "Inspect-WindowsProxy.ps1").read_text(encoding="utf-8-sig")
        for old, new in (
            ("[System.Environment]::OSVersion.Platform -ne [System.PlatformID]::Win32NT", "$false"),
            ("\n$warnings = New-Object", f"\n$Scenario = '{scenario}'\n{MOCKS}\n$warnings = New-Object"),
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
        data = json.loads(result.stdout.decode("utf-8-sig"))
        return data["ProxyTcpListeners"], data["ProxyUdpEndpoints"], data["Warnings"]

    def test_duplicates_collapse_and_an_unreadable_address_is_not_loopback(self):
        tcp, udp, warnings = self.inspect("rows")
        self.assertEqual([tuple(row.items()) for row in tcp], [
            (("Process", "mihomo"), ("LocalPort", 7890), ("Loopback", True)),
            (("Process", "xray"), ("LocalPort", 10808), ("Loopback", False)),
            (("Process", "xray"), ("LocalPort", 10808), ("Loopback", True)),
            (("Process", "xray"), ("LocalPort", 10809), ("Loopback", False)),
        ])
        self.assertEqual([tuple(row.items()) for row in udp], [
            (("Process", "mihomo"), ("LocalPort", 53), ("Loopback", True)),
            (("Process", "mihomo"), ("LocalPort", 54), ("Loopback", False)),
        ])
        self.assertEqual(warnings, [])

    def test_only_the_known_not_found_errors_mean_an_empty_list(self):
        tcp, udp = "Proxy TCP listeners unavailable", "Proxy UDP endpoints unavailable"
        for scenario, warnings in [
            ("not-found", []),
            ("not-found-state", [udp]),  # The state filter exists only in the TCP query.
            ("failure", [tcp, udp]),
            ("other-id", [tcp, udp]),
            ("no-process", []),
        ]:
            with self.subTest(scenario=scenario):
                self.assertEqual(self.inspect(scenario), ([], [], warnings))


if __name__ == "__main__":
    unittest.main()
