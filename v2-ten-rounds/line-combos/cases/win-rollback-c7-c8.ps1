#requires -Version 7.0
<#
V4 第三项：Windows 回滚 C7/C8 拆分用例（仅交付脚本，本主机未实测）。

授权 Windows 测试机执行前置：
  - 隔离测试机/虚拟机快照可还原；管理员权限仅用于测试证书信任（可选）。
  - 测试专用安装包 0.1.7 与 0.1.8（Build-Package 生成或提供）。
  - 无真实用户数据；全部目录、注册表项、进程为一次性合成对象。
  - 运行前请确保 HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\NativeCage 不存在。

场景（附件三口径）：
  C7        升级失败回滚：0.1.7 -> 0.1.8 startup-failure -> 自动回滚 0.1.7
  C8        保持运行单独拒绝升级：A 的 App 运行中手动安装 0.1.8 -> 拒绝(application_file_in_use)
  C7C8      C7 后立即执行 C8（同一序列），核对 C7 的登记残留是否污染 C8
  B-C8      B 独立环境执行 C8（不经过 C7），登记应保持 0.1.7
  C7-UNINST 回滚后立即卸载：登记、项目、NativeCageData 清理/保留
  C7-UPDATE 回滚后再次更新：成功更新到 0.1.8，登记应变为 0.1.8
  NORM      正常更新：0.1.7 -> 0.1.8 成功，登记应为 0.1.8

断言聚焦 DisplayVersion 与程序版本/更新收据的写入与恢复路径：
  - DisplayVersion 仅在 packaging/windows/Cage.nsi:739 写入；回滚（UpdateInstaller.cs PreserveFiles 调用链）只恢复文件。
  - 更新收据 <install>.cage-installation.json 由 installation-files.ps1:553-562 写入，由 :389-412 读取/删除。
  - 已知缺陷线索（run 49872033321）：C7 回滚后 DisplayVersion 仍为 0.1.8；C8 拒绝本身正确但沿袭 C7 的错值。

本脚本只读宿主；所有写操作限定在 -TestRoot 参数指定的隔离目录。
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$TestRoot,
    [Parameter(Mandatory)][string]$OldSetup,
    [Parameter(Mandatory)][string]$NewSetup,
    [string]$OldVersion = '0.1.7',
    [string]$NewVersion = '0.1.8'
)
$ErrorActionPreference = 'Stop'
if (!$IsWindows) { throw 'This script must run on the authorized Windows test machine.' }
if (!(Test-Path -LiteralPath $OldSetup)) { throw "missing $OldSetup" }
if (!(Test-Path -LiteralPath $NewSetup)) { throw "missing $NewSetup" }
$registration = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\NativeCage'
if (Test-Path $registration) { throw 'Remove the existing Cage registration first; this is a disposable test account.' }
$root = Join-Path $TestRoot ('v4-rollback-' + [guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($root) | Out-Null

function Assert([bool]$Condition, [string]$Message) {
    if (!$Condition) { throw "ASSERTION FAILED: $Message" }
    Write-Host "PASS: $Message"
}
function Read-DisplayVersion {
    if (!(Test-Path $registration)) { return $null }
    (Get-ItemProperty $registration -ErrorAction Stop).DisplayVersion
}
function Read-ProgramVersion([string]$Target) {
    [Diagnostics.FileVersionInfo]::GetVersionInfo((Join-Path $Target 'NativeCage.exe')).ProductVersion
}
function Install([string]$Setup, [string]$Target, [string]$Diag) {
    $start = [Diagnostics.ProcessStartInfo]::new($Setup)
    $start.UseShellExecute = $false
    $start.WorkingDirectory = $root
    $start.Arguments = '/S /DESKTOPSHORTCUT=0 /STARTMENUSHORTCUT=0 /DIAGNOSTICS="' + $Diag + '" /D=' + $Target
    $p = [Diagnostics.Process]::Start($start)
    try {
        Assert ($p.WaitForExit(180000)) 'installer exited within timeout'
        return $p.ExitCode
    } finally { $p.Dispose() }
}
function Write-File([string]$Path, [string]$Value) {
    [IO.Directory]::CreateDirectory((Split-Path $Path -Parent)) | Out-Null
    [IO.File]::WriteAllText($Path, $Value)
}
function New-Scenario([string]$Name) {
    $scenario = Join-Path $root $Name
    $target = Join-Path $scenario 'installed application'
    $profile = Join-Path $scenario 'selected profile'
    [IO.Directory]::CreateDirectory($scenario) | Out-Null
    @{scenario = $scenario; target = $target; profile = $profile}
}
function Assert-RollbackState([string]$Target, [string]$ExpectedVersion, [string]$Scenario) {
    Assert ((Read-ProgramVersion $Target) -eq $ExpectedVersion) "$Scenario program version is $ExpectedVersion"
    Assert ((Get-Content -LiteralPath (Join-Path $Target 'my-project/work.txt') -Raw) -eq 'original project') "$Scenario project preserved"
    Assert ((Get-Content -LiteralPath (Join-Path $Target 'NativeCageData/state/persistent.img') -Raw) -eq 'existing-disk') "$Scenario NativeCageData preserved"
    Assert (!(Test-Path -LiteralPath ($Target + '.cage-installation.json'))) "$Scenario no blocking receipt"
    Assert (@(Get-ChildItem -LiteralPath (Split-Path $Target -Parent) -Directory -Filter '*.restore-*').Count -eq 0) "$Scenario no .restore-* leftover"
    Assert ((Get-ItemProperty $registration).InstallLocation -eq $Target) "$Scenario InstallLocation unchanged"
}

$cases = @()
# ---- C7: upgrade failure -> rollback ----
$c7 = New-Scenario 'C7'
$null = Install $OldSetup $c7.target (Join-Path $c7.profile 'initial.json')
Write-File (Join-Path $c7.target 'my-project/work.txt') 'original project'
Write-File (Join-Path $c7.target 'NativeCageData/state/persistent.img') 'existing-disk'
$fixture = Join-Path $c7.profile 'fixture.json'
Write-File $fixture (@{mode='startup-failure'; installer=$NewSetup} | ConvertTo-Json)
# start-update drives the real AppUpdater fixture flow
$exe = Join-Path $c7.target 'NativeCage.exe'
$start = [Diagnostics.ProcessStartInfo]::new($exe); $start.UseShellExecute=$false; $start.WorkingDirectory=$root
$start.Environment['NATIVECAGE_CONFIG'] = [IO.Path]::GetRelativePath($root, (Join-Path $c7.profile 'config.json'))
$start.ArgumentList.Add('--start-update')
$parent = [Diagnostics.Process]::Start($start)
Assert ($parent.WaitForExit(180000)) 'C7 updater finished'
Assert ($parent.ExitCode -eq 1) 'C7 reported update failure'
Assert-RollbackState $c7.target $OldVersion 'C7'
# KNOWN DEFECT CHECK (task lead: DisplayVersion not restored by rollback):
$c7Display = Read-DisplayVersion
$cases += [ordered]@{case='C7'; displayVersion=$c7Display; expected=$OldVersion; matches=($c7Display -eq $OldVersion)}
Assert ($c7Display -eq $OldVersion) 'C7 DisplayVersion restored to 0.1.7 (known defect if false: rollback does not touch registry)'

# ---- C8: running App refuses upgrade ----
$c8 = New-Scenario 'C8'
$null = Install $OldSetup $c8.target (Join-Path $c8.profile 'initial.json')
$running = [Diagnostics.Process]::Start([Diagnostics.ProcessStartInfo]@{FileName=(Join-Path $c8.target 'NativeCage.exe'); UseShellExecute=$false; WorkingDirectory=$c8.target})
try {
    Start-Sleep -Seconds 2
    $exit = Install $NewSetup $c8.target (Join-Path $c8.profile 'update.json')
    Assert ($exit -eq 2) 'C8 installer refused while app running (application_file_in_use)'
    Assert ((Read-ProgramVersion $c8.target) -eq $OldVersion) 'C8 program unchanged'
    $c8Display = Read-DisplayVersion
    $cases += [ordered]@{case='C8'; displayVersion=$c8Display; expected=$OldVersion; matches=($c8Display -eq $OldVersion)}
    Assert ($c8Display -eq $OldVersion) 'C8 DisplayVersion is 0.1.7 (independent run)'
} finally { if ($running -and !$running.HasExited) { $running.Kill(); $running.WaitForExit() }; $running?.Dispose() }

# ---- C7 -> C8 same sequence ----
$c78 = New-Scenario 'C7C8'
$null = Install $OldSetup $c78.target (Join-Path $c78.profile 'initial.json')
Write-File (Join-Path $c78.target 'my-project/work.txt') 'original project'
Write-File (Join-Path $c78.target 'NativeCageData/state/persistent.img') 'existing-disk'
Write-File (Join-Path $c78.profile 'fixture.json') (@{mode='startup-failure'; installer=$NewSetup} | ConvertTo-Json)
$p2 = [Diagnostics.Process]::Start([Diagnostics.ProcessStartInfo]@{FileName=(Join-Path $c78.target 'NativeCage.exe'); UseShellExecute=$false; WorkingDirectory=$root})
$p2.Environment['NATIVECAGE_CONFIG'] = [IO.Path]::GetRelativePath($root, (Join-Path $c78.profile 'config.json'))
$p2.ArgumentList.Add('--start-update')
Assert ($p2.WaitForExit(180000) -and $p2.ExitCode -eq 1) 'C7C8 rollback step completed'
Assert-RollbackState $c78.target $OldVersion 'C7C8-after-rollback'
$running2 = [Diagnostics.Process]::Start([Diagnostics.ProcessStartInfo]@{FileName=(Join-Path $c78.target 'NativeCage.exe'); UseShellExecute=$false; WorkingDirectory=$c78.target})
try {
    Start-Sleep -Seconds 2
    $exit2 = Install $NewSetup $c78.target (Join-Path $c78.profile 'update2.json')
    Assert ($exit2 -eq 2) 'C7C8 second step refused while app running'
    $c78Display = Read-DisplayVersion
    $cases += [ordered]@{case='C7C8'; displayVersion=$c78Display; expected=$OldVersion; matches=($c78Display -eq $OldVersion)}
    Assert ($c78Display -eq $OldVersion) 'C7C8 DisplayVersion not polluted by C7 (known defect if false)'
} finally { if ($running2 -and !$running2.HasExited) { $running2.Kill(); $running2.WaitForExit() }; $running2?.Dispose() }

# ---- B independent C8 (no C7 first) ----
$bc8 = New-Scenario 'B-C8'
$null = Install $OldSetup $bc8.target (Join-Path $bc8.profile 'initial.json')
$running3 = [Diagnostics.Process]::Start([Diagnostics.ProcessStartInfo]@{FileName=(Join-Path $bc8.target 'NativeCage.exe'); UseShellExecute=$false; WorkingDirectory=$bc8.target})
try {
    Start-Sleep -Seconds 2
    $exit3 = Install $NewSetup $bc8.target (Join-Path $bc8.profile 'update.json')
    Assert ($exit3 -eq 2) 'B-C8 installer refused while app running'
    Assert ((Read-ProgramVersion $bc8.target) -eq $OldVersion) 'B-C8 program unchanged'
    Assert ((Read-DisplayVersion) -eq $OldVersion) 'B-C8 DisplayVersion 0.1.7'
} finally { if ($running3 -and !$running3.HasExited) { $running3.Kill(); $running3.WaitForExit() }; $running3?.Dispose() }

# ---- rollback then uninstall ----
$c7u = New-Scenario 'C7-UNINST'
$null = Install $OldSetup $c7u.target (Join-Path $c7u.profile 'initial.json')
Write-File (Join-Path $c7u.target 'my-project/work.txt') 'original project'
Write-File (Join-Path $c7u.target 'NativeCageData/state/persistent.img') 'existing-disk'
Write-File (Join-Path $c7u.profile 'fixture.json') (@{mode='startup-failure'; installer=$NewSetup} | ConvertTo-Json)
$p3 = [Diagnostics.Process]::Start([Diagnostics.ProcessStartInfo]@{FileName=(Join-Path $c7u.target 'NativeCage.exe'); UseShellExecute=$false; WorkingDirectory=$root})
$p3.Environment['NATIVECAGE_CONFIG'] = [IO.Path]::GetRelativePath($root, (Join-Path $c7u.profile 'config.json'))
$p3.ArgumentList.Add('--start-update')
Assert ($p3.WaitForExit(180000) -and $p3.ExitCode -eq 1) 'C7-UNINST rollback completed'
$uninst = Join-Path $c7u.target 'Uninstall.exe'
$u = [Diagnostics.Process]::Start([Diagnostics.ProcessStartInfo]@{FileName=$uninst; UseShellExecute=$false; Arguments='/S'})
Assert ($u.WaitForExit(180000) -and $u.ExitCode -eq 0) 'C7-UNINST uninstall succeeded'
Assert (!(Test-Path $registration)) 'C7-UNINST registration removed'
Assert (!(Test-Path (Join-Path $c7u.target 'program.txt'))) 'C7-UNINST program removed'
Assert ((Get-Content -LiteralPath (Join-Path $c7u.target 'my-project/work.txt') -Raw) -eq 'original project') 'C7-UNINST project preserved'

# ---- rollback then successful update ----
$c7up = New-Scenario 'C7-UPDATE'
$null = Install $OldSetup $c7up.target (Join-Path $c7up.profile 'initial.json')
Write-File (Join-Path $c7up.target 'my-project/work.txt') 'original project'
Write-File (Join-Path $c7up.profile 'fixture.json') (@{mode='startup-failure'; installer=$NewSetup} | ConvertTo-Json)
$p4 = [Diagnostics.Process]::Start([Diagnostics.ProcessStartInfo]@{FileName=(Join-Path $c7up.target 'NativeCage.exe'); UseShellExecute=$false; WorkingDirectory=$root})
$p4.Environment['NATIVECAGE_CONFIG'] = [IO.Path]::GetRelativePath($root, (Join-Path $c7up.profile 'config.json'))
$p4.ArgumentList.Add('--start-update')
Assert ($p4.WaitForExit(180000) -and $p4.ExitCode -eq 1) 'C7-UPDATE rollback completed'
Write-File (Join-Path $c7up.profile 'fixture.json') (@{mode='success'; installer=$NewSetup} | ConvertTo-Json)
$p5 = [Diagnostics.Process]::Start([Diagnostics.ProcessStartInfo]@{FileName=(Join-Path $c7up.target 'NativeCage.exe'); UseShellExecute=$false; WorkingDirectory=$root})
$p5.Environment['NATIVECAGE_CONFIG'] = [IO.Path]::GetRelativePath($root, (Join-Path $c7up.profile 'config.json'))
$p5.ArgumentList.Add('--start-update')
Assert ($p5.WaitForExit(180000) -and $p5.ExitCode -eq 0) 'C7-UPDATE succeeded after rollback'
Assert ((Read-ProgramVersion $c7up.target) -eq $NewVersion) 'C7-UPDATE program 0.1.8'
Assert ((Read-DisplayVersion) -eq $NewVersion) 'C7-UPDATE DisplayVersion 0.1.8'

# ---- normal update ----
$norm = New-Scenario 'NORM'
$null = Install $OldSetup $norm.target (Join-Path $norm.profile 'initial.json')
Write-File (Join-Path $norm.profile 'fixture.json') (@{mode='success'; installer=$NewSetup} | ConvertTo-Json)
$p6 = [Diagnostics.Process]::Start([Diagnostics.ProcessStartInfo]@{FileName=(Join-Path $norm.target 'NativeCage.exe'); UseShellExecute=$false; WorkingDirectory=$root})
$p6.Environment['NATIVECAGE_CONFIG'] = [IO.Path]::GetRelativePath($root, (Join-Path $norm.profile 'config.json'))
$p6.ArgumentList.Add('--start-update')
Assert ($p6.WaitForExit(180000) -and $p6.ExitCode -eq 0) 'NORM update succeeded'
Assert ((Read-ProgramVersion $norm.target) -eq $NewVersion) 'NORM program 0.1.8'
Assert ((Read-DisplayVersion) -eq $NewVersion) 'NORM DisplayVersion 0.1.8'

$report = Join-Path $root 'rollback-cases-report.json'
$cases | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath $report
Write-Host "Wrote $report"
Write-Host 'NOTE: this file was delivered but NOT executed on this host (see addendum-v4-windows-rollback.md).'
