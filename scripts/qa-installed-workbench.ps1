$ErrorActionPreference = 'Stop'
if ($env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or !$IsWindows) { throw 'Requires ephemeral Windows CI' }
. (Join-Path $PSScriptRoot 'windows-common.ps1')
Assert-WindowsInteractiveDesktop
if (Test-Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\NativeCage') { throw 'Existing installation' }
$os = Get-CimInstance Win32_OperatingSystem
Write-Host ($os.Caption + ' ' + $os.Version + ' ' + $env:RUNNER_ARCH)
if ($env:RUNNER_ARCH -eq 'ARM64' -and $os.Caption -notmatch 'Windows 11') { throw 'Unexpected ARM image' }
$source = Join-Path $env:RUNNER_TEMP 'pinned'
$setups = @(Get-ChildItem -LiteralPath $source -Recurse -File -Filter 'NativeCage-0.2.7-parallel.7-windows-amd64-setup-unsigned.exe')
$reports = @(Get-ChildItem -LiteralPath $source -Recurse -File -Filter 'haven-idle.json')
if ($setups.Count -ne 1 -or $reports.Count -ne 1) { throw 'Missing or ambiguous inputs' }
$prior = Get-Content -LiteralPath $reports[0].FullName -Raw | ConvertFrom-Json
$installer = $setups[0].FullName
$env:HAVEN_QA_BUILD = 'f5401669a5a02b4f95e75c36d056a3412c000680'
if ($prior.installerSha256 -ne '0406511f40428454a94408e57aff0828e38400daa0aa5ee1d1b15434ed3a1538') { throw 'Wrong build digest' }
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


# Keep the exact verified development installer through the acceptance window.
# It is unsigned. Do not publish it to Releases or the update channel.
$out = Join-Path $env:RUNNER_TEMP 'accepted-build'
$null = New-Item -ItemType Directory -Path $out
Copy-Item -LiteralPath $installer -Destination $out
$file = $setups[0].Name
$sha = (Get-FileHash -LiteralPath (Join-Path $out $file)).Hash.ToLowerInvariant()
if ($sha -ne $prior.installerSha256) { throw 'Staged installer hash mismatch' }
# Preserve all corresponding-source archives beside the unmodified manifest.
$folder = $setups[0].DirectoryName
$manifest = Join-Path $folder 'SHA256SUMS'
$lines = @(Get-Content -LiteralPath $manifest)
$archives = @(Get-ChildItem -LiteralPath $folder -File | Where-Object { $_.Name -match '^(mihomo|qemu)-.+-source\.tar\.gz
@(
  'Haven Windows x64 0.2.7-parallel.7  |  未签名测试包'
  ''
  '仅供 Windows x64 测试，ARM64 不支持。请勿在生产环境使用。'
  '源码提交 f5401669a5a02b4f95e75c36d056a3412c000680'
  '构建 https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/50628002369'
  "安装程序 SHA-256  $sha"
  ''
  '已通过 Windows Server 的安装、工作台、重装、卸载和数据保留测试。'
  'Windows 11 x64 真机连续 24 小时及真实账号端到端验收尚未完成。'
) | Set-Content -LiteralPath (Join-Path $out 'README.txt') -Encoding utf8BOM
Write-Host "STAGED_VERIFIED $sha"
 })
if (!($archives.Name -match '^qemu-') -or !($archives.Name -match '^mihomo-')) { throw 'Missing source family' }
if ($lines.Count -ne ($archives.Count + 1) -or $lines -cnotcontains "$sha  $file") { throw 'Incomplete checksum manifest' }
foreach ($archive in $archives) {
  Copy-Item -LiteralPath $archive.FullName -Destination $out
  $digest = (Get-FileHash -LiteralPath (Join-Path $out $archive.Name)).Hash.ToLowerInvariant()
  if ($lines -cnotcontains "$digest  $($archive.Name)") { throw 'Source integrity check failed' }
}
Copy-Item -LiteralPath $manifest -Destination $out
Write-Output "SOURCES_VERIFIED $($archives.Count)"
@(
  'Haven Windows x64 0.2.7-parallel.7  |  未签名测试包'
  ''
  '仅供 Windows x64 测试，ARM64 不支持。请勿在生产环境使用。'
  '源码提交 f5401669a5a02b4f95e75c36d056a3412c000680'
  '构建 https://github.com/rumpelpalmour757-lgtm/claude-haven/actions/runs/50628002369'
  "安装程序 SHA-256  $sha"
  ''
  '已通过 Windows Server 的安装、工作台、重装、卸载和数据保留测试。'
  'Windows 11 x64 真机连续 24 小时及真实账号端到端验收尚未完成。'
) | Set-Content -LiteralPath (Join-Path $out 'README.txt') -Encoding utf8BOM
Write-Host "STAGED_VERIFIED $sha"
