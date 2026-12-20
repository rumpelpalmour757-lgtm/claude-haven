$ErrorActionPreference = 'Stop'
if ($env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or !$IsWindows) { throw 'Requires ephemeral Windows CI' }
. (Join-Path $PSScriptRoot 'windows-common.ps1')
Assert-WindowsInteractiveDesktop
if (Test-Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\NativeCage') { throw 'Existing installation' }
$os = Get-CimInstance Win32_OperatingSystem
Write-Host ($os.Caption + ' ' + $os.Version + ' ' + $env:RUNNER_ARCH)
if ($env:RUNNER_ARCH -eq 'ARM64' -and $os.Caption -notmatch 'Windows 11') { throw 'Unexpected ARM image' }
$source = Join-Path $env:RUNNER_TEMP 'pinned'
$setups = @(Get-ChildItem -LiteralPath $source -Recurse -File -Filter 'NativeCage-0.2.7-parallel.6-windows-amd64-setup-unsigned.exe')
$reports = @(Get-ChildItem -LiteralPath $source -Recurse -File -Filter 'haven-idle.json')
if ($setups.Count -ne 1 -or $reports.Count -ne 1) { throw 'Missing or ambiguous inputs' }
$prior = Get-Content -LiteralPath $reports[0].FullName -Raw | ConvertFrom-Json
$installer = $setups[0].FullName
$env:HAVEN_QA_BUILD = '33fab5186d2b0ba52f760309a2622455cc9f21a3'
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
  # Assert-WindowsWorkbench sets an independent config and checks the
  # WebView2 native bridge, loading state and clean controller shutdown.
  for ($i = 1; $i -le 3; $i++) {
    $watch = [Diagnostics.Stopwatch]::StartNew()
    Assert-WindowsWorkbench -AppDirectory $dest
    $watch.Stop()
    Write-Host "WORKBENCH_SUCCESS $i full_smoke_and_shutdown_ms=$($watch.ElapsedMilliseconds)"
  }
} finally {
  $remove = Start-Process -FilePath (Join-Path $dest 'Uninstall.exe') -ArgumentList '/S' -PassThru
  if (!$remove.WaitForExit(120000) -or $remove.ExitCode -ne 0) { throw 'Failed to uninstall' }
  $deadline = [DateTime]::UtcNow.AddMinutes(2)
  while ((Test-Path -LiteralPath $dest) -and [DateTime]::UtcNow -lt $deadline) { Start-Sleep -Milliseconds 200 }
  if (Test-Path -LiteralPath $dest) { throw 'Uninstall did not complete' }
  Write-Host 'REMOVAL_VERIFIED'
}

