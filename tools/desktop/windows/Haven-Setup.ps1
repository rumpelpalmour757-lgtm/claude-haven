#requires -Version 5.1
[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidateSet('Seal','Install','Guard','Remove')][string]$Action,
    [switch]$Unattended
)
$ErrorActionPreference = 'Stop'
if (-not [Environment]::Is64BitProcess -or [Environment]::OSVersion.Platform -ne 'Win32NT') { throw '需要 64 位 Windows。' }
$system = [Environment]::SystemDirectory
$env:PSModulePath = "$PSHOME\Modules;$system\WindowsPowerShell\v1.0\Modules"
$env:PATH = "$system;$PSHOME"
$expected = '__HAVEN_SHA256__'
$app = 'Claude Haven'
$exe = 'Claude Haven.exe'
$taskName = 'ClaudeHavenMachineWatch'
$programs = [Environment]::GetFolderPath('ProgramFiles')
$menu = [Environment]::GetFolderPath('CommonPrograms')
$source = Join-Path $PSScriptRoot $app
$install = Join-Path $programs $app
$binary = Join-Path $install $exe
$state = Join-Path $install 'state'
$shortcut = Join-Path $menu "$app.lnk"
$guard = Join-Path $programs 'ClaudeHavenAccountGuard'
$receipt = Join-Path $install '.haven-install'
$service = 'S-1-5-19'
$owner = 'Claude Haven machine monitor v1 '
$admin = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)

function Show-Notice([string]$Text, [switch]$Ask) {
    if ($Unattended) { Write-Host $Text; return }
    $buttons = if ($Ask) { 4 + 32 + 256 } else { 64 }
    $answer = (New-Object -ComObject WScript.Shell).Popup($Text, 0, $app, $buttons)
    if ($Ask) { return $answer -eq 6 }
}

function Assert-Local([string]$Path) {
    if ($Path -notmatch '^[A-Za-z]:\\' -or [IO.DriveInfo]::new($Path.Substring(0,3)).DriveType -ne 'Fixed') {
        throw '请解压到本机固定磁盘。'
    }
    for ($item = [IO.DirectoryInfo]::new($Path); $item; $item = $item.Parent) {
        if (-not $item.Exists -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw '文件夹不可用或经过链接，已停止。'
        }
    }
}

function Assert-Regular([string]$Path) {
    $file = Get-Item -Force -LiteralPath $Path
    if ($file.PSIsContainer -or ($file.Attributes -band [IO.FileAttributes]::ReparsePoint) -or $file.LinkType) {
        throw '文件不是独立的常规文件，已停止。'
    }
}

function Get-Inventory([string]$Root, [switch]$Installed) {
    Assert-Local $Root
    $todo = [Collections.Generic.Stack[string]]::new()
    $todo.Push($Root)
    $lines = [Collections.Generic.List[string]]::new()
    $entries = [Collections.Generic.List[string]]::new()
    $hash = [Security.Cryptography.SHA256]::Create()
    try {
        while ($todo.Count) {
            $dir = $todo.Pop()
            foreach ($file in Get-ChildItem -LiteralPath $dir -Force) {
                if (($file.Attributes -band [IO.FileAttributes]::ReparsePoint) -or $file.LinkType) {
                    throw '发现文件链接，已停止。'
                }
                $relative = $file.FullName.Substring($Root.Length + 1)
                if ($Installed -and $dir -eq $Root -and $relative -in @('state','.haven-install')) { continue }
                if ($dir -eq $Root -and $relative -notin @($exe,'_internal')) { throw '程序目录含未知文件。' }
                $entries.Add($relative)
                if ($file.PSIsContainer) {
                    $lines.Add("D $relative")
                    $todo.Push($file.FullName)
                } else {
                    $inputFile = $file.OpenRead()
                    try { $digest = [BitConverter]::ToString($hash.ComputeHash($inputFile)) }
                    finally { $inputFile.Dispose() }
                    $lines.Add("F $digest $relative")
                }
            }
        }
        if (-not [IO.File]::Exists((Join-Path $Root $exe)) -or -not [IO.Directory]::Exists((Join-Path $Root '_internal'))) {
            throw '缺少主程序或运行库。'
        }
        $lines.Sort([StringComparer]::Ordinal)
        $bytes = [Text.Encoding]::UTF8.GetBytes([string]::Join("`n",$lines.ToArray()))
        $digest = [BitConverter]::ToString($hash.ComputeHash($bytes)).Replace('-','')
        if ($Action -ne 'Seal' -and $digest -cne $expected) { throw '文件与原安装包不一致，请保留现场并核对版本。' }
        return @{Digest=$digest; Entries=$entries}
    } finally { $hash.Dispose() }
}

function Get-Watch {
    try { return $script:scheduler.GetTask($taskName) }
    catch {
        if ($_.Exception.GetBaseException().HResult -eq -2147024894) { return $null }
        throw
    }
}

function Assert-Watch([string]$Id) {
    $job = Get-Watch
    if (-not $job) { throw '找不到本次安装的后台任务。' }
    $def = $job.Definition
    $serviceName = [Security.Principal.SecurityIdentifier]::new($service).Translate([Security.Principal.NTAccount]).Value
    if ($def.RegistrationInfo.Description -cne ($owner + $Id) -or
        $def.Principal.UserId -notin @($service,$serviceName) -or $def.Principal.LogonType -ne 5 -or
        $def.Triggers.Count -ne 1 -or $def.Triggers.Item(1).Type -ne 8 -or
        $def.Actions.Count -ne 1 -or $def.Actions.Item(1).Type -ne 0 -or
        $def.Actions.Item(1).Path -ne $binary -or $def.Actions.Item(1).Arguments -cne '--monitor' -or
        $def.Actions.Item(1).WorkingDirectory -ne $install) {
        throw '同名后台任务不属于本次安装。'
    }
    return $job
}

function Register-Watch([string]$Id) {
    $def = $script:engine.NewTask(0)
    $def.RegistrationInfo.Description = $owner + $Id
    $def.Principal.UserId = $service
    $def.Principal.LogonType = 5
    $def.Principal.RunLevel = 0
    $def.Settings.MultipleInstances = 2
    $def.Settings.StartWhenAvailable = $true
    $def.Settings.DisallowStartIfOnBatteries = $false
    $def.Settings.StopIfGoingOnBatteries = $false
    $def.Settings.ExecutionTimeLimit = 'PT0S'
    $def.Settings.RestartInterval = 'PT1M'
    $def.Settings.RestartCount = 999
    $def.Triggers.Create(8).Enabled = $true
    $exec = $def.Actions.Create(0)
    $exec.Path = $binary
    $exec.Arguments = '--monitor'
    $exec.WorkingDirectory = $install
    # TASK_CREATE only. Never update a task created by someone else.
    [void]$script:scheduler.RegisterTaskDefinition($taskName, $def, 2, $service, $null, 5, $null)
}

function Get-ProgramProcesses {
    Get-CimInstance Win32_Process -Filter "Name = 'Claude Haven.exe'" | Where-Object { $_.ExecutablePath -eq $binary }
}

function Wait-Healthy([string]$Id) {
    $job = Assert-Watch $Id
    [void]$job.Run($null)
    $watch = [Diagnostics.Stopwatch]::StartNew()
    $status = Join-Path $state 'status.json'
    while ($watch.Elapsed.TotalSeconds -lt 45) {
        Start-Sleep -Milliseconds 500
        if (-not [IO.File]::Exists($status)) { continue }
        Assert-Regular $status
        $report = [IO.File]::ReadAllText($status) | ConvertFrom-Json
        if ($report.network -notin @('waiting','tun','mixed','direct','unknown') -or
            $report.timezone -notin @('taipei','check','unknown') -or
            [Math]::Abs([DateTimeOffset]::UtcNow.ToUnixTimeSeconds() - [long]$report.time) -gt 45) { continue }
        foreach ($process in Get-ProgramProcesses) {
            if ($process.CommandLine -notmatch '\s--monitor\s*$') { continue }
            $identity = Invoke-CimMethod -InputObject $process -MethodName GetOwnerSid
            if ($identity.Sid -eq $service -and (Assert-Watch $Id).State -eq 4) { return }
        }
    }
    throw '等待 45 秒后仍未确认后台服务状态。'
}

function Stop-Watch([string]$Id) {
    $job = Assert-Watch $Id
    $job.Stop(0)
    for ($i=0; $i -lt 40; $i++) {
        if (-not @(Get-ProgramProcesses).Count -and (Assert-Watch $Id).State -notin @(2,4)) {
            $script:scheduler.DeleteTask($taskName,0)
            return
        }
        Start-Sleep -Milliseconds 500
    }
    throw '仍有 Claude Haven 窗口或进程运行，未删除程序文件。'
}

function Assert-Shortcut([string]$Id) {
    Assert-Regular $shortcut
    $link = (New-Object -ComObject WScript.Shell).CreateShortcut($shortcut)
    if ($link.Description -cne ($owner + $Id) -or $link.TargetPath -ne $binary -or $link.Arguments -or
        $link.WorkingDirectory -ne $install) { throw '同名快捷方式不属于本次安装。' }
}

function Get-StateFiles {
    Assert-Local $state
    foreach ($file in Get-ChildItem -Force -LiteralPath $state) {
        if ($file.Name -cne 'status.json' -and $file.Name -cnotmatch '^\.status-[a-z0-9_]{8}$') {
            throw '状态目录含未知文件，已停止。'
        }
        try { Assert-Regular $file.FullName; $file.FullName }
        catch [System.Management.Automation.ItemNotFoundException] {
            if ($file.Name -eq 'status.json') { throw }
        }
    }
}

function Remove-Entries($Entries) {
    # Only known, individually inventoried files. Never recurse at deletion.
    for ($i=$Entries.Count-1; $i -ge 0; $i--) {
        $path = Join-Path $install $Entries[$i]
        if ([IO.Directory]::Exists($path)) { Assert-Local $path; [IO.Directory]::Delete($path) }
        else { Assert-Regular $path; [IO.File]::Delete($path) }
    }
}

function Install-App {
    $package = Get-Inventory $source
    if ((Test-Path -LiteralPath $install) -or (Test-Path -LiteralPath $shortcut) -or (Get-Watch)) {
        throw '已有同名目录、任务或快捷方式。为保护原安装，未覆盖。'
    }
    $id = [guid]::NewGuid().ToString('N')
    $created = [Collections.Generic.List[string]]::new()
    $registered = $linked = $marked = $stateCreated = $false
    New-Item -ItemType Directory -Path $install | Out-Null
    try {
        & "$system\icacls.exe" $install /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' '*S-1-5-19:(OI)(CI)RX' '*S-1-5-32-545:(OI)(CI)RX' | Out-Null
        if ($LASTEXITCODE) { throw '无法限制安装目录的写入权限。' }
        foreach ($relative in $package.Entries) {
            $from = Join-Path $source $relative
            $dest = Join-Path $install $relative
            if ([IO.Directory]::Exists($from)) { Assert-Local $from; [void][IO.Directory]::CreateDirectory($dest) }
            else { Assert-Regular $from; [IO.File]::Copy($from,$dest,$false) }
            $created.Add($relative)
        }
        [void](Get-Inventory $install)
        New-Item -ItemType Directory -Path $state | Out-Null
        $stateCreated = $true
        & "$system\icacls.exe" $state /grant:r '*S-1-5-19:(OI)(CI)M' | Out-Null
        if ($LASTEXITCODE) { throw '无法设置后台状态目录权限。' }
        [IO.File]::WriteAllText($receipt, $id, [Text.Encoding]::ASCII)
        $marked = $true
        Register-Watch $id
        $registered = $true
        Wait-Healthy $id
        $temp = Join-Path $menu ("Haven-" + $id + ".lnk")
        $link = (New-Object -ComObject WScript.Shell).CreateShortcut($temp)
        $link.TargetPath = $binary
        $link.WorkingDirectory = $install
        $link.Description = $owner + $id
        $link.Save()
        try { [IO.File]::Move($temp,$shortcut); $linked = $true }
        finally { if ([IO.File]::Exists($temp)) { [IO.File]::Delete($temp) } }
        Assert-Shortcut $id
    } catch {
        if ($linked) { Assert-Shortcut $id; [IO.File]::Delete($shortcut) }
        if ($registered) { Stop-Watch $id }
        if ($stateCreated) {
            foreach ($file in Get-StateFiles) { [IO.File]::Delete($file) }
            [IO.Directory]::Delete($state)
        }
        if ($marked) { [IO.File]::Delete($receipt) }
        Remove-Entries $created
        [IO.Directory]::Delete($install)
        throw
    }
}

function Assert-Installed {
    $package = Get-Inventory $install -Installed
    Assert-Regular $receipt
    $id = [IO.File]::ReadAllText($receipt)
    if ($id -cnotmatch '^[a-f0-9]{32}$') { throw '安装记录无效。' }
    [void](Assert-Watch $id)
    Assert-Shortcut $id
    [void](Get-StateFiles)
    return $id
}

function Invoke-Guard([string]$Mode) {
    [void](Assert-Installed)
    $result = Start-Process -FilePath $binary -ArgumentList $Mode -WorkingDirectory $install -PassThru -Wait
    if ($result.ExitCode -ne 0) { throw '专用保护助手未完成，保留现有程序和基础监测。' }
}

function Add-Protection {
    if ($Unattended) { throw '专用保护需要本人确认。' }
    [void](Assert-Installed)
    $account = 'HavenProtected'
    $description = 'Claude Haven dedicated account'
    $found = @(Get-LocalUser | Where-Object { $_.Name -eq $account })
    if (-not $found.Count) {
        if (-not (Show-Notice "要创建本机标准账户 HavenProtected 吗？请在系统控制台输入两次新账户密码。卸载软件会保留此账户。取消则只保留基础监测。" -Ask)) { return }
        & "$system\net.exe" user $account '*' /add ("/comment:" + $description)
        if ($LASTEXITCODE) { throw '未成功创建专用账户。未修改任何已有账户，基础监测仍可用。' }
    }
    $user = Get-LocalUser -Name $account
    if ($user.Name -cne $account -or $user.Description -cne $description -or -not $user.Enabled) {
        throw '同名用户并非已确认的专用账户，未改变其设置。'
    }
    Invoke-Guard '--guard-install'
}

function Remove-App {
    $id = Assert-Installed
    if (Test-Path -LiteralPath $guard) {
        Assert-Local $guard
        $marker = Join-Path $guard 'desktop.install'
        if (Test-Path -LiteralPath $marker) {
            Assert-Regular $marker
            Invoke-Guard '--guard-remove'
            if (Test-Path -LiteralPath $marker) { throw '尚未确认专用保护已移除。' }
        }
    }
    if (@(Get-ProgramProcesses | Where-Object { $_.CommandLine -notmatch '\s--monitor\s*$' }).Count) {
        throw '请先关闭 Claude Haven 窗口，再卸载。'
    }
    $package = Get-Inventory $install -Installed
    Stop-Watch $id
    Assert-Shortcut $id
    [IO.File]::Delete($shortcut)
    foreach ($file in Get-StateFiles) { [IO.File]::Delete($file) }
    [IO.Directory]::Delete($state)
    Remove-Entries $package.Entries
    [IO.File]::Delete($receipt)
    [IO.Directory]::Delete($install)
}

try {
    Assert-Local $PSScriptRoot
    Assert-Regular $PSCommandPath
    if ($Action -eq 'Seal') {
        if (-not $Unattended -or $env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or $expected -match '^[A-F0-9]{64}$') {
            throw '仅 Windows 托管构建阶段可封装安装程序。'
        }
        $hash = (Get-Inventory $source).Digest
        $text = [IO.File]::ReadAllText($PSCommandPath).Replace($expected, $hash)
        [IO.File]::WriteAllText($PSCommandPath, $text, [Text.UTF8Encoding]::new($true))
        Write-Host 'Desktop payload sealed.'
        exit 0
    }
    if ($expected -cnotmatch '^[A-F0-9]{64}$') { throw '请使用完整的已打包 Windows 版本。' }
    if (-not $admin) {
        if ($Unattended) { throw '此操作需要管理员。' }
        $argsForAdmin = '-NoLogo -NoProfile -File "' + $PSCommandPath + '" -Action ' + $Action
        $child = Start-Process -FilePath "$system\WindowsPowerShell\v1.0\powershell.exe" -ArgumentList $argsForAdmin -WorkingDirectory $system -Verb RunAs -PassThru -Wait
        exit $child.ExitCode
    }
    Assert-Local $programs
    Assert-Local $menu
    $script:engine = New-Object -ComObject Schedule.Service
    $script:engine.Connect()
    $script:scheduler = $script:engine.GetFolder('\')
    if ($Action -eq 'Guard') { Add-Protection; exit 0 }
    if ($Action -eq 'Install') {
        if (-not $Unattended -and -not (Show-Notice '安装 Claude Haven 到所有用户的开始菜单并启用开机后台监测？默认只读取本机状态，不会改动系统代理、路由、时区或防火墙。' -Ask)) { exit 0 }
        Install-App
        Show-Notice '已安装 Claude Haven，后台监测已启动。可在开始菜单打开。'
        if (-not $Unattended -and (Show-Notice '还要启用 Claude 专用账户保护吗？此选项会限制专用账户上网，需要单独设置代理。选择否可稍后运行「专用保护.cmd」。' -Ask)) {
            Add-Protection
        }
    } else {
        if (-not $Unattended -and -not (Show-Notice '卸载 Claude Haven 及本软件安装的专用保护？专用账户和用户数据会保留。请先关闭程序窗口。' -Ask)) { exit 0 }
        Remove-App
        Show-Notice '已卸载 Claude Haven。'
    }
} catch {
    if ($Unattended) { Write-Error ("Setup failed at line " + $_.InvocationInfo.ScriptLineNumber + ": " + $_.Exception.Message) }
    else { Show-Notice ("操作未完成。" + $_.Exception.Message) }
    exit 1
}
