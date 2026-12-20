# Run on a Windows 11 x64 test host, in the extracted test directory.
# No installation, network interface, shared folders, credentials or power-policy edits.
param([Parameter(Mandatory = $true)][string]$AppDirectory)
$ErrorActionPreference = 'Stop'
$os = Get-CimInstance Win32_OperatingSystem
if ($os.ProductType -ne 1 -or [int]$os.BuildNumber -lt 22000 -or
    [Runtime.InteropServices.RuntimeInformation]::OSArchitecture -ne 'X64') {
  throw 'Windows 11 x64 client required'
}
$node = (Get-Command node.exe -CommandType Application).Source
$major = & $node -p 'process.versions.node.split(".")[0]'
if ($LASTEXITCODE -ne 0 -or [int]$major -lt 24) { throw 'Requires Node.js 24 or later' }
$binary = Join-Path $AppDirectory 'resources\runtime\qemu\qemu-system-x86_64.exe'
$expected = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'runtime.sha256') -Raw).Trim()
if ($expected -notmatch '^[a-fA-F0-9]{64}$' -or (Get-FileHash -LiteralPath $binary).Hash -ne $expected) { throw 'Runtime does not match the verified test build' }
$guest = Join-Path $PSScriptRoot 'guest'
$log = Join-Path $PSScriptRoot ('verified-24h-' + [guid]::NewGuid().ToString('N') + '.json')
& $node (Join-Path $PSScriptRoot 'scripts\vm-idle\windows-soak.mjs') $guest $binary 1440 $log
if ($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath $log)) { throw 'Soak incomplete' }
$report = Get-Content -LiteralPath $log -Raw | ConvertFrom-Json
if ($report.continuous24h -ne $true -or $report.simultaneousBusyMs -lt 86400000 -or $report.checkpoints.Count -ne 2880 -or $report.qemuSha256 -ne $expected) { throw 'Invalid day report' }
Write-Host "Verified offline 24-hour runtime soak. Report $log"
