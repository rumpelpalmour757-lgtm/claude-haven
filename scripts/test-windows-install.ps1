#requires -Version 7.0
# Runs only on a disposable Windows test user. The optional check boots two networkless guests.
[CmdletBinding()]
param([Parameter(Mandatory)][string]$Installer, [switch]$RequireSignedQemu, [switch]$TestIdleGuest)
. (Join-Path $PSScriptRoot 'windows-common.ps1')
if (-not $IsWindows) { throw 'Installation smoke tests must run on Windows.' }
# Exercise QEMU's bundled firmware lookup from a path outside Windows-1252.
$target = Join-Path $env:LOCALAPPDATA ('Programs/Cage-测试-' + [guid]::NewGuid().ToString('N'))
$savedKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\NativeCage'
if (Test-Path $savedKey) { throw 'Use a disposable Windows user without an existing installation.' }
$desktopDirectory = [Environment]::GetFolderPath('DesktopDirectory')
$programs = [Environment]::GetFolderPath('Programs')
$desktopShortcut = Join-Path $desktopDirectory 'Claude Haven.lnk'
$startMenuDirectory = Join-Path $programs 'Claude Haven'
$legacyDesktop = Join-Path $desktopDirectory 'NativeCage.lnk'
$legacyMenu = Join-Path $programs 'NativeCage'
foreach ($path in @($desktopShortcut, $startMenuDirectory, $legacyDesktop, $legacyMenu)) {
    if (Test-Path -LiteralPath $path) { throw "Use a disposable test account without existing application shortcuts: $path" }
}
$fixture = Join-Path $PSScriptRoot 'personal-data-fixture.mjs'
$manifest = Join-Path ([IO.Path]::GetTempPath()) ('cage-personal-data-' + [guid]::NewGuid().ToString('N') + '.json')
Invoke-BuildTool 'node' @($fixture, 'seed', $env:USERPROFILE, $manifest)
function Assert-PersonalData {
    Invoke-BuildTool 'node' @($fixture, 'verify', $env:USERPROFILE, $manifest)
}
function Run-Installer {
    param([switch]$Update, [int]$ExpectedExitCode = 0, [string[]]$ShortcutOptions = @())
    $installationReport = Join-Path (Get-WindowsWorkbenchTestBase) ('cage-smoke-installation-' + [guid]::NewGuid().ToString('N') + '.json')
    $arguments = @('/S', ('/DIAGNOSTICS="' + $installationReport + '"'))
    if ($Update) { $arguments += '/UPDATE' }
    $arguments += $ShortcutOptions
    $arguments += "/D=$target"
    $process = Start-Process -FilePath $Installer -ArgumentList $arguments -PassThru
    if (-not $process.WaitForExit(300000)) { throw 'Installer exceeded five minutes.' }
    if ($process.ExitCode -ne $ExpectedExitCode) {
        foreach ($path in @($installationReport, "$installationReport.helper.json")) {
            try {
                if ((Test-Path -LiteralPath $path -PathType Leaf) -and (Get-Item -LiteralPath $path).Length -le 8192) {
                    $value = Get-Content -LiteralPath $path -Raw | ConvertFrom-Json -AsHashtable
                    $safe = @{phase = $value['phase']; status = $value['status']; helperExit = $value['helperExit']; operation = $value['operation']; pointerSize = $value['pointerSize']}
                    if ($value['errors']) { $safe.errors = @($value['errors'] | Select-Object -First 4 | ForEach-Object { @{type = $_['type']; hresult = $_['hresult']} }) }
                    Write-Host ('Cage installer diagnostic: ' + ($safe | ConvertTo-Json -Depth 4 -Compress))
                }
            } catch { Write-Warning 'The bounded installer diagnostic could not be read.' }
        }
        throw "Installer returned $($process.ExitCode), expected $ExpectedExitCode"
    }
}
function Assert-Shortcuts {
    param([bool]$Desktop, [bool]$StartMenu)
    if ((Test-Path -LiteralPath $desktopShortcut) -ne $Desktop) { throw 'Desktop shortcut differs from the installer selection.' }
    if ((Test-Path -LiteralPath $legacyMenu) -or (Test-Path -LiteralPath $legacyDesktop)) { throw 'Legacy shortcuts were not migrated.' }
    foreach ($name in @('Claude Haven.lnk', 'Uninstall Claude Haven.lnk')) {
        if ((Test-Path -LiteralPath (Join-Path $startMenuDirectory $name)) -ne $StartMenu) { throw "Start menu shortcut differs from the installer selection: $name" }
    }
    if ($Desktop) {
        $shell = New-Object -ComObject Shell.Application
        $desktopFolder = $shell.NameSpace((Split-Path $desktopShortcut -Parent))
        $shortcut = $desktopFolder.ParseName((Split-Path $desktopShortcut -Leaf))
        $actual = $shortcut.ExtendedProperty('System.Link.TargetParsingPath')
        $expected = Join-Path $target 'NativeCage.exe'
        if ($actual -ne $expected) { throw "Expected the desktop shortcut to target '$expected', got '$actual'." }
    }
}
# Cover the directory-picker path where the user creates an empty folder first.
. (Join-Path $PSScriptRoot 'windows-install-fixture.ps1')
New-UserInstallFixture $target
Run-Installer
Assert-PersonalData
Assert-Shortcuts $true $true
if ((Get-ItemProperty $savedKey).DisplayName -ne 'Claude Haven') { throw 'Windows registration has the wrong display name.' }
if ([Diagnostics.FileVersionInfo]::GetVersionInfo((Join-Path $target 'NativeCage.exe')).ProductName -ne 'Claude Haven') { throw 'Incorrect launcher product metadata.' }
if (-not (Test-Path -LiteralPath (Join-Path $target 'NativeCage.exe'))) { throw 'Installer did not create NativeCage.exe.' }
Invoke-BuildTool (Join-Path $target 'resources/ncage.exe') @('--help')
Invoke-BuildTool (Join-Path $target 'resources/ncage.exe') @('verify-vm-assets')
Invoke-BuildTool (Join-Path $target 'resources/ncage.exe') @('verify-web-assets')
Invoke-BuildTool (Join-Path $target 'resources/mihomo.exe') @('-v')
$qemu = Join-Path $target 'resources/runtime/qemu'
function Assert-InstalledQemu {
    if ($RequireSignedQemu) {
        foreach ($file in (Get-WindowsQemuBinaries $qemu)) { Assert-CageReleaseSignature $file.FullName }
    }
    Assert-WindowsQemuRuntime $qemu -Firmware
}
Assert-InstalledQemu
if ($TestIdleGuest) {
    if (-not $env:RUNNER_TEMP) { throw 'A disposable runner temp directory is required.' }
    $image = Join-Path $env:RUNNER_TEMP 'idle-guest'
    $report = Join-Path $env:RUNNER_TEMP 'haven-idle.json'
    $installedQemu = Join-Path $qemu 'qemu-system-x86_64.exe'
    $runner = Join-Path $PSScriptRoot 'vm-idle/qemu.mjs'
    Write-Host 'Checking concurrent writes, idle pause and wake with the installed QEMU.'
    Invoke-BuildTool 'node' @($runner, $image, $installedQemu, $report)
    $result = Get-Content -LiteralPath $report -Raw | ConvertFrom-Json -AsHashtable
    if ($result.host -ne 'win32' -or $result.arch -ne 'x64' -or -not $result.sameBoot -or
        -not $result.sameWorker -or -not $result.continuousSequence -or -not $result.verifiedGuestFile -or $result.postWakeWrites -lt 5) {
        throw 'Windows VM acceptance evidence is incomplete.'
    }
    if ($result.simultaneousBusyMs -lt 30000 -or -not $result.peer.sameBoot -or -not $result.peer.sameWorker -or
        -not $result.peer.continuousSequence -or -not $result.peer.verifiedGuestFile -or $result.peer.postWakeWrites -lt 5) {
        throw 'Concurrent Windows VM acceptance evidence is incomplete.'
    }
    $result.commit = $env:CAGE_BUILD_REF
    $result.installerSha256 = (Get-FileHash -LiteralPath $Installer -Algorithm SHA256).Hash
    $result.qemuSha256 = (Get-FileHash -LiteralPath $installedQemu -Algorithm SHA256).Hash
    $result | ConvertTo-Json | Set-Content -LiteralPath $report -Encoding utf8
}
Invoke-BuildTool (Join-Path $target 'resources/runtime/openssh/ssh.exe') @('-V')
foreach ($name in @('conpty.dll', 'OpenConsole.exe')) {
    $conptyFile = Join-Path $target "resources/runtime/conpty/$name"
    if (-not (Test-Path -LiteralPath $conptyFile -PathType Leaf)) { throw "Installer did not include $conptyFile" }
}
$conptyLicense = Join-Path $target 'resources/licenses/conpty/LICENSE'
if (-not (Test-Path -LiteralPath $conptyLicense -PathType Leaf)) { throw "Installer did not include $conptyLicense" }
# Use the same isolated profile, process lifetime and retained diagnostics as
# build acceptance. The pre-existing default profile holds preservation markers.
Assert-WindowsWorkbench -AppDirectory $target
Assert-PersonalData
# A locked installed executable must fail before replacing the installation.
$before = (Get-FileHash -LiteralPath (Join-Path $target 'NativeCage.exe') -Algorithm SHA256).Hash
$locked = [IO.File]::Open((Join-Path $target 'NativeCage.exe'), [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]::Read)
try { Run-Installer -Update -ExpectedExitCode 2 } finally { $locked.Dispose() }
Assert-PersonalData
if ((Get-FileHash -LiteralPath (Join-Path $target 'NativeCage.exe') -Algorithm SHA256).Hash -ne $before) { throw 'Failed update replaced the existing application.' }
# Recreate the previous display name and links without stored shortcut preferences.
Rename-Item -LiteralPath $desktopShortcut -NewName 'NativeCage.lnk'
Rename-Item -LiteralPath (Join-Path $startMenuDirectory 'Claude Haven.lnk') -NewName 'NativeCage.lnk'
Rename-Item -LiteralPath (Join-Path $startMenuDirectory 'Uninstall Claude Haven.lnk') -NewName 'Uninstall NativeCage.lnk'
Rename-Item -LiteralPath $startMenuDirectory -NewName 'NativeCage'
Set-ItemProperty -LiteralPath $savedKey -Name DisplayName -Value 'NativeCage'
Remove-ItemProperty -LiteralPath $savedKey -Name DesktopShortcut,StartMenuShortcuts
# Reinstall through the real atomic replacement path. User data must survive.
Run-Installer -Update
Assert-InstalledQemu
Assert-PersonalData
Assert-Shortcuts $true $true
Run-Installer -Update -ShortcutOptions @('/DESKTOPSHORTCUT=0', '/STARTMENUSHORTCUT=0')
Assert-Shortcuts $false $false
Run-Installer -Update
Assert-Shortcuts $false $false
Run-Installer -Update -ShortcutOptions @('/DESKTOPSHORTCUT=1', '/STARTMENUSHORTCUT=0')
Assert-Shortcuts $true $false
Run-Installer -Update -ShortcutOptions @('/DESKTOPSHORTCUT=0', '/STARTMENUSHORTCUT=1')
Assert-Shortcuts $false $true
Run-Installer -Update -ShortcutOptions @('/DESKTOPSHORTCUT=1', '/STARTMENUSHORTCUT=1')
Assert-Shortcuts $true $true
Assert-PersonalData
$uninstall = Start-Process -FilePath (Join-Path $target 'Uninstall.exe') -ArgumentList @('/S') -PassThru
if (-not $uninstall.WaitForExit(120000) -or $uninstall.ExitCode -ne 0) { throw 'Uninstall failed.' }
# NSIS may relaunch its uninstaller from TEMP so that it can delete the original.
# The launcher can disappear before the worker clears registration and shortcuts.
$deadline = [DateTime]::UtcNow.AddSeconds(120)
while (((Test-Path -LiteralPath $target) -or (Test-Path $savedKey) -or
        (Test-Path -LiteralPath $desktopShortcut) -or (Test-Path -LiteralPath $startMenuDirectory)) -and
        [DateTime]::UtcNow -lt $deadline) { Start-Sleep -Milliseconds 200 }
if (Test-Path -LiteralPath (Join-Path $target 'NativeCage.exe')) { throw 'Uninstall left NativeCage.exe behind.' }
if (Test-Path -LiteralPath (Join-Path $target 'Uninstall.exe')) { throw 'Uninstall left its launcher behind.' }
if (Test-Path -LiteralPath $target) { throw 'Uninstall left packaged files or directories that would block installation into the same folder.' }
if (Test-Path $savedKey) { throw 'Uninstall left the Cage registration behind.' }
Assert-PersonalData
Assert-Shortcuts $false $false
Write-Host 'Install, WebView2 workbench, reinstall, uninstall and user-data preservation passed.'
