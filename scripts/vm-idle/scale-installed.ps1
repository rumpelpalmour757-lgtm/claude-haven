$ErrorActionPreference = 'Stop'
if ($env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or !$IsWindows) { throw 'Requires ephemeral Windows CI' }
if (Test-Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\NativeCage') { throw 'Existing installation' }
$os = Get-CimInstance Win32_OperatingSystem
Write-Host ($os.Caption + ' ' + $os.Version + ' ' + $env:RUNNER_ARCH)
if ($env:RUNNER_ARCH -eq 'ARM64' -and $os.Caption -notmatch 'Windows 11') { throw 'Unexpected ARM image' }
# Capability query only. Do not enable features on the test host.
try {
  Add-Type -TypeDefinition @'
using System.Runtime.InteropServices;
public static class HostedWHP {
  [DllImport("WinHvPlatform.dll")]
  public static extern int WHvGetCapability(int code, out uint value, uint size, out uint written);
  [DllImport("WinHvPlatform.dll", EntryPoint="WHvGetCapability")]
  public static extern int ProcessorFeatures(int code, out ulong value, uint size, out uint written);
}
'@
  $value = [uint32]0
  $written = [uint32]0
  $code = [HostedWHP]::WHvGetCapability(0, [ref]$value, 4, [ref]$written)
  Write-Output "HOST-WHP result=$code bytes=$written present=$value"
} catch {
  throw "HOST-WHP query unavailable"
}
if ($code -ne 0 -or $written -ne 4 -or !$value) { throw 'WHPX is unavailable' }
$bits = [uint64]0
$status = [HostedWHP]::ProcessorFeatures(0x1001, [ref]$bits, 8, [ref]$written)
$cpu = 'qemu64'
if ($status -ge 0 -and $written -eq 8) {
  foreach ($flag in @(@(2,'ssse3'),@(3,'sse4.1'),@(4,'sse4.2'),@(7,'popcnt'),@(16,'aes'),@(17,'pclmulqdq'))) {
    if (($bits -band ([uint64]1 -shl $flag[0])) -ne 0) { $cpu += ',+' + $flag[1] }
  }
}
$env:HAVEN_TEST_CPU = $cpu
Write-Output "WHPX CPU model $cpu"
$source = Join-Path $env:RUNNER_TEMP 'pinned'
$setups = @(Get-ChildItem -LiteralPath $source -Recurse -File -Filter 'NativeCage-0.2.7-parallel.7-windows-amd64-setup-unsigned.exe')
$reports = @(Get-ChildItem -LiteralPath $source -Recurse -File -Filter 'haven-idle.json')
if ($setups.Count -ne 1 -or $reports.Count -ne 1) { throw 'Missing or ambiguous inputs' }
$prior = Get-Content -LiteralPath $reports[0].FullName -Raw | ConvertFrom-Json
$installer = $setups[0].FullName
$env:HAVEN_QA_BUILD = 'f5401669a5a02b4f95e75c36d056a3412c000680'
if ($prior.commit -ne $env:HAVEN_QA_BUILD -or (Get-FileHash -LiteralPath $installer).Hash -ne $prior.installerSha256) { throw 'Unexpected installer' }
$dest = Join-Path $env:LOCALAPPDATA ('Programs\Haven-Test-' + [guid]::NewGuid().ToString('N'))
if (Test-Path -LiteralPath $dest) { throw 'Destination exists' }
$setup = Start-Process -FilePath $installer -ArgumentList @('/S','/DESKTOPSHORTCUT=0','/STARTMENUSHORTCUT=0',"/D=$dest") -PassThru
if (!$setup.WaitForExit(300000) -or $setup.ExitCode -ne 0) { throw "Installer failed $($setup.ExitCode)" }
try {
  if (!(Test-Path -LiteralPath (Join-Path $dest 'NativeCage.exe'))) { throw 'Missing desktop' }
  $cli = Join-Path $dest 'resources\ncage.exe'
  foreach ($cmd in 'verify-vm-assets','verify-web-assets') {
    & $cli $cmd
    if ($LASTEXITCODE -ne 0) { throw "Asset check failed ($cmd)" }
  }
  $binary = Join-Path $dest 'resources\runtime\qemu\qemu-system-x86_64.exe'
  if ((Get-FileHash -LiteralPath $binary).Hash -ne $prior.qemuSha256) { throw 'Unexpected QEMU runtime' }
  . (Join-Path $PSScriptRoot '../windows-common.ps1')
  Assert-WindowsInteractiveDesktop
  for ($i = 1; $i -le 3; $i++) {
    Assert-WindowsWorkbench -AppDirectory $dest
    Write-Output "WORKBENCH_SUCCESS $i"
  }
  Write-Output "Verified installer and QEMU runtime $env:HAVEN_QA_BUILD"
  node scripts/vm-idle/scale.mjs "$env:RUNNER_TEMP/scale-guest" $binary "$env:RUNNER_TEMP/haven-scale.json"
  if ($LASTEXITCODE -ne 0) { throw 'Offline scale checks did not complete' }
} finally {
  $remove = Start-Process -FilePath (Join-Path $dest 'Uninstall.exe') -ArgumentList '/S' -PassThru
  if (!$remove.WaitForExit(120000) -or $remove.ExitCode -ne 0) { throw 'Failed to uninstall' }
}

