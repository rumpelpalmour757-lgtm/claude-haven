#requires -Version 7.0
# Round 3 independent test for #5 and #14. Test code only: it runs the
# shipped updater, helper and installer unchanged and never edits them.
#
# Two throwaway standard Windows accounts, A and B, each get their own folder
# under an isolated test root. B keeps an App, a visible window, a background
# task, its files, its installation and an earlier update backup running or
# in place, while A's updates fail, are cancelled, roll back, or meet a helper
# that stops answering. After every scenario the test checks that nothing of
# B's changed. Every read of a child's output has a time limit, and the end of
# the run removes only what this run created: its two accounts and their
# profiles, its processes, its folders, its temporary certificate trust and
# compiler folders it saw being made.
#
# -Suite compat runs the P2 compatibility paths instead: one installation of
# A's is installed, updated by the App, refused uninstall while running or
# mid-update, uninstalled, installed again into the folder that kept its data,
# rolled back, refused a manual upgrade while running, upgraded by hand and
# uninstalled again; then installed, rolled back and uninstalled straight away;
# then installed, rolled back and updated again, with A's files, settings and
# backups and B's whole state checked after every step.
#
# It needs an elevated, disposable Windows runner (GitHub Actions) or
# -DisposableMachine on an isolated test machine. Never run it on a computer
# that anyone uses.
[CmdletBinding()]
param(
    [switch]$DisposableMachine,
    [ValidateRange(1, 50)][int]$StressRounds = 5,
    [ValidateSet('update', 'compat')][string]$Suite = 'update',
    [string]$ReportDirectory
)
$ErrorActionPreference = 'Stop'
if (!$IsWindows) { throw 'This test needs Windows.' }
if ($env:GITHUB_ACTIONS -ne 'true' -and !$DisposableMachine) { throw 'Use -DisposableMachine only on an isolated Windows test machine.' }
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
try { $administrator = [Security.Principal.WindowsPrincipal]::new($identity).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator) }
finally { $identity.Dispose() }
if (!$administrator) { throw 'Creating the test accounts needs an elevated runner.' }

$repository = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
Add-Type -Path (Join-Path $PSScriptRoot 'Hvr3Support.cs')
$runId = [guid]::NewGuid().ToString('N')
$script:Root = Join-Path $env:SystemDrive ('hvr3-' + $runId.Substring(0, 12))
$reportBase = if ($ReportDirectory) { $ReportDirectory } elseif ($env:RUNNER_TEMP) { $env:RUNNER_TEMP } else { [IO.Path]::GetTempPath() }
$script:Started = [Collections.Generic.List[object]]::new()
$script:Scenarios = [Collections.Generic.List[object]]::new()
$script:Major = [Collections.Generic.List[string]]::new()
$script:Redactions = [ordered]@{}
$script:Halted = $false
$script:Current = $null
$script:Users = [ordered]@{}
$script:SeenCompilerFolders = [Collections.Generic.List[string]]::new()
$certificate = $null
$cleanup = [ordered]@{}
$startedUtc = [DateTime]::UtcNow
$systemTemp = Join-Path $env:SystemRoot 'Temp'

# --- Redaction and reporting -------------------------------------------------

function Add-Redaction([string]$Value, [string]$Token) {
    if ([string]::IsNullOrEmpty($Value) -or $Value.Length -lt 3) { return }
    $script:Redactions[$Value] = $Token
    # The report is JSON, where a backslash is escaped.
    if ($Value.Contains('\')) { $script:Redactions[$Value.Replace('\', '\\')] = $Token }
}
function Protect-Text([string]$Text) {
    if ($null -eq $Text) { return $null }
    foreach ($key in @($script:Redactions.Keys | Sort-Object Length -Descending)) {
        $Text = $Text.Replace($key, $script:Redactions[$key], [StringComparison]::OrdinalIgnoreCase)
    }
    return $Text
}
function Log([string]$Text) { Write-Host (Protect-Text $Text) }

Add-Redaction $env:USERPROFILE '<runner-profile>'
Add-Redaction $env:USERNAME '<runner-account>'
Add-Redaction $env:COMPUTERNAME '<host>'
Add-Redaction $env:RUNNER_TEMP '<runner-temp>'
Add-Redaction $env:GITHUB_WORKSPACE '<workspace>'
Add-Redaction $script:Root '<test-root>'

function Check([bool]$Value, [string]$Text, [switch]$Hard) {
    $script:Current.checks.Add([ordered]@{ ok = $Value; text = $Text })
    if ($Value) { Log "  ok: $Text"; return }
    Log "  FAIL: $Text"
    if ($Hard) { throw "Required check failed: $Text" }
}
function Note([string]$Key, $Value) { $script:Current.evidence[$Key] = $Value }

$script:ReportErrors = [Collections.Generic.List[string]]::new()
$script:ReportPath = Join-Path $reportBase ('hvr3-pr5-pr14-' + $(if ($Suite -eq 'compat') { 'compat-' } else { '' }) + $(if ($env:ImageOS) { $env:ImageOS } else { 'local' }) + '-' +
    $(if ($env:HVR3_BASE_COMMIT) { $env:HVR3_BASE_COMMIT.Substring(0, 7) } else { 'unknown' }) + '.json')
# Saved after every scenario, before cleanup and at the end, so a crash or a cleanup
# error still leaves every finished scenario's result. A failed save is recorded, never ignored.
function Save-Report([string]$Stage) {
    try {
        $report = [ordered]@{
            test = $(if ($Suite -eq 'compat') { 'R3 P2 two-account install, upgrade, uninstall and rollback (independent)' } else { 'R3 #5/#14 two-account update isolation (independent)' }); suite = $Suite; stage = $Stage; environment = $script:Environment
            runError = $script:RunError; majorProblems = @($script:Major); scenarios = @($script:Scenarios); cleanup = $cleanup
            reportErrors = @($script:ReportErrors); startedUtc = $startedUtc.ToString('o'); savedUtc = [DateTime]::UtcNow.ToString('o')
        }
        $json = Protect-Text ($report | ConvertTo-Json -Depth 12)
        $temporary = $script:ReportPath + '.part'
        [IO.File]::WriteAllText($temporary, $json)
        [IO.File]::Move($temporary, $script:ReportPath, $true)
        return $true
    } catch {
        $script:ReportErrors.Add("${Stage}: $($_.Exception.Message)")
        Log "  REPORT NOT SAVED ($Stage): $($_.Exception.Message)"
        return $false
    }
}

function Invoke-Scenario([string]$Id, [string]$Issue, [string]$Title, [string]$Expect, [scriptblock]$Body, [switch]$IgnoreRegistration, [switch]$SkipOtherAccountCheck) {
    $scenario = [ordered]@{
        id = $Id; issue = $Issue; title = $Title; expected = $Expect; status = 'pass'
        checks = [Collections.Generic.List[object]]::new(); evidence = [ordered]@{}; seconds = 0
    }
    if ($script:Halted) {
        $scenario.status = 'skipped'
        $scenario.evidence.reason = 'Stopped after a change to the other account (major problem).'
        $script:Scenarios.Add($scenario); Log "=== $Id skipped (halted)"; [void](Save-Report "after $Id"); return
    }
    $script:Current = $scenario
    $watch = [Diagnostics.Stopwatch]::StartNew()
    Log "=== $Id [$Issue] $Title"
    try { & $Body }
    catch {
        $scenario.status = 'fail'
        $scenario.error = $_.Exception.Message
        $scenario.errorAt = $_.InvocationInfo.PositionMessage
        Log "  ERROR: $($_.Exception.Message)"
    }
    finally { $watch.Stop(); $scenario.seconds = [math]::Round($watch.Elapsed.TotalSeconds, 1) }
    if ($script:BBaseline -and !$SkipOtherAccountCheck) {
        try { Assert-OtherAccountUnchanged -IgnoreRegistration:$IgnoreRegistration }
        catch { Check $false ("Could not check the other account: " + $_.Exception.Message) }
    }
    if ($scenario.status -eq 'pass' -and @($scenario.checks | Where-Object { !$_.ok }).Count) { $scenario.status = 'fail' }
    if ($scenario.status -eq 'pass' -and $scenario.evidence.Contains('coverage') -and $scenario.evidence.coverage -eq 'not-covered') { $scenario.status = 'not-covered' }
    $script:Scenarios.Add($scenario)
    Log ("=== {0}: {1} ({2}s)" -f $Id, $scenario.status, $scenario.seconds)
    [void](Save-Report "after $Id")
}

# --- Files ---------------------------------------------------------------

function Write-Text([string]$Path, [string]$Value) {
    [IO.Directory]::CreateDirectory((Split-Path $Path -Parent)) | Out-Null
    [IO.File]::WriteAllText($Path, $Value)
}
function Read-Shared([string]$Path) {
    $stream = [IO.File]::Open($Path, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]::ReadWrite -bor [IO.FileShare]::Delete)
    try { $reader = [IO.StreamReader]::new($stream); return $reader.ReadToEnd() } finally { $stream.Dispose() }
}
function Read-Json([string]$Path) {
    try { return (Read-Shared $Path) | ConvertFrom-Json } catch { return $null }
}
function Wait-Json([string]$Path, [int]$Seconds = 180, [string]$FailurePath) {
    $deadline = [DateTime]::UtcNow.AddSeconds($Seconds)
    while ($true) {
        if ($FailurePath -and [IO.File]::Exists($FailurePath)) {
            $failure = Read-Json $FailurePath
            throw "The updater reported failure: $($failure.message)"
        }
        if ([IO.File]::Exists($Path)) { $value = Read-Json $Path; if ($null -ne $value) { return $value } }
        if ([DateTime]::UtcNow -ge $deadline) { throw "Timed out after $Seconds s waiting for $(Split-Path $Path -Leaf)." }
        Start-Sleep -Milliseconds 100
    }
}
function Get-Hash([string]$Path) {
    if (![IO.File]::Exists($Path)) { return 'missing' }
    $stream = [IO.File]::Open($Path, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]::ReadWrite -bor [IO.FileShare]::Delete)
    try { return [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($stream)) } finally { $stream.Dispose() }
}
function Get-TreeHashes([string]$Root, [string]$Prefix) {
    $map = [ordered]@{}
    if (![IO.Directory]::Exists($Root)) { $map["$Prefix"] = 'missing'; return $map }
    foreach ($entry in [IO.Directory]::EnumerateFileSystemEntries($Root, '*', [IO.SearchOption]::AllDirectories) | Sort-Object) {
        $relative = [IO.Path]::GetRelativePath($Root, $entry).Replace('\', '/')
        $info = [IO.FileInfo]::new($entry)
        $map["$Prefix/$relative"] = if (($info.Attributes -band [IO.FileAttributes]::Directory) -ne 0) {
            if (($info.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0) { 'link:' + $info.LinkTarget } else { 'dir' }
        } else { Get-Hash $entry }
    }
    return $map
}
function Set-OwnerTree([string]$Path, $User) {
    # An elevated process cannot name another account as owner without the
    # restore privilege; icacls enables it for this call only.
    $output = & icacls.exe $Path /setowner "$env:COMPUTERNAME\$($User.Name)" /T /C /Q 2>&1
    if ($LASTEXITCODE -ne 0) { throw "Could not hand $Path to test account $($User.Label): $output" }
}
function New-PrivateFolder([string]$Path, [string[]]$Sids, [string[]]$ReadSids = @()) {
    $security = [Security.AccessControl.DirectorySecurity]::new()
    $security.SetAccessRuleProtection($true, $false)
    $inherit = [Security.AccessControl.InheritanceFlags]'ContainerInherit, ObjectInherit'
    foreach ($sid in @($Sids) + @('S-1-5-18', 'S-1-5-32-544')) {
        $security.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new([Security.Principal.SecurityIdentifier]::new($sid), 'FullControl', $inherit, 'None', 'Allow'))
    }
    foreach ($sid in $ReadSids) {
        $security.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new([Security.Principal.SecurityIdentifier]::new($sid), 'ReadAndExecute', $inherit, 'None', 'Allow'))
    }
    $directory = [IO.DirectoryInfo]::new($Path)
    if ($directory.Exists) { throw "Refusing to reuse an existing folder: $Path" }
    # DirectoryInfo.Create(DirectorySecurity) is an extension method in .NET.
    [IO.FileSystemAclExtensions]::Create($directory, $security)
}

# --- Test accounts and their processes ----------------------------------------

function New-TestUser([string]$Label) {
    $alphabet = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789'
    $name = 'hvr3' + $Label.ToLowerInvariant() + '-' + -join ([Security.Cryptography.RandomNumberGenerator]::GetBytes(6) | ForEach-Object { 'abcdefghjkmnpqrstuvwxyz23456789'[$_ % 31] })
    $plain = 'Aa1!' + -join ([Security.Cryptography.RandomNumberGenerator]::GetBytes(24) | ForEach-Object { $alphabet[$_ % $alphabet.Length] })
    $computer = [DirectoryServices.DirectoryEntry]::new("WinNT://$env:COMPUTERNAME,computer")
    $entry = $computer.Children.Add($name, 'user')
    [void]$entry.Invoke('SetPassword', @($plain))
    $entry.Properties['Description'].Value = 'Temporary R3 two-account update test account'
    $entry.CommitChanges()
    $entry.RefreshCache(@('UserFlags'))
    $flags = [int]$entry.Properties['UserFlags'].Value
    if (($flags -band 0x200) -eq 0) { $flags = $flags -bor 0x201 }
    # Password never expires and cannot be changed by the account.
    $entry.Properties['UserFlags'].Value = $flags -bor 0x10040
    $entry.CommitChanges()
    $sid = [Security.Principal.NTAccount]::new($env:COMPUTERNAME, $name).Translate([Security.Principal.SecurityIdentifier]).Value
    $usersGroup = ([Security.Principal.SecurityIdentifier]::new('S-1-5-32-545').Translate([Security.Principal.NTAccount]).Value -split '\\')[-1]
    $group = [DirectoryServices.DirectoryEntry]::new("WinNT://$env:COMPUTERNAME/$usersGroup,group")
    try { [void]$group.Invoke('Add', @("WinNT://$env:COMPUTERNAME/$name,user")) }
    catch { if ("$($_.Exception)" -notmatch '1378|already a member|0x80070562') { throw } }
    $password = ConvertTo-SecureString $plain -AsPlainText -Force
    $password.MakeReadOnly()
    Remove-Variable plain
    Add-Redaction $name "<user-$Label>"
    Add-Redaction $sid "<sid-$Label>"
    return [pscustomobject]@{ Label = $Label; Name = $name; Sid = $sid; Password = $password; Environment = $null; Area = $null; Profile = $null }
}

function Start-AsUser($User, [string]$File, [string[]]$Arguments = @(), [string]$RawArguments, [hashtable]$Environment = @{},
                      [string]$WorkingDirectory, [switch]$NaturalEnvironment, [switch]$KeepInput, [switch]$NoOutputReader, [string]$Label = '') {
    $start = [Diagnostics.ProcessStartInfo]::new($File)
    if ($RawArguments) { $start.Arguments = $RawArguments } else { foreach ($argument in $Arguments) { $start.ArgumentList.Add($argument) } }
    $start.UseShellExecute = $false
    $start.UserName = $User.Name
    $start.Domain = '.'
    $start.Password = $User.Password
    $start.LoadUserProfile = $true
    $start.WorkingDirectory = if ($WorkingDirectory) { $WorkingDirectory } elseif ($User.Area) { $User.Area } else { $env:SystemRoot }
    if (!$NaturalEnvironment) {
        # Without an explicit block the child gets the account's own
        # environment; once one is given it must hold everything.
        $start.Environment.Clear()
        foreach ($item in $User.Environment.GetEnumerator()) { $start.Environment[$item.Key] = $item.Value }
        foreach ($item in $Environment.GetEnumerator()) { $start.Environment[$item.Key] = $item.Value }
    }
    $start.RedirectStandardInput = $true
    $start.RedirectStandardOutput = $true
    $start.RedirectStandardError = $true
    $process = [Diagnostics.Process]::Start($start)
    $pipe = [Hvr3Pipe]::Attach($process, !$NoOutputReader)
    if (!$KeepInput) { $process.StandardInput.Close() }
    $entry = [pscustomobject]@{ Process = $process; Pipe = $pipe; User = $User.Label; Label = $Label; Id = $process.Id }
    $script:Started.Add($entry)
    return $entry
}

function Stop-Started($Entry) {
    try {
        if (!$Entry.Process.HasExited) { $Entry.Process.Kill($true) }
    } catch { try { if (!$Entry.Process.HasExited) { $Entry.Process.Kill() } } catch { } }
    [void]$Entry.Process.WaitForExit(10000)
}

function Wait-Pipe($Entry, [int]$Seconds = 5) {
    # Output may stay open in a grandchild; never wait on it without a limit.
    $deadline = [DateTime]::UtcNow.AddSeconds($Seconds)
    while ([DateTime]::UtcNow -lt $deadline) { if ($Entry.Pipe.Next(100) -eq [Hvr3Pipe]::End) { return $true } }
    return $false
}

function Invoke-AsUser($User, [string]$File, [string[]]$Arguments = @(), [string]$RawArguments, [hashtable]$Environment = @{},
                       [int]$TimeoutSeconds = 180, [switch]$NaturalEnvironment, [string]$Label = '', [string]$WorkingDirectory) {
    $entry = Start-AsUser $User $File $Arguments -RawArguments $RawArguments -Environment $Environment -NaturalEnvironment:$NaturalEnvironment -Label $Label -WorkingDirectory $WorkingDirectory
    if (!$entry.Process.WaitForExit($TimeoutSeconds * 1000)) {
        Stop-Started $entry
        throw "$Label as test account $($User.Label) did not finish within $TimeoutSeconds s."
    }
    $closed = Wait-Pipe $entry
    return [pscustomobject]@{ ExitCode = $entry.Process.ExitCode; Output = $entry.Pipe.Output; Errors = $entry.Pipe.Errors; OutputClosed = $closed }
}

function Get-OwnedProcesses([string[]]$Sids) {
    $found = @()
    foreach ($process in Get-CimInstance Win32_Process) {
        if ($process.CreationDate -and $process.CreationDate.ToUniversalTime() -lt $startedUtc.AddMinutes(-1)) { continue }
        try {
            $owner = Invoke-CimMethod -InputObject $process -MethodName GetOwnerSid -ErrorAction Stop
            if ($owner.ReturnValue -eq 0 -and $Sids -contains $owner.Sid) {
                $found += [pscustomobject]@{ Id = $process.ProcessId; Name = $process.Name; Sid = $owner.Sid; Instance = $process }
            }
        } catch { }
    }
    return , $found
}

function Wait-NoOwnedProcesses($User, [int]$Seconds = 30) {
    $deadline = [DateTime]::UtcNow.AddSeconds($Seconds)
    do {
        $left = Get-OwnedProcesses @($User.Sid)
        if ($left.Count -eq 0) { return @() }
        Start-Sleep -Seconds 1
    } while ([DateTime]::UtcNow -lt $deadline)
    return $left
}

# --- Signed fixture packages ----------------------------------------------------

function Run-Tool([string]$File, [string[]]$Arguments) {
    & $File @Arguments | Out-Host
    if ($LASTEXITCODE -ne 0) { throw "$File failed with exit $LASTEXITCODE" }
}
function Sign([string]$Path) {
    $signature = Set-AuthenticodeSignature -LiteralPath $Path -Certificate $certificate -HashAlgorithm SHA256
    if ($signature.Status -ne 'Valid') { throw "Fixture signature was not trusted: $Path ($($signature.Status))" }
}
function Build-Package([string]$Version) {
    # Same fixture packaging as scripts/test-windows-update-flow.ps1.
    $directory = Join-Path $script:Root "build\$Version"
    $app = Join-Path $directory 'app'
    Run-Tool 'dotnet' @('publish', (Join-Path $repository 'desktop/windows.update-tests/UpdateFlow.csproj'), '-c', 'Release', '-r', 'win-x64',
        '--self-contained', 'true', '-p:PublishSingleFile=true', '-p:IncludeNativeLibrariesForSelfExtract=true',
        "-p:Version=$Version", "-p:InformationalVersion=$Version", '-o', $app, '--nologo', '-v', 'q')
    Sign (Join-Path $app 'NativeCage.exe')
    [IO.Directory]::CreateDirectory((Join-Path $app 'resources')) | Out-Null
    Copy-Item -LiteralPath (Join-Path $app 'NativeCage.exe') -Destination (Join-Path $app 'resources/ncage.exe')
    Write-Text (Join-Path $app 'NativeCage.install-id') 'io.github.rumpelpalmour757.nativecage'
    Write-Text (Join-Path $app 'version.txt') $Version
    Write-Text (Join-Path $app 'LICENSE.txt') 'Isolated updater transaction fixture; not a Cage distribution.'
    $files = @(Get-ChildItem -LiteralPath $app -File -Recurse | ForEach-Object {
        @{ path = [IO.Path]::GetRelativePath($app, $_.FullName).Replace('\', '/'); sha256 = (Get-FileHash -LiteralPath $_.FullName -Algorithm SHA256).Hash.ToLowerInvariant() }
    })
    @{ version = 1; files = $files } | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath (Join-Path $app 'NativeCage.install-files.json')
    $setup = Join-Path $directory 'setup.exe'
    $compiler = (Get-Command makensis.exe -ErrorAction Stop).Source
    Run-Tool $compiler @('/V2', '/INPUTCHARSET', 'UTF8', "/DAPP_DIR=$app", "/DVERSION=$Version", "/DVERSION_NUMERIC=$Version.0",
        "/DFILE_MANIFEST=$app\NativeCage.install-files.json", "/DOUTPUT_FILE=$setup", (Join-Path $repository 'packaging/windows/Cage.nsi'))
    Sign $setup
    return @{ setup = $setup; app = $app; sha256 = (Get-FileHash -LiteralPath $setup -Algorithm SHA256).Hash.ToLowerInvariant() }
}

# --- Workspaces: one installation and one profile per scenario -----------------

function New-Workspace($User, [string]$Name, [string]$Mode, [hashtable]$ExtraEnvironment = @{}) {
    $base = Join-Path $User.Area $Name
    $profile = Join-Path $base 'profile'
    $workspace = [pscustomobject]@{
        User = $User; Name = $Name; Base = $base; Target = Join-Path $base 'install'; Profile = $profile
        Updates = Join-Path $profile 'updates'; Hold = Join-Path $base 'hold'
        Environment = @{ NATIVECAGE_CONFIG = (Join-Path $profile 'config.json') } + $ExtraEnvironment
        KeptGuid = [guid]::NewGuid().ToString(); KeptHash = $null; OriginalHash = $null; Personal = [ordered]@{}
    }
    [IO.Directory]::CreateDirectory($workspace.Updates) | Out-Null
    Write-Text (Join-Path $profile 'fixture.json') (@{ mode = $Mode; installer = $script:New.setup } | ConvertTo-Json)
    $workspace.Personal = [ordered]@{
        'account.json' = "existing-account-$($User.Label)"; 'favorites.json' = "existing-favorites-$($User.Label)"
        'credentials/private.txt' = "fictitious-login-$($User.Label)"; 'config.json' = "existing-config-$($User.Label)"
    }
    foreach ($item in $workspace.Personal.GetEnumerator()) { Write-Text (Join-Path $profile $item.Key) $item.Value }
    # An earlier update backup that an unfinished recovery kept. Nothing in
    # this run may remove or change it.
    $kept = Join-Path $workspace.Updates ('previous-' + $workspace.KeptGuid)
    [IO.Directory]::CreateDirectory($kept) | Out-Null
    [IO.File]::WriteAllBytes((Join-Path $kept 'NativeCage.exe'), [Security.Cryptography.RandomNumberGenerator]::GetBytes(4096))
    $workspace.KeptHash = Get-Hash (Join-Path $kept 'NativeCage.exe')
    Write-Text (Join-Path $workspace.Hold 'NativeCage.install-id') 'parent'
    Set-OwnerTree $base $User
    return $workspace
}

function Install-Old($Workspace) {
    $diagnostic = Join-Path $Workspace.Profile ('initial-installer-' + [guid]::NewGuid().ToString('N').Substring(0, 8) + '.json')
    $result = Invoke-AsUser $Workspace.User $script:Old.setup -RawArguments ('/S /DESKTOPSHORTCUT=0 /STARTMENUSHORTCUT=0 /DIAGNOSTICS="' + $diagnostic + '" /D=' + $Workspace.Target) `
        -Environment $Workspace.Environment -TimeoutSeconds 300 -Label 'initial installer' -WorkingDirectory $Workspace.Base
    $status = (Read-Json $diagnostic).status
    if ($result.ExitCode -ne 0 -or $status -ne 'success') {
        throw "Installing the old fixture as test account $($Workspace.User.Label) failed: exit $($result.ExitCode), diagnostic $status, $((Read-Json "$diagnostic.helper.json") | ConvertTo-Json -Compress -Depth 4)"
    }
    Write-Text (Join-Path $Workspace.Target 'my-project/work.txt') 'original project'
    Write-Text (Join-Path $Workspace.Target 'NativeCageData/state/persistent.img') "existing-disk-$($Workspace.User.Label)"
    Set-OwnerTree (Join-Path $Workspace.Target 'my-project') $Workspace.User
    Set-OwnerTree (Join-Path $Workspace.Target 'NativeCageData') $Workspace.User
    $Workspace.OriginalHash = Get-Hash (Join-Path $Workspace.Target 'NativeCage.exe')
}

function Test-WorkspaceKept($Workspace) {
    $kept = Join-Path $Workspace.Updates ('previous-' + $Workspace.KeptGuid)
    $entries = if ([IO.Directory]::Exists($kept)) { @([IO.Directory]::GetFileSystemEntries($kept)).Count } else { -1 }
    return ($entries -eq 1) -and ((Get-Hash (Join-Path $kept 'NativeCage.exe')) -eq $Workspace.KeptHash)
}
function Restore-WorkspaceKept($Workspace) {
    # Put back an earlier backup a failed check lost, so later scenarios still
    # have one to protect. The loss itself stays in the report.
    $kept = Join-Path $Workspace.Updates ('previous-' + $Workspace.KeptGuid)
    if (Test-WorkspaceKept $Workspace) { return $false }
    if ([IO.Directory]::Exists($kept)) { [IO.Directory]::Delete($kept, $true) }
    [IO.Directory]::CreateDirectory($kept) | Out-Null
    [IO.File]::WriteAllBytes((Join-Path $kept 'NativeCage.exe'), [Security.Cryptography.RandomNumberGenerator]::GetBytes(4096))
    $Workspace.KeptHash = Get-Hash (Join-Path $kept 'NativeCage.exe')
    Set-OwnerTree $kept $Workspace.User
    return $true
}
function Get-Backups($Workspace) {
    if (![IO.Directory]::Exists($Workspace.Updates)) { return @() }
    return @([IO.Directory]::GetDirectories($Workspace.Updates, 'previous-*') | ForEach-Object { Split-Path $_ -Leaf })
}
function Release-Workspace($Workspace) {
    Write-Text (Join-Path $Workspace.Profile 'release.json') '{}'
}
function Reset-Release($Workspace) {
    $path = Join-Path $Workspace.Profile 'release.json'
    if ([IO.File]::Exists($path)) { [IO.File]::Delete($path) }
}

# --- Direct helper transactions --------------------------------------------------

function New-DirectContext($Workspace) {
    $parent = Start-AsUser $Workspace.User (Join-Path $Workspace.Target 'NativeCage.exe') @('--hold-directory', $Workspace.Hold) `
        -Environment $Workspace.Environment -Label 'parent hold' -WorkingDirectory $Workspace.Base
    $null = Wait-Json (Join-Path $Workspace.Profile 'held.json') 120
    $download = Join-Path $Workspace.Updates ('download-' + [guid]::NewGuid().ToString())
    [IO.Directory]::CreateDirectory($download) | Out-Null
    $archive = Join-Path $download 'NativeCage-setup.exe'
    Copy-Item -LiteralPath $script:New.setup -Destination $archive
    $helper = Join-Path $Workspace.Updates ('helper-' + [guid]::NewGuid().ToString() + '.exe')
    Copy-Item -LiteralPath (Join-Path $Workspace.Target 'NativeCage.exe') -Destination $helper
    Set-OwnerTree $Workspace.Updates $Workspace.User
    return [pscustomobject]@{
        Workspace = $Workspace; Parent = $parent; Ticks = $parent.Process.StartTime.ToUniversalTime().Ticks
        Archive = $archive; Digest = (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash.ToLowerInvariant(); Helper = $helper
    }
}
function Start-Helper($Context, [string]$Confirmation, [string]$Target, [switch]$NoPlan, [switch]$RawOutput) {
    $workspace = $Context.Workspace
    if (!$Target) { $Target = $workspace.Target }
    $result = Join-Path $workspace.Updates 'last-result.json'
    if ([IO.File]::Exists($result)) { [IO.File]::Delete($result) }
    $entry = Start-AsUser $workspace.User $Context.Helper @('--install-update') -Environment $workspace.Environment `
        -WorkingDirectory $workspace.Updates -KeepInput -NoOutputReader:$RawOutput -Label "helper $Confirmation"
    $entry | Add-Member StartedAt ([DateTime]::UtcNow)
    if (!$NoPlan) {
        $plan = [ordered]@{
            Archive = $Context.Archive; Digest = $Context.Digest; Version = '0.1.8'; Publisher = $script:Publisher; Target = $Target
            ParentPid = $Context.Parent.Id; ParentStartTicks = $Context.Ticks; Confirmation = $Confirmation; UnsignedSource = $false
        } | ConvertTo-Json -Compress
        $entry.Process.StandardInput.WriteLine($plan)
        $entry.Process.StandardInput.Flush()
    }
    return $entry
}
function Read-Until($Entry, [int]$Seconds) {
    # Collects output lines until the child closes it or the limit passes.
    $lines = [Collections.Generic.List[string]]::new()
    $deadline = [DateTime]::UtcNow.AddSeconds($Seconds)
    while ($true) {
        $left = [int]($deadline - [DateTime]::UtcNow).TotalMilliseconds
        if ($left -le 0) { return [pscustomobject]@{ Lines = $lines; Ended = $false } }
        $line = $Entry.Pipe.Next([Math]::Min($left, 1000))
        if ($line -eq [Hvr3Pipe]::End) { return [pscustomobject]@{ Lines = $lines; Ended = $true } }
        if ($null -ne $line) { $lines.Add($line) }
    }
}
function Read-Ready($Entry, [int]$Seconds = 90) {
    $deadline = [DateTime]::UtcNow.AddSeconds($Seconds)
    while ([DateTime]::UtcNow -lt $deadline) {
        $line = $Entry.Pipe.Next(1000)
        if ($line -eq [Hvr3Pipe]::End) { return 'END' }
        if ($null -ne $line) { return $line }
    }
    return 'TIMEOUT'
}
function Wait-Exit($Entry, [int]$Seconds) {
    if ($Entry.Process.WaitForExit($Seconds * 1000)) { return $Entry.Process.ExitCode }
    return $null
}
function Get-LastResult($Workspace) {
    $value = Read-Json (Join-Path $Workspace.Updates 'last-result.json')
    if ($null -eq $value) { return $null }
    return [ordered]@{ success = [bool]$value.success; message = [string]$value.message }
}

# --- The other account (B) ---------------------------------------------------------

function Read-Heartbeat([string]$Path, [switch]$Window) {
    $result = [ordered]@{ count = 0; contiguous = $true; maxGapMs = 0; notVisible = 0; titles = @() }
    if (![IO.File]::Exists($Path)) { $result.count = -1; return $result }
    $lines = @((Read-Shared $Path) -split "`r?`n" | Where-Object { $_ })
    $previousSequence = 0; $previousTicks = 0; $titles = [Collections.Generic.HashSet[string]]::new()
    for ($i = 0; $i -lt $lines.Count; $i++) {
        $parts = $lines[$i].Split(' ')
        $sequence = 0L; $ticks = 0L
        if ($parts.Count -lt 2 -or ![long]::TryParse($parts[0], [ref]$sequence) -or ![long]::TryParse($parts[1], [ref]$ticks)) {
            if ($i -eq $lines.Count - 1) { break }  # a line being written
            $result.contiguous = $false; continue
        }
        if ($sequence -ne $previousSequence + 1) { $result.contiguous = $false }
        if ($previousTicks) { $gap = ($ticks - $previousTicks) / 10000; if ($gap -gt $result.maxGapMs) { $result.maxGapMs = [math]::Round($gap) } }
        if ($Window) {
            if ($parts.Count -lt 3 -or $parts[2] -ne 'True') { $result.notVisible++ }
            if ($parts.Count -ge 4) { [void]$titles.Add(($parts[3..($parts.Count - 1)] -join ' ')) }
        }
        $previousSequence = $sequence; $previousTicks = $ticks
        $result.count++
    }
    $result.titles = @($titles)
    return $result
}

function Get-Registration($User) {
    $hive = "Registry::HKEY_USERS\$($User.Sid)"
    $key = "$hive\Software\Microsoft\Windows\CurrentVersion\Uninstall\NativeCage"
    if (Test-Path -LiteralPath $hive) {
        if (!(Test-Path -LiteralPath $key)) { return 'none' }
        $values = Get-ItemProperty -LiteralPath $key
        return "$($values.InstallLocation)|$($values.DisplayVersion)"
    }
    $query = Invoke-AsUser $User 'reg.exe' @('query', 'HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\NativeCage', '/v', 'InstallLocation') -TimeoutSeconds 60 -Label 'registration query'
    if ($query.ExitCode -ne 0) { return 'none' }
    $match = [regex]::Match($query.Output, 'InstallLocation\s+REG_\w+\s+(.+)')
    return 'via-account:' + $match.Groups[1].Value.Trim()
}

function Get-OtherAccountState {
    $b = $script:B
    $state = [ordered]@{}
    foreach ($name in @('app', 'window', 'task', 'probe')) {
        $entry = $b.Processes[$name]
        $state["process/$name"] = if ($entry -and !$entry.Process.HasExited) { "running:$($entry.Id)" } else { 'exited' }
    }
    $window = [IntPtr]::new([long]$b.Window.hwnd)
    $state['window'] = '{0}|{1}|{2}|{3}' -f [Hvr3Native]::IsWindow($window), [Hvr3Native]::IsWindowVisible($window), [Hvr3Native]::Owner($window), [Hvr3Native]::Title($window)
    $state['app-record'] = (Read-Json (Join-Path $b.Main.Profile 'reopened.json')).pid
    foreach ($item in (Get-TreeHashes $b.Main.Target 'install').GetEnumerator()) { $state["file:$($item.Key)"] = $item.Value }
    foreach ($item in (Get-TreeHashes (Join-Path $b.Main.Updates ('previous-' + $b.Main.KeptGuid)) 'backup').GetEnumerator()) { $state["file:$($item.Key)"] = $item.Value }
    foreach ($item in (Get-TreeHashes $b.Documents 'documents').GetEnumerator()) { $state["file:$($item.Key)"] = $item.Value }
    foreach ($name in $b.Main.Personal.Keys) { $state["file:profile/$name"] = Get-Hash (Join-Path $b.Main.Profile $name) }
    $state['registration'] = Get-Registration $b.User
    return $state
}

function Assert-OtherAccountUnchanged([switch]$IgnoreRegistration) {
    $now = Get-OtherAccountState
    $before = $script:BBaseline
    $changes = [Collections.Generic.List[string]]::new()
    foreach ($key in @(@($before.Keys) + @($now.Keys) | Select-Object -Unique)) {
        if ($IgnoreRegistration -and $key -eq 'registration') { continue }
        $old = if ($before.Contains($key)) { [string]$before[$key] } else { '(absent)' }
        $new = if ($now.Contains($key)) { [string]$now[$key] } else { '(absent)' }
        if ($old -ne $new) { $changes.Add("$key : $old -> $new") }
    }
    if ($IgnoreRegistration) { $script:BBaseline['registration'] = $now['registration'] }
    # B beats about four times a second. A scenario that ends at once can be
    # checked before B's next beat, so give B up to 15 s to show progress.
    $deadline = [DateTime]::UtcNow.AddSeconds(15)
    do {
        $task = Read-Heartbeat (Join-Path $script:B.Agent 'task-heartbeat.log')
        $window = Read-Heartbeat (Join-Path $script:B.Agent 'window-heartbeat.log') -Window
        $progress = $task.count -gt $script:B.LastTask -and $window.count -gt $script:B.LastWindow
        if ($progress) { break }
        Start-Sleep -Milliseconds 500
    } while ([DateTime]::UtcNow -lt $deadline)
    $script:B.LastTask = $task.count; $script:B.LastWindow = $window.count
    Note 'otherAccount' ([ordered]@{
        changes = @($changes); taskBeats = $task.count; taskMaxGapMs = $task.maxGapMs; taskContiguous = $task.contiguous
        windowBeats = $window.count; windowMaxGapMs = $window.maxGapMs; windowContiguous = $window.contiguous; windowNotVisible = $window.notVisible
    })
    $healthy = $changes.Count -eq 0 -and $progress -and $task.contiguous -and $window.contiguous -and $window.notVisible -eq 0 -and
        $task.maxGapMs -lt 10000 -and $window.maxGapMs -lt 10000 -and @($window.titles).Count -eq 1
    Check $healthy ("Other account B unchanged: window, App, task, files, installation, registration and earlier backup" +
        $(if ($healthy) { '' } else { " -- changes: $($changes -join '; '); task progressing $progress, contiguous $($task.contiguous), max gap $($task.maxGapMs) ms; window contiguous $($window.contiguous), hidden beats $($window.notVisible), max gap $($window.maxGapMs) ms" }))
    if (!$healthy) {
        $script:Halted = $true
        $script:Major.Add("$($script:Current.id): other account B changed during A's update ($($changes -join '; '))")
    }
}

# --- Compiler folder evidence (#14) -------------------------------------------------

function Get-AclFacts([string]$Sddl, [string]$OwnerSid) {
    if ($Sddl -like 'error:*') { return [ordered]@{ readable = $false; error = $Sddl } }
    $descriptor = [Security.AccessControl.RawSecurityDescriptor]::new($Sddl)
    $others = @('S-1-1-0', 'S-1-5-11', 'S-1-5-32-545', 'S-1-5-4', 'S-1-2-0', $script:Users.B.Sid)
    $writeBits = 0x2 -bor 0x4 -bor 0x40 -bor 0x10000 -bor 0x40000 -bor 0x80000 -bor 0x10000000 -bor 0x40000000
    $writers = @()
    foreach ($ace in $descriptor.DiscretionaryAcl) {
        if ($ace -isnot [Security.AccessControl.CommonAce] -or $ace.AceQualifier -ne 'AccessAllowed') { continue }
        if (($ace.AceFlags -band [Security.AccessControl.AceFlags]::InheritOnly) -ne 0) { continue }
        if ($others -contains $ace.SecurityIdentifier.Value -and ($ace.AccessMask -band $writeBits) -ne 0) {
            $writers += ('{0}:0x{1:X}{2}' -f $ace.SecurityIdentifier.Value, $ace.AccessMask, $(if ($ace.IsInherited) { ':inherited' } else { '' }))
        }
    }
    return [ordered]@{
        readable = $true; ownerIsA = $descriptor.Owner.Value -eq $OwnerSid
        protected = ($descriptor.ControlFlags -band [Security.AccessControl.ControlFlags]::DiscretionaryAclProtected) -ne 0
        otherUsersCanWrite = $writers.Count -gt 0; writers = $writers; sddl = $Sddl
    }
}

function Measure-CompilerFolders($Watcher, [string[]]$Already, [string]$OwnerSid) {
    Start-Sleep -Seconds 2
    $folders = @()
    foreach ($line in $Watcher.Snapshot()) {
        $parts = $line.Split('|', 4)
        if ($Already -contains $parts[0]) { continue }
        $probeFile = Join-Path $script:B.Probe "res-$($parts[1]).txt"
        $deadline = [DateTime]::UtcNow.AddSeconds(15)
        while (![IO.File]::Exists($probeFile) -and [DateTime]::UtcNow -lt $deadline) { Start-Sleep -Milliseconds 100 }
        $probe = if ([IO.File]::Exists($probeFile)) { (Read-Shared $probeFile).Split('|') } else { @('no-response', 'no-response', '0') }
        $facts = Get-AclFacts $parts[3] $OwnerSid
        $facts.name = $parts[0]
        $facts.probeWrite = $probe[0]; $facts.probeList = $probe[1]
        $facts.probeDelayMs = if ([long]$probe[2] -gt 0) { [math]::Round(([long]$probe[2] - [long]$parts[2]) / 10000) } else { $null }
        $facts.leftAfterRun = [IO.Directory]::Exists((Join-Path $systemTemp $parts[0]))
        $script:SeenCompilerFolders.Add($parts[0])
        $folders += $facts
    }
    return , $folders
}

function Assert-CompilerFolders([object[]]$Folders) {
    Note 'compilerFolders' $Folders
    if ($Folders.Count -eq 0) {
        Note 'coverage' 'not-covered'
        Check $false 'A compiler folder appeared under the system temporary folder (the #14 branch ran)'
        return
    }
    foreach ($folder in $Folders) {
        Check ($folder.readable -and $folder.ownerIsA) "Compiler folder $($folder.name) belongs to A"
        Check ($folder.readable -and $folder.protected) "Compiler folder $($folder.name) does not inherit the system temporary folder's rules"
        Check ($folder.readable -and !$folder.otherUsersCanWrite) "Compiler folder $($folder.name) gives other users no write access ($($folder.writers -join ', '))"
        Check ($folder.probeWrite -notlike 'allowed*') "Other account B could not add a file to $($folder.name) (probe: $($folder.probeWrite), list: $($folder.probeList))"
        Check (!$folder.leftAfterRun) "Compiler folder $($folder.name) was removed after use"
    }
}

# --- AppUpdater-driven scenarios (as in scripts/test-windows-update-flow.ps1) ----------

function Invoke-AppUpdate($Workspace, [string]$Mode) {
    $profile = $Workspace.Profile
    $holder = $null
    if ($Mode -eq 'installer-failure') {
        $holder = Start-AsUser $Workspace.User (Join-Path $script:Old.app 'NativeCage.exe') @('--hold-directory', $Workspace.Target) `
            -Environment $Workspace.Environment -Label 'installation holder' -WorkingDirectory $Workspace.Base
        $null = Wait-Json (Join-Path $profile 'held.json') 120
    }
    $parent = Start-AsUser $Workspace.User (Join-Path $Workspace.Target 'NativeCage.exe') @('--start-update') `
        -Environment $Workspace.Environment -Label 'App --start-update' -WorkingDirectory $Workspace.Base
    $failure = Join-Path $profile 'parent-failed.json'
    $helperInfo = Wait-Json (Join-Path $profile 'helper.json') 180 $failure
    Check ($helperInfo.directory.TrimEnd('\') -eq $Workspace.Updates.TrimEnd('\')) 'The App started its helper in the profile, not in the installation' -Hard
    Check ($parent.Process.WaitForExit(180000)) 'The App handed the installation to its helper' -Hard
    Check ($parent.Process.ExitCode -eq 0) "The App's updater committed the installation (exit $($parent.Process.ExitCode))"
    $finished = Wait-Json (Join-Path $profile 'helper-finished.json') 240
    $null = Wait-Json (Join-Path $Workspace.Updates 'last-result.json') 60
    $result = Get-LastResult $Workspace
    Note 'lastResult' $result
    Note 'helperExit' $finished.exit
    Check ($null -ne $result -and !$result.success) 'The failed update reported failure'
    Check ($finished.exit -eq 1) 'The helper returned failure'
    $updateStatus = (Read-Json (Join-Path $profile 'update-installer.json')).status
    Note 'updateInstallerStatus' $updateStatus
    $expectedStatus = if ($Mode -eq 'installer-failure') { 'failed' } else { 'success' }
    Check ($updateStatus -eq $expectedStatus) "The update installer recorded $expectedStatus ($updateStatus)"
    $reopened = Wait-Json (Join-Path $profile 'reopened.json') 180
    Check ($reopened.version -eq '0.1.7' -and $reopened.profile -eq $profile) 'The original App reopened with its own profile'
    Check ((Get-Hash (Join-Path $Workspace.Target 'NativeCage.exe')) -eq $Workspace.OriginalHash) 'The original program bytes are back'
    $project = if ($Mode -eq 'startup-failure') { 'saved by new version' } else { 'original project' }
    Check ((Get-Content -LiteralPath (Join-Path $Workspace.Target 'my-project/work.txt') -Raw) -eq $project) 'The latest project contents were kept'
    Check ((Get-Content -LiteralPath (Join-Path $Workspace.Target 'NativeCageData/state/persistent.img') -Raw) -eq "existing-disk-$($Workspace.User.Label)") 'Persistent data in the installation did not change'
    foreach ($item in $Workspace.Personal.GetEnumerator()) {
        Check ((Get-Content -LiteralPath (Join-Path $profile $item.Key) -Raw) -eq $item.Value) "A's personal file $($item.Key) did not change"
    }
    Check (Test-WorkspaceKept $Workspace) "A's earlier update backup is still there, unchanged"
    $backups = Get-Backups $Workspace
    Check ($backups.Count -eq 1) "Only the earlier backup is left in A's updates folder ($($backups.Count) found)"
    Check (![IO.File]::Exists($Workspace.Target + '.cage-installation.json')) 'No recovery receipt was left behind'
    $restoreTrees = @([IO.Directory]::GetDirectories($Workspace.Base, '*.restore-*'))
    Check ($restoreTrees.Count -eq 0) "No rollback tree was left beside the installation ($($restoreTrees.Count))"
    if ($Mode -eq 'startup-failure') {
        $rollback = Wait-Json (Join-Path $profile 'handoff-0.1.7.json') 60
        Check ($rollback.stop -and $rollback.executable.StartsWith((Join-Path $Workspace.Updates 'previous-'), [StringComparison]::OrdinalIgnoreCase)) 'Rollback stopped the environment through the backed-up original backend'
        Check (![IO.File]::Exists((Join-Path $profile 'handoff-0.1.8.json'))) 'Rollback did not run the failed candidate backend'
    }
    Release-Workspace $Workspace
    foreach ($entry in @($parent, $holder)) { if ($entry) { [void]$entry.Process.WaitForExit(15000); Stop-Started $entry } }
    $left = Wait-NoOwnedProcesses $Workspace.User 30
    Check ($left.Count -eq 0) "A's processes from this scenario exited after release ($($left.Count) left)"
}

# --- P2 compatibility (-Suite compat): install, upgrade, uninstall and rollback -------------
# One installation of A's goes through a whole life while B keeps working. After
# every step the test checks A's personal files, settings file, projects, data and
# earlier backup, A's registration, shortcuts and PATH, and B's settings and state.

$script:RecordNames = @('helper.json', 'helper-finished.json', 'update-installer.json', 'parent-failed.json', 'reopened.json',
    'candidate.json', 'active.json', 'handoff-0.1.7.json', 'handoff-0.1.8.json', 'held.json', 'release.json')
function Clear-Records($Workspace, [string]$Mode) {
    # Records the fixture wrote in an earlier step; never the account's own files.
    foreach ($name in $script:RecordNames) {
        $path = Join-Path $Workspace.Profile $name
        if ([IO.File]::Exists($path)) { [IO.File]::Delete($path) }
    }
    $result = Join-Path $Workspace.Updates 'last-result.json'
    if ([IO.File]::Exists($result)) { [IO.File]::Delete($result) }
    if ($Mode) { Write-Text (Join-Path $Workspace.Profile 'fixture.json') (@{ mode = $Mode; installer = $script:New.setup } | ConvertTo-Json) }
}

$script:SettingsCommand = @'
$ErrorActionPreference = 'Stop'
$r = [ordered]@{}
$k = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\NativeCage'
if (Test-Path -LiteralPath $k) {
    $p = Get-ItemProperty -LiteralPath $k
    foreach ($n in @('DisplayVersion', 'InstallLocation', 'QuietUninstallString', 'DesktopShortcut', 'StartMenuShortcuts')) { $r[$n] = [string]$p.$n }
} else { $r['registration'] = 'none' }
$e = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment')
$r['path'] = if ($e) { [string]$e.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames) } else { '' }
$o = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Software\NativeCage\TerminalCommand')
$r['ownedPath'] = if ($o) { [string]$o.GetValue('OwnedPath', '') } else { '' }
$d = [Environment]::GetFolderPath('DesktopDirectory')
$m = [Environment]::GetFolderPath('Programs')
$r['desktopLink'] = [IO.File]::Exists((Join-Path $d 'Claude Haven.lnk'))
$r['startMenuLink'] = [IO.File]::Exists((Join-Path $m 'Claude Haven\Claude Haven.lnk'))
$r['startMenuUninstallLink'] = [IO.File]::Exists((Join-Path $m 'Claude Haven\Uninstall Claude Haven.lnk'))
'HVR3-SETTINGS ' + ($r | ConvertTo-Json -Compress)
'@
function Get-AccountSettings($User) {
    # Read inside the account itself, so its own registry and shell folders answer.
    # A file, not -EncodedCommand: a command line started as another account is
    # limited to 1024 characters.
    $query = Join-Path $script:Root 'tools\settings-query.ps1'
    if (![IO.File]::Exists($query)) { Write-Text $query $script:SettingsCommand }
    $result = Invoke-AsUser $User $windowsPowerShell @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', $query) -TimeoutSeconds 90 -Label 'settings query' -WorkingDirectory $User.Area
    $line = @($result.Output -split "`r?`n" | Where-Object { $_.StartsWith('HVR3-SETTINGS ') })
    if ($result.ExitCode -ne 0 -or $line.Count -ne 1) { throw "Could not read the settings of test account $($User.Label) (exit $($result.ExitCode))." }
    return ($line[0].Substring(14) | ConvertFrom-Json -AsHashtable)
}
function Compare-Maps($Before, $After, [string[]]$Keys) {
    if (!$Keys) { $Keys = @(@($Before.Keys) + @($After.Keys) | Select-Object -Unique) }
    $changes = @()
    foreach ($key in $Keys) {
        $old = if ($Before.Contains($key)) { [string]$Before[$key] } else { '(absent)' }
        $new = if ($After.Contains($key)) { [string]$After[$key] } else { '(absent)' }
        if ($old -ne $new) { $changes += "$key : $old -> $new" }
    }
    return , $changes
}
function Get-InstalledVersion($Workspace) {
    $exe = Join-Path $Workspace.Target 'NativeCage.exe'
    if (![IO.File]::Exists($exe)) { return 'none' }
    return [Diagnostics.FileVersionInfo]::GetVersionInfo($exe).ProductVersion
}

function Assert-AccountDataKept($Workspace, [string]$Project, [string]$Step) {
    # A's own files. Losing any of them stops the run like a change to B does.
    $lost = [Collections.Generic.List[string]]::new()
    foreach ($item in $Workspace.Personal.GetEnumerator()) {
        $path = Join-Path $Workspace.Profile $item.Key
        $ok = [IO.File]::Exists($path) -and (Read-Shared $path) -eq $item.Value
        Check $ok "A's personal file $($item.Key) kept after $Step"
        if (!$ok) { $lost.Add("profile/$($item.Key): $(Get-Hash $path)") }
    }
    $kept = Test-WorkspaceKept $Workspace
    Check $kept "A's earlier update backup kept, unchanged, after $Step"
    if (!$kept) { $lost.Add("earlier backup: $(@(Get-Backups $Workspace) -join ', ')") }
    if ($Project) {
        $work = Join-Path $Workspace.Target 'my-project/work.txt'
        $ok = [IO.File]::Exists($work) -and (Read-Shared $work) -eq $Project
        Check $ok "A's project in the installation folder kept after $Step"
        if (!$ok) { $lost.Add("my-project/work.txt: $(Get-Hash $work)") }
        $disk = Join-Path $Workspace.Target 'NativeCageData/state/persistent.img'
        $ok = [IO.File]::Exists($disk) -and (Read-Shared $disk) -eq "existing-disk-$($Workspace.User.Label)"
        Check $ok "A's persistent data in the installation folder kept after $Step"
        if (!$ok) { $lost.Add("NativeCageData/state/persistent.img: $(Get-Hash $disk)") }
    }
    Note "dataLost after $Step" @($lost)
    if ($lost.Count) {
        $script:Halted = $true
        $script:Major.Add("$($script:Current.id): A's data lost after $Step ($($lost -join '; '))")
    }
}

function Assert-SettingsKept($Workspace, [string]$Version, [string]$Step) {
    $now = Get-AccountSettings $Workspace.User
    Note "settings after $Step" $now
    Check ($now['DisplayVersion'] -eq $Version) "A's registration names the installed version $Version after $Step ($($now['DisplayVersion']))"
    $keys = @('InstallLocation', 'QuietUninstallString', 'DesktopShortcut', 'StartMenuShortcuts', 'desktopLink', 'startMenuLink', 'startMenuUninstallLink', 'path', 'ownedPath')
    $changes = Compare-Maps $script:CSettings $now $keys
    Check ($changes.Count -eq 0) "A's shortcuts, shortcut choice, PATH and registration kept after $Step$(if ($changes.Count) { ' -- ' + ($changes -join '; ') })"
    $script:CSettings = $now
}

function Assert-OtherSettingsUnchanged {
    $now = Get-AccountSettings $script:Users.B
    $changes = Compare-Maps $script:BSettings $now
    Note 'otherAccountSettings' ([ordered]@{ changes = @($changes) })
    Check ($changes.Count -eq 0) "Other account B's registration, shortcuts and PATH unchanged$(if ($changes.Count) { ' -- ' + ($changes -join '; ') })"
    if ($changes.Count) {
        $script:Halted = $true
        $script:Major.Add("$($script:Current.id): other account B's settings changed ($($changes -join '; '))")
    }
}

function Invoke-Installer($Workspace, $Package, [string]$Options, [string]$Label) {
    $diagnostic = Join-Path $Workspace.Profile (($Label -replace '[^A-Za-z0-9.]+', '-') + '-' + [guid]::NewGuid().ToString('N').Substring(0, 8) + '.json')
    $watch = [Diagnostics.Stopwatch]::StartNew()
    $result = Invoke-AsUser $Workspace.User $Package.setup -RawArguments ('/S ' + $Options + ' /DIAGNOSTICS="' + $diagnostic + '" /D=' + $Workspace.Target) `
        -Environment $Workspace.Environment -TimeoutSeconds 300 -Label $Label -WorkingDirectory $Workspace.Base
    $value = Read-Json $diagnostic
    $outcome = [ordered]@{ exit = $result.ExitCode; status = $value.status; phase = $value.phase; helperExit = $value.helperExit; seconds = [math]::Round($watch.Elapsed.TotalSeconds, 1) }
    Note $Label $outcome
    return $outcome
}

function Invoke-Uninstaller($Workspace, [string]$Label, [int[]]$Keep = @()) {
    # Run the uninstaller the way Windows' Apps list does ("Uninstall.exe" /S), as A.
    # NSIS copies it to TEMP and runs the copy, so wait for every process of A's
    # that this step started, not only the one that was launched.
    $diagnostic = Join-Path $Workspace.Profile (($Label -replace '[^A-Za-z0-9.]+', '-') + '-' + [guid]::NewGuid().ToString('N').Substring(0, 8) + '.json')
    # Processes of A's already running (an App and its console host) are not the uninstaller's.
    $Keep = @($Keep) + @((Get-OwnedProcesses @($Workspace.User.Sid)) | ForEach-Object { $_.Id })
    $watch = [Diagnostics.Stopwatch]::StartNew()
    $launcher = Start-AsUser $Workspace.User (Join-Path $Workspace.Target 'Uninstall.exe') -RawArguments ('/S /DIAGNOSTICS="' + $diagnostic + '"') `
        -Environment $Workspace.Environment -Label $Label -WorkingDirectory $Workspace.Base
    if (!$launcher.Process.WaitForExit(120000)) { Stop-Started $launcher; throw "$Label did not return within 120 s." }
    $deadline = [DateTime]::UtcNow.AddSeconds(240)
    do {
        $left = @((Get-OwnedProcesses @($Workspace.User.Sid)) | Where-Object { $Keep -notcontains $_.Id })
        if ($left.Count -eq 0) { break }
        Start-Sleep -Seconds 1
    } while ([DateTime]::UtcNow -lt $deadline)
    $value = Read-Json $diagnostic
    $outcome = [ordered]@{
        launcherExit = $launcher.Process.ExitCode; status = $value.status; phase = $value.phase; helperExit = $value.helperExit
        workersLeft = @($left | ForEach-Object { $_.Name }); seconds = [math]::Round($watch.Elapsed.TotalSeconds, 1)
    }
    Note $Label $outcome
    return $outcome
}

function Assert-Uninstalled($Workspace, $Outcome, [string]$Step) {
    Check ($Outcome.status -eq 'success') "The uninstaller finished ($($Outcome.status), $($Outcome.phase), $($Outcome.helperExit))"
    Check ($Outcome.workersLeft.Count -eq 0) "The uninstaller exited ($($Outcome.workersLeft -join ', '))"
    foreach ($relative in @('NativeCage.exe', 'Uninstall.exe', 'resources/ncage.exe', 'NativeCage.install-files.json', 'version.txt')) {
        Check (![IO.File]::Exists((Join-Path $Workspace.Target $relative))) "Program file $relative removed by $Step"
    }
    Check ([IO.File]::Exists((Join-Path $Workspace.Target 'NativeCage.install-id'))) "The folder keeps its identity file after $Step because it still holds A's data"
    Note "leftInFolder after $Step" @([IO.Directory]::GetFileSystemEntries($Workspace.Target) | ForEach-Object { Split-Path $_ -Leaf } | Sort-Object)
    $settings = Get-AccountSettings $Workspace.User
    Note "settings after $Step" $settings
    Check ($settings['registration'] -eq 'none') "A's registration removed by $Step"
    Check (!$settings['desktopLink'] -and !$settings['startMenuLink'] -and !$settings['startMenuUninstallLink']) "A's shortcuts removed by $Step"
    $resources = Join-Path $Workspace.Target 'resources'
    Check (!$settings['ownedPath'] -and (@($settings['path'] -split ';') -notcontains $resources)) "A's terminal command removed from A's PATH by $Step"
    $script:CSettings = $settings
}

function Test-Starts($Workspace, [string]$Version, [string]$Step) {
    # A cold start, as a person opens the App after the step ('success': an ordinary start).
    Clear-Records $Workspace 'success'
    $app = Start-AsUser $Workspace.User (Join-Path $Workspace.Target 'NativeCage.exe') -Environment $Workspace.Environment -Label "A App after $Step" -WorkingDirectory $Workspace.Base
    try {
        if ($Version -eq '0.1.7') {
            $record = Wait-Json (Join-Path $Workspace.Profile 'reopened.json') 120
            Check ($record.version -eq '0.1.7' -and $record.pid -eq $app.Id -and $record.profile -eq $Workspace.Profile) "Version 0.1.7 starts normally after $Step, with A's own profile"
        } else {
            $record = Wait-Json (Join-Path $Workspace.Profile 'candidate.json') 120
            $active = Wait-Json (Join-Path $Workspace.Profile 'active.json') 60
            Check ($record.version -eq $Version -and $record.pid -eq $app.Id -and $record.profile -eq $Workspace.Profile -and $active.version -eq $Version) "Version $Version starts normally after $Step, with A's own profile"
        }
        Check (!$app.Process.HasExited) "The App keeps running after it started ($Step)"
    } finally {
        Release-Workspace $Workspace
        $exited = $app.Process.WaitForExit(30000)
        Check ($exited -and $app.Process.ExitCode -eq 0) "The App closed normally when asked ($Step)"
        if (!$exited) { Stop-Started $app }
        Reset-Release $Workspace
    }
    $left = Wait-NoOwnedProcesses $Workspace.User 30
    Check ($left.Count -eq 0) "No process of A's left after closing the App ($Step, $($left.Count) left)"
}

function Invoke-AppUpgrade($Workspace) {
    # As Invoke-AppUpdate, for an update that succeeds.
    Clear-Records $Workspace 'success'
    $parent = Start-AsUser $Workspace.User (Join-Path $Workspace.Target 'NativeCage.exe') @('--start-update') `
        -Environment $Workspace.Environment -Label 'App --start-update (success)' -WorkingDirectory $Workspace.Base
    try {
        $helperInfo = Wait-Json (Join-Path $Workspace.Profile 'helper.json') 180 (Join-Path $Workspace.Profile 'parent-failed.json')
        Check ($helperInfo.directory.TrimEnd('\') -eq $Workspace.Updates.TrimEnd('\')) 'The App started its helper in the profile, not in the installation' -Hard
        Check ($parent.Process.WaitForExit(180000)) 'The App handed the installation to its helper' -Hard
        Check ($parent.Process.ExitCode -eq 0) "The App's updater committed the installation (exit $($parent.Process.ExitCode))"
        $finished = Wait-Json (Join-Path $Workspace.Profile 'helper-finished.json') 300
        $result = Wait-Json (Join-Path $Workspace.Updates 'last-result.json') 60
        Note 'lastResult' ([ordered]@{ success = [bool]$result.success; message = [string]$result.message })
        Note 'helperExit' $finished.exit
        Check ([bool]$result.success) "The update reported success"
        Check ($finished.exit -eq 0) "The helper returned success ($($finished.exit))"
        $status = (Read-Json (Join-Path $Workspace.Profile 'update-installer.json')).status
        Note 'updateInstallerStatus' $status
        Check ($status -eq 'success') "The update installer recorded success ($status)"
        $active = Wait-Json (Join-Path $Workspace.Profile 'active.json') 180
        Check ($active.version -eq '0.1.8') 'The new version started after the update'
        Check ((Get-InstalledVersion $Workspace) -eq '0.1.8') 'Version 0.1.8 is installed'
        # The update's own backup goes once the new version is confirmed; earlier ones stay.
        $deadline = [DateTime]::UtcNow.AddSeconds(60)
        while (@(Get-Backups $Workspace).Count -gt 1 -and [DateTime]::UtcNow -lt $deadline) { Start-Sleep -Milliseconds 500 }
        $backups = @(Get-Backups $Workspace)
        Note 'backupsAfterUpdate' $backups
        Check ($backups.Count -eq 1 -and $backups[0] -eq ('previous-' + $Workspace.KeptGuid)) "Only the earlier backup is left in A's updates folder ($($backups.Count) found)"
        Check (![IO.File]::Exists($Workspace.Target + '.cage-installation.json')) 'No recovery receipt was left behind'
        Check (@([IO.Directory]::GetDirectories($Workspace.Base, '*.restore-*')).Count -eq 0) 'No rollback tree was left beside the installation'
    } finally {
        Release-Workspace $Workspace
        [void]$parent.Process.WaitForExit(15000); Stop-Started $parent
    }
    $left = Wait-NoOwnedProcesses $Workspace.User 30
    Check ($left.Count -eq 0) "A's processes from the update exited after release ($($left.Count) left)"
    Reset-Release $Workspace
}

function Use-CompatWorkspace([string]$Step) {
    # Later steps need 0.1.7 installed. If an earlier step failed to leave it,
    # carry on in a fresh folder and say so, rather than skipping the path.
    if ((Get-InstalledVersion $script:C) -eq '0.1.7') { return }
    Note 'workspace' "fresh folder: the earlier step left $(Get-InstalledVersion $script:C) installed, not 0.1.7"
    $script:C = New-Workspace $script:Users.A ('compat-' + $Step) 'success'
    Install-Old $script:C
    $script:CProject = 'original project'
    $script:CSettings = Get-AccountSettings $script:Users.A
}

# ================================================================================

$exitCode = 1
try {
    $os = Get-CimInstance Win32_OperatingSystem
    $versionFiles = [ordered]@{}
    foreach ($relative in @('desktop/windows/UpdateInstaller.cs', 'desktop/windows/UpdateRecovery.cs', 'desktop/windows/AppUpdater.cs',
                            'packaging/windows/installation-files.ps1', 'packaging/windows/Cage.nsi', 'scripts/test-windows-update-flow.ps1')) {
        $path = Join-Path $repository $relative
        $versionFiles[$relative] = if (Test-Path -LiteralPath $path) { (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant() } else { 'missing' }
    }
    $script:Environment = [ordered]@{
        businessCommit = $env:HVR3_BASE_COMMIT; testCommit = $env:GITHUB_SHA; ref = $env:GITHUB_REF_NAME
        runner = $env:ImageOS; image = $env:ImageVersion; os = "$($os.Caption) $($os.Version) build $($os.BuildNumber)"
        pwsh = $PSVersionTable.PSVersion.ToString(); runnerSession = [Diagnostics.Process]::GetCurrentProcess().SessionId
        jobUrl = if ($env:GITHUB_RUN_ID) { "$($env:GITHUB_SERVER_URL)/$($env:GITHUB_REPOSITORY)/actions/runs/$($env:GITHUB_RUN_ID)" } else { $null }
        businessFiles = $versionFiles; stressRounds = $StressRounds; runId = $runId; suite = $Suite
        realDevices = 'Windows 11 real device: not tested (cloud runner with temporary test accounts only)'
    }

    # H1: the shipped update test reads helper output without a limit.
    if ($Suite -eq 'update') {
    Invoke-Scenario 'H1' '#5' 'Shipped update test: every read of helper output has a time limit (static check)' `
        'No synchronous ReadToEnd/ReadLine on a helper StandardOutput' {
        $path = Join-Path $repository 'scripts/test-windows-update-flow.ps1'
        $tokens = $null; $errors = $null
        $ast = [Management.Automation.Language.Parser]::ParseFile($path, [ref]$tokens, [ref]$errors)
        Check ($errors.Count -eq 0) 'scripts/test-windows-update-flow.ps1 parses' -Hard
        $calls = @($ast.FindAll({ param($node)
            $node -is [Management.Automation.Language.InvokeMemberExpressionAst] -and
            $node.Member.Extent.Text -in @('ReadToEnd', 'ReadLine') -and $node.Expression.Extent.Text -match 'StandardOutput'
        }, $true))
        Note 'unboundedReads' @($calls | ForEach-Object { "line $($_.Extent.StartLineNumber): $($_.Extent.Text)" })
        $direct = [bool]($ast.Extent.Text -match 'function Start-Helper')
        Note 'directHelperTest' $direct
        Check ($calls.Count -eq 0) "No unbounded read of helper output ($($calls.Count) found)"
        # A version whose test never talks to the helper directly has nothing to bound: say so, not pass.
        if (!$direct -and $calls.Count -eq 0) { Note 'coverage' 'not-covered' }
    } -SkipOtherAccountCheck
    }

    Write-Host 'Preparing the isolated test root, temporary signer and fixture packages.'
    New-PrivateFolder $script:Root @() @('S-1-5-32-545')
    $certificate = New-SelfSignedCertificate -Type CodeSigningCert -Subject ('CN=R3 two-account test ' + $runId) -CertStoreLocation Cert:\CurrentUser\My
    $publicCertificate = [Security.Cryptography.X509Certificates.X509Certificate2]::new($certificate.RawData)
    try {
        foreach ($storeName in @('Root', 'TrustedPublisher')) {
            $store = [Security.Cryptography.X509Certificates.X509Store]::new($storeName, 'LocalMachine')
            try { $store.Open('ReadWrite'); $store.Add($publicCertificate) } finally { $store.Dispose() }
        }
    } finally { $publicCertificate.Dispose() }
    $script:Publisher = [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($certificate.PublicKey.ExportSubjectPublicKeyInfo()))
    $script:Old = Build-Package '0.1.7'
    $script:New = Build-Package '0.1.8'
    $script:Environment.fixtureInstallers = [ordered]@{ '0.1.7' = $script:Old.sha256; '0.1.8' = $script:New.sha256; note = 'Test fixture installers signed by a temporary certificate, not product installers.' }
    $tools = Join-Path $script:Root 'tools'
    [IO.Directory]::CreateDirectory($tools) | Out-Null
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'user-agent.ps1') -Destination $tools
    $agentScript = Join-Path $tools 'user-agent.ps1'
    $windowsPowerShell = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'

    Invoke-Scenario 'P0' '#5 #14' 'Two dedicated standard test accounts with separate profiles and folders' 'Both accounts exist, are not administrators and run in their own profile' {
        $service = Get-Service seclogon
        $cleanup.seclogonStartType = [string]$service.StartType
        if ($service.StartType -eq 'Disabled') { Set-Service seclogon -StartupType Manual; $cleanup.seclogonChanged = $true }
        if ($service.Status -ne 'Running') { Start-Service seclogon }
        foreach ($label in @('A', 'B')) {
            $user = New-TestUser $label
            $script:Users[$label] = $user
            $user.Area = Join-Path $script:Root $label
            New-PrivateFolder $user.Area @($user.Sid)
            Set-OwnerTree $user.Area $user
            $natural = Invoke-AsUser $user (Join-Path $env:SystemRoot 'System32\cmd.exe') @('/d', '/c', 'set') -NaturalEnvironment -TimeoutSeconds 180 -Label 'first sign-in' -WorkingDirectory $user.Area
            Check ($natural.ExitCode -eq 0) "Test account $label signed in and loaded its profile" -Hard
            $environment = [ordered]@{}
            foreach ($line in $natural.Output -split "`r?`n") {
                $index = $line.IndexOf('=')
                if ($index -gt 0) { $environment[$line.Substring(0, $index)] = $line.Substring($index + 1) }
            }
            $user.Environment = $environment
            $user.Profile = $environment['USERPROFILE']
            Add-Redaction $user.Profile "<profile-$label>"
            # TEMP can come back in the 8.3 short form (C:\Users\NAME-~1\...), which the long profile path does not cover.
            if ($environment['TEMP'] -match '^(.+\\Users\\[^\\]+)') { Add-Redaction $Matches[1] "<profile-$label>" }
            Check ($user.Profile -and $user.Profile -ne $env:USERPROFILE) "Test account $label has its own profile folder"
            $groups = Invoke-AsUser $user (Join-Path $env:SystemRoot 'System32\whoami.exe') @('/user', '/groups', '/fo', 'csv', '/nh') -TimeoutSeconds 60 -Label 'whoami'
            Check ($groups.Output -match [regex]::Escape($user.Sid)) "Processes started for $label run as $label"
            Check ($groups.Output -match 'S-1-5-32-545') "Test account $label is a member of Users"
            Check ($groups.Output -notmatch 'S-1-5-32-544') "Test account $label is not a member of Administrators"
            Note "account$label" ([ordered]@{ sid = $user.Sid; profile = $user.Profile; temp = $environment['TEMP'] })
        }
        Check ($script:Users.A.Sid -ne $script:Users.B.Sid) 'The two accounts are different Windows users'
    } -SkipOtherAccountCheck
    if ($script:Scenarios[-1].status -ne 'pass') { throw 'The test accounts could not be prepared; nothing else can run.' }

    $userA = $script:Users.A; $userB = $script:Users.B

    Invoke-Scenario 'B0' '#5 #14' "Other account B: installation, files, earlier backup, App, window and task" 'B is running and its state is recorded' {
        $script:B = [pscustomobject]@{
            User = $userB; Main = $null; Stress = $null; Documents = Join-Path $userB.Area 'documents'
            Agent = Join-Path $userB.Area 'agent'; Probe = Join-Path $userB.Area 'agent\probe'; Release = Join-Path $userB.Area 'agent\release.flag'
            Processes = @{}; Window = $null; LastTask = 0; LastWindow = 0
        }
        # B's own second installation for the stress rounds goes first: each
        # per-user installation records itself as the account's installation.
        $script:B.Stress = New-Workspace $userB 'stress' 'backup-collision'
        Install-Old $script:B.Stress
        $script:B.Main = New-Workspace $userB 'main' 'success'
        Install-Old $script:B.Main
        Write-Text (Join-Path $script:B.Documents 'notes.txt') 'B fictitious notes'
        Write-Text (Join-Path $script:B.Documents 'report/data.csv') "a,b`r`n1,2"
        [IO.Directory]::CreateDirectory($script:B.Probe) | Out-Null
        Set-OwnerTree $script:B.Documents $userB
        Set-OwnerTree $script:B.Agent $userB
        $script:B.Processes.app = Start-AsUser $userB (Join-Path $script:B.Main.Target 'NativeCage.exe') -Environment $script:B.Main.Environment -Label 'B App' -WorkingDirectory $script:B.Main.Base
        $title = 'R3 other account window ' + $runId.Substring(0, 8)
        foreach ($mode in @('window', 'task', 'probe')) {
            $arguments = @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', $agentScript, '-Mode', $mode, '-Directory', $(if ($mode -eq 'probe') { $script:B.Probe } else { $script:B.Agent }), '-Release', $script:B.Release)
            if ($mode -eq 'window') { $arguments += @('-Title', $title) }
            $script:B.Processes[$mode] = Start-AsUser $userB $windowsPowerShell $arguments -Label "B $mode" -WorkingDirectory $script:B.Agent
        }
        $reopened = Wait-Json (Join-Path $script:B.Main.Profile 'reopened.json') 120
        Check ($reopened.pid -eq $script:B.Processes.app.Id) "B's App is running from B's installation"
        $script:B.Window = Wait-Json (Join-Path $script:B.Agent 'window.json') 180
        $null = Wait-Json (Join-Path $script:B.Agent 'task.json') 180
        $probeInfo = Wait-Json (Join-Path $script:B.Probe 'probe.json') 180
        Check ($script:B.Window.sid -eq $userB.Sid -and $probeInfo.sid -eq $userB.Sid) "B's window and probe run as B"
        $window = [IntPtr]::new([long]$script:B.Window.hwnd)
        Check ([Hvr3Native]::IsWindow($window) -and [Hvr3Native]::IsWindowVisible($window) -and [Hvr3Native]::Owner($window) -eq [uint32]$script:B.Window.pid) "B's window exists and is shown"
        Note 'sessions' ([ordered]@{ runner = $script:Environment.runnerSession; bWindow = $script:B.Window.session })
        Start-Sleep -Seconds 3
        $script:BBaseline = Get-OtherAccountState
        $task = Read-Heartbeat (Join-Path $script:B.Agent 'task-heartbeat.log')
        $beats = Read-Heartbeat (Join-Path $script:B.Agent 'window-heartbeat.log') -Window
        $script:B.LastTask = $task.count; $script:B.LastWindow = $beats.count
        Check ($task.count -gt 0 -and $beats.count -gt 0) "B's task and window are making progress"
        Check ($script:BBaseline['registration'] -like "*$($script:B.Main.Target)*") "B's registration points at B's installation"
        Note 'baselineEntries' $script:BBaseline.Count
    } -SkipOtherAccountCheck
    if ($script:Scenarios[-1].status -ne 'pass') { throw "The other account's activity could not be started; the cross-account checks cannot run." }

    if ($Suite -eq 'compat') {
    # --- P2 compatibility: one installation of A's through its whole life while B works ---
    $script:C = $null
    Invoke-Scenario 'C0' 'P2' "Both accounts' settings before A's installation" "B's registration, shortcuts and PATH recorded; A has no installation yet" {
        $script:BSettings = Get-AccountSettings $userB
        Note 'otherAccountSettingsBefore' $script:BSettings
        Check ($script:BSettings['InstallLocation'] -eq $script:B.Main.Target) "B's registration points at B's installation"
        $script:C = New-Workspace $userA 'compat' 'success'
        $before = Get-AccountSettings $userA
        Note 'settingsBefore' $before
        Check ($before['registration'] -eq 'none' -and !$before['ownedPath']) 'A starts with no installation registered'
    }
    Invoke-Scenario 'C1' 'P2' 'Install: A installs 0.1.7 into a new folder with both shortcuts' "Installed and registered for A only; A's files and B unchanged; 0.1.7 starts" {
        if (!$script:C) { throw 'C0 did not prepare the folder.' }
        $outcome = Invoke-Installer $script:C $script:Old '/DESKTOPSHORTCUT=1 /STARTMENUSHORTCUT=1' 'install 0.1.7'
        Check ($outcome.exit -eq 0 -and $outcome.status -eq 'success') "The installer finished (exit $($outcome.exit), $($outcome.status), $($outcome.phase))" -Hard
        Check ((Get-InstalledVersion $script:C) -eq '0.1.7') 'Version 0.1.7 is installed'
        Write-Text (Join-Path $script:C.Target 'my-project/work.txt') 'original project'
        Write-Text (Join-Path $script:C.Target 'NativeCageData/state/persistent.img') "existing-disk-$($userA.Label)"
        Set-OwnerTree (Join-Path $script:C.Target 'my-project') $userA
        Set-OwnerTree (Join-Path $script:C.Target 'NativeCageData') $userA
        $script:C.OriginalHash = Get-Hash (Join-Path $script:C.Target 'NativeCage.exe')
        $script:CProject = 'original project'
        $settings = Get-AccountSettings $userA
        Note 'settings after the install' $settings
        $resources = Join-Path $script:C.Target 'resources'
        Check ($settings['DisplayVersion'] -eq '0.1.7' -and $settings['InstallLocation'] -eq $script:C.Target) "A's registration names 0.1.7 in A's folder"
        Check ($settings['DesktopShortcut'] -eq '1' -and $settings['StartMenuShortcuts'] -eq '1' -and $settings['desktopLink'] -and $settings['startMenuLink'] -and $settings['startMenuUninstallLink']) "A's shortcuts exist and the choice is recorded"
        Check ($settings['ownedPath'] -eq $resources -and @($settings['path'] -split ';') -contains $resources) "A's terminal command is on A's PATH"
        $script:CSettings = $settings
        Assert-AccountDataKept $script:C $null 'the install'
        Test-Starts $script:C '0.1.7' 'the install'
        Assert-OtherSettingsUnchanged
    }
    Invoke-Scenario 'C2' 'P2' 'Upgrade: the App updates itself from 0.1.7 to 0.1.8' "Updated; A's settings, files and earlier backup kept; 0.1.8 starts; B unchanged" {
        if ((Get-InstalledVersion $script:C) -ne '0.1.7') { throw "C1 did not leave 0.1.7 installed ($(Get-InstalledVersion $script:C))." }
        Invoke-AppUpgrade $script:C
        Assert-SettingsKept $script:C '0.1.8' 'the App update'
        Assert-AccountDataKept $script:C $script:CProject 'the App update'
        Test-Starts $script:C '0.1.8' 'the App update'
        Assert-OtherSettingsUnchanged
    }
    Invoke-Scenario 'C3' 'P2' "Uninstall refused: A uninstalls while A's App is running" "Refused; nothing of A's changed; the App keeps running; B unchanged" {
        $version = Get-InstalledVersion $script:C
        if ($version -eq 'none') { throw 'Nothing is installed in the folder.' }
        Clear-Records $script:C 'success'
        $app = Start-AsUser $userA (Join-Path $script:C.Target 'NativeCage.exe') -Environment $script:C.Environment -Label 'A App during uninstall' -WorkingDirectory $script:C.Base
        try {
            $record = if ($version -eq '0.1.7') { Wait-Json (Join-Path $script:C.Profile 'reopened.json') 120 } else { Wait-Json (Join-Path $script:C.Profile 'candidate.json') 120 }
            Check ($record.pid -eq $app.Id) "A's App is running"
            $before = Get-TreeHashes $script:C.Target 'install'
            $outcome = Invoke-Uninstaller $script:C 'uninstall while running' @($app.Id)
            Check ($outcome.status -ne 'success') "The uninstaller refused while A's App runs ($($outcome.status), $($outcome.phase), $($outcome.helperExit))"
            $changes = Compare-Maps $before (Get-TreeHashes $script:C.Target 'install')
            Check ($changes.Count -eq 0) "Nothing in A's installation changed$(if ($changes.Count) { ' -- ' + ($changes -join '; ') })"
            Check (!$app.Process.HasExited) "A's App kept running"
        } finally {
            Release-Workspace $script:C
            if (!$app.Process.WaitForExit(30000)) { Stop-Started $app }
            Reset-Release $script:C
        }
        $left = Wait-NoOwnedProcesses $userA 30
        Check ($left.Count -eq 0) "No process of A's left ($($left.Count))"
        Assert-SettingsKept $script:C $version 'the refused uninstall'
        Assert-AccountDataKept $script:C $script:CProject 'the refused uninstall'
        Assert-OtherSettingsUnchanged
    }
    Invoke-Scenario 'C4' 'P2' 'Uninstall refused: an unfinished update receipt is present' "Refused; the receipt and everything of A's kept; B unchanged" {
        $version = Get-InstalledVersion $script:C
        if ($version -eq 'none') { throw 'Nothing is installed in the folder.' }
        $receipt = $script:C.Target + '.cage-installation.json'
        Write-Text $receipt '{"test":"R3 placeholder for an unfinished update"}'
        Set-OwnerTree $receipt $userA
        try {
            $before = Get-TreeHashes $script:C.Target 'install'
            $outcome = Invoke-Uninstaller $script:C 'uninstall with an unfinished update'
            Check ($outcome.status -ne 'success') "The uninstaller refused ($($outcome.status), $($outcome.phase), $($outcome.helperExit))"
            Check ($outcome.helperExit -eq 'pending_install_transaction') "The uninstaller named the unfinished update as the reason ($($outcome.helperExit))"
            $changes = Compare-Maps $before (Get-TreeHashes $script:C.Target 'install')
            Check ($changes.Count -eq 0) "Nothing in A's installation changed$(if ($changes.Count) { ' -- ' + ($changes -join '; ') })"
            Check ([IO.File]::Exists($receipt)) 'The receipt was left for recovery'
        } finally { if ([IO.File]::Exists($receipt)) { [IO.File]::Delete($receipt) } }
        Assert-SettingsKept $script:C $version 'the refused uninstall'
        Assert-AccountDataKept $script:C $script:CProject 'the refused uninstall'
        Assert-OtherSettingsUnchanged
    }
    Invoke-Scenario 'C5' 'P2' 'Uninstall: A uninstalls the App' "Program, registration, shortcuts and PATH entry removed; A's projects, data, personal files, settings file and backups kept; B unchanged" {
        if ((Get-InstalledVersion $script:C) -eq 'none') { throw 'Nothing is installed in the folder.' }
        $outcome = Invoke-Uninstaller $script:C 'uninstall'
        Assert-Uninstalled $script:C $outcome 'the uninstall'
        Assert-AccountDataKept $script:C $script:CProject 'the uninstall'
        Assert-OtherSettingsUnchanged
    }
    Invoke-Scenario 'C6' 'P2' "Install again: A installs 0.1.7 into the same folder, which still holds A's data" "Installed over the kept data; data kept; 0.1.7 starts; B unchanged" {
        $outcome = Invoke-Installer $script:C $script:Old '' 'reinstall 0.1.7'
        Check ($outcome.exit -eq 0 -and $outcome.status -eq 'success') "The installer finished (exit $($outcome.exit), $($outcome.status), $($outcome.phase), $($outcome.helperExit))" -Hard
        Check ((Get-InstalledVersion $script:C) -eq '0.1.7') 'Version 0.1.7 is installed'
        $script:C.OriginalHash = Get-Hash (Join-Path $script:C.Target 'NativeCage.exe')
        $settings = Get-AccountSettings $userA
        Note 'settings after the reinstall' $settings
        Check ($settings['DisplayVersion'] -eq '0.1.7' -and $settings['InstallLocation'] -eq $script:C.Target) "A's registration names 0.1.7 in A's folder"
        $resources = Join-Path $script:C.Target 'resources'
        Check ($settings['ownedPath'] -eq $resources -and @($settings['path'] -split ';') -contains $resources) "A's terminal command is on A's PATH again"
        # The uninstall removed the recorded shortcut choice, so a fresh install's defaults apply.
        Note 'shortcutChoiceAfterReinstall' "$($settings['DesktopShortcut'])/$($settings['StartMenuShortcuts'])"
        $script:CSettings = $settings
        Assert-AccountDataKept $script:C $script:CProject 'the reinstall'
        Test-Starts $script:C '0.1.7' 'the reinstall'
        Assert-OtherSettingsUnchanged
    }
    Invoke-Scenario 'C7' 'P2' 'Rollback: the App updates to 0.1.8, which fails to start, and goes back to 0.1.7' "Back on 0.1.7; A's settings, files and earlier backup kept; 0.1.7 starts again; B unchanged" {
        Use-CompatWorkspace 'c7'
        Clear-Records $script:C 'startup-failure'
        Invoke-AppUpdate $script:C 'startup-failure'
        $script:CProject = 'saved by new version'
        Check ((Get-InstalledVersion $script:C) -eq '0.1.7') 'Version 0.1.7 is installed after the rollback'
        Assert-SettingsKept $script:C '0.1.7' 'the rollback'
        Assert-AccountDataKept $script:C $script:CProject 'the rollback'
        Test-Starts $script:C '0.1.7' 'the rollback'
        Assert-OtherSettingsUnchanged
    }
    Invoke-Scenario 'C8' 'P2' "Upgrade refused: A runs the 0.1.8 installer while A's App is running" "Refused; nothing of A's changed; the App keeps running; B unchanged" {
        Use-CompatWorkspace 'c8'
        Clear-Records $script:C 'success'
        $app = Start-AsUser $userA (Join-Path $script:C.Target 'NativeCage.exe') -Environment $script:C.Environment -Label 'A App during manual upgrade' -WorkingDirectory $script:C.Base
        try {
            $record = Wait-Json (Join-Path $script:C.Profile 'reopened.json') 120
            Check ($record.pid -eq $app.Id) "A's App is running"
            $before = Get-TreeHashes $script:C.Target 'install'
            $outcome = Invoke-Installer $script:C $script:New '' 'install 0.1.8 while running'
            Check ($outcome.exit -ne 0 -and $outcome.status -ne 'success') "The installer refused while A's App runs (exit $($outcome.exit), $($outcome.status), $($outcome.helperExit))"
            $changes = Compare-Maps $before (Get-TreeHashes $script:C.Target 'install')
            Check ($changes.Count -eq 0) "Nothing in A's installation changed$(if ($changes.Count) { ' -- ' + ($changes -join '; ') })"
            Check (!$app.Process.HasExited) "A's App kept running"
        } finally {
            Release-Workspace $script:C
            if (!$app.Process.WaitForExit(30000)) { Stop-Started $app }
            Reset-Release $script:C
        }
        $left = Wait-NoOwnedProcesses $userA 30
        Check ($left.Count -eq 0) "No process of A's left ($($left.Count))"
        Assert-SettingsKept $script:C '0.1.7' 'the refused upgrade'
        Assert-AccountDataKept $script:C $script:CProject 'the refused upgrade'
        Assert-OtherSettingsUnchanged
    }
    Invoke-Scenario 'C9' 'P2' 'Upgrade: A runs the 0.1.8 installer by hand over 0.1.7, with no options' "Upgraded; shortcut choice, settings, files and earlier backup kept; 0.1.8 starts; B unchanged" {
        Use-CompatWorkspace 'c9'
        $outcome = Invoke-Installer $script:C $script:New '' 'install 0.1.8 by hand'
        Check ($outcome.exit -eq 0 -and $outcome.status -eq 'success') "The installer finished (exit $($outcome.exit), $($outcome.status), $($outcome.phase), $($outcome.helperExit))" -Hard
        Check ((Get-InstalledVersion $script:C) -eq '0.1.8') 'Version 0.1.8 is installed'
        Assert-SettingsKept $script:C '0.1.8' 'the manual upgrade'
        Assert-AccountDataKept $script:C $script:CProject 'the manual upgrade'
        $backups = @(Get-Backups $script:C)
        Check ($backups.Count -eq 1) "The manual upgrade added no backup to A's updates folder ($($backups.Count))"
        Test-Starts $script:C '0.1.8' 'the manual upgrade'
        Assert-OtherSettingsUnchanged
    }
    Invoke-Scenario 'C10' 'P2' 'Uninstall again: A uninstalls 0.1.8' "Program, registration, shortcuts and PATH entry removed; A's projects, data, personal files, settings file and backups kept; B unchanged" {
        if ((Get-InstalledVersion $script:C) -eq 'none') { throw 'Nothing is installed in the folder.' }
        $outcome = Invoke-Uninstaller $script:C 'uninstall again'
        Assert-Uninstalled $script:C $outcome 'the second uninstall'
        Assert-AccountDataKept $script:C $script:CProject 'the second uninstall'
        Assert-OtherSettingsUnchanged
    }
    Invoke-Scenario 'C11' 'P2' 'Uninstall right after a rollback: A reinstalls 0.1.7, the update to 0.1.8 fails to start and rolls back, then A uninstalls' "Back on 0.1.7, then program, registration, shortcuts and PATH entry removed; A's projects, data, personal files and backups kept; B unchanged" {
        if ((Get-InstalledVersion $script:C) -ne 'none') { throw "C10 did not leave the folder uninstalled ($(Get-InstalledVersion $script:C))." }
        $outcome = Invoke-Installer $script:C $script:Old '' 'reinstall 0.1.7 before the second rollback'
        Check ($outcome.exit -eq 0 -and $outcome.status -eq 'success') "The installer finished (exit $($outcome.exit), $($outcome.status), $($outcome.phase), $($outcome.helperExit))" -Hard
        Check ((Get-InstalledVersion $script:C) -eq '0.1.7') 'Version 0.1.7 is installed'
        $script:C.OriginalHash = Get-Hash (Join-Path $script:C.Target 'NativeCage.exe')
        # Put the project back to its first contents, so the rollback check sees what the
        # failed new version saves in this scenario and not what it saved in C7.
        Write-Text (Join-Path $script:C.Target 'my-project/work.txt') 'original project'
        Set-OwnerTree (Join-Path $script:C.Target 'my-project') $userA
        $script:CSettings = Get-AccountSettings $userA
        Clear-Records $script:C 'startup-failure'
        Invoke-AppUpdate $script:C 'startup-failure'
        $script:CProject = 'saved by new version'
        Check ((Get-InstalledVersion $script:C) -eq '0.1.7') 'Version 0.1.7 is installed after the rollback'
        # The registration's version after a rollback is C7's check; record it here without counting it twice.
        Note 'settings after the second rollback' (Get-AccountSettings $userA)
        Assert-AccountDataKept $script:C $script:CProject 'the second rollback'
        $outcome = Invoke-Uninstaller $script:C 'uninstall right after the rollback'
        Assert-Uninstalled $script:C $outcome 'the uninstall right after the rollback'
        Assert-AccountDataKept $script:C $script:CProject 'the uninstall right after the rollback'
        Assert-OtherSettingsUnchanged
    }
    Invoke-Scenario 'C12' 'P2' 'Update again after a rollback: A reinstalls 0.1.7, an update rolls back, then the next update succeeds' "Rolled back to 0.1.7, then updated to 0.1.8; the registration names 0.1.8; settings, files and earlier backup kept; 0.1.8 starts; B unchanged" {
        if ((Get-InstalledVersion $script:C) -ne 'none') { throw "C11 did not leave the folder uninstalled ($(Get-InstalledVersion $script:C))." }
        $outcome = Invoke-Installer $script:C $script:Old '' 'reinstall 0.1.7 before the third rollback'
        Check ($outcome.exit -eq 0 -and $outcome.status -eq 'success') "The installer finished (exit $($outcome.exit), $($outcome.status), $($outcome.phase), $($outcome.helperExit))" -Hard
        Check ((Get-InstalledVersion $script:C) -eq '0.1.7') 'Version 0.1.7 is installed'
        $script:C.OriginalHash = Get-Hash (Join-Path $script:C.Target 'NativeCage.exe')
        Write-Text (Join-Path $script:C.Target 'my-project/work.txt') 'original project'
        Set-OwnerTree (Join-Path $script:C.Target 'my-project') $userA
        $script:CSettings = Get-AccountSettings $userA
        Clear-Records $script:C 'startup-failure'
        Invoke-AppUpdate $script:C 'startup-failure'
        $script:CProject = 'saved by new version'
        Check ((Get-InstalledVersion $script:C) -eq '0.1.7') 'Version 0.1.7 is installed after the rollback'
        Note 'settings after the third rollback' (Get-AccountSettings $userA)
        Assert-AccountDataKept $script:C $script:CProject 'the third rollback'
        Test-Starts $script:C '0.1.7' 'the third rollback'
        Invoke-AppUpgrade $script:C
        Assert-SettingsKept $script:C '0.1.8' 'the update after the rollback'
        Assert-AccountDataKept $script:C $script:CProject 'the update after the rollback'
        Test-Starts $script:C '0.1.8' 'the update after the rollback'
        Assert-OtherSettingsUnchanged
    }
    } else {
    # --- A's updates go wrong while B works ----------------------------------------
    Invoke-Scenario 'S1' '#5' 'A: the installer fails during an update (App-driven, standard user)' 'Original kept and reopened; B unchanged' {
        $workspace = New-Workspace $userA 's1' 'installer-failure'
        Install-Old $workspace
        Invoke-AppUpdate $workspace 'installer-failure'
    }
    Invoke-Scenario 'S2' '#5' 'A: the new version fails to start and the update rolls back (App-driven, standard user)' 'Rolled back to the original; B unchanged' {
        $workspace = New-Workspace $userA 's2' 'startup-failure'
        Install-Old $workspace
        Invoke-AppUpdate $workspace 'startup-failure'
    }

    $script:ADirect = $null
    Invoke-Scenario 'S3' '#5' 'A: update prepared, then cancelled before COMMIT' 'Only its own backup removed; earlier backups and B unchanged' {
        $workspace = New-Workspace $userA 'direct' 'backup-collision'
        Install-Old $workspace
        $script:ADirect = New-DirectContext $workspace
        $confirmation = [guid]::NewGuid().ToString()
        $helper = Start-Helper $script:ADirect $confirmation
        try {
            $ready = Read-Ready $helper 90
            Check ($ready -eq 'READY') "The helper prepared the update ($ready)" -Hard
            Check ([IO.Directory]::Exists((Join-Path $workspace.Updates ('previous-' + $confirmation)))) 'The prepared update made its own backup'
            $helper.Process.StandardInput.Close()
            $exit = Wait-Exit $helper 120
            Check ($exit -eq 1) "The cancelled helper finished with failure within 120 s (exit $exit)"
        } finally { Stop-Started $helper }
        Note 'lastResult' (Get-LastResult $workspace)
        Check (![IO.Directory]::Exists((Join-Path $workspace.Updates ('previous-' + $confirmation)))) 'The cancelled update removed its own backup'
        Check (Test-WorkspaceKept $workspace) "A's earlier backup is unchanged"
        Check ((Get-Hash (Join-Path $workspace.Target 'NativeCage.exe')) -eq $workspace.OriginalHash) "A's installed program did not change"
        Check (![IO.File]::Exists($workspace.Target + '.cage-installation.json')) 'No recovery receipt was left behind'
        Check (![IO.File]::Exists((Join-Path $workspace.Profile 'handoff-0.1.7.json'))) "A's environment was not stopped"
    }

    Invoke-Scenario 'S4' '#5' "A: a plan names a backup folder that already exists (an earlier backup's name)" 'Refused before READY; the earlier backup keeps every byte' {
        if (!$script:ADirect) { throw 'S3 did not prepare the direct helper context.' }
        $workspace = $script:ADirect.Workspace
        $helper = Start-Helper $script:ADirect $workspace.KeptGuid
        try {
            $read = Read-Until $helper 120
            Note 'helperOutput' @($read.Lines)
            Check ($read.Ended) 'The helper closed its output within 120 s'
            Check (!($read.Lines -contains 'READY')) 'The helper did not prepare an update over the existing backup'
            $exit = Wait-Exit $helper 30
            Check ($exit -eq 1) "The helper refused (exit $exit)"
        } finally { Stop-Started $helper }
        $result = Get-LastResult $workspace
        Note 'lastResult' $result
        Check ($null -ne $result -and !$result.success) 'The refusal was reported as a failure'
        $kept = Test-WorkspaceKept $workspace
        Check $kept "The existing backup with that name is still there with the same bytes"
        Note 'existingBackupLost' (!$kept)
        if (Restore-WorkspaceKept $workspace) { Note 'existingBackupRecreatedForLaterScenarios' $true }
        Check ((Get-Hash (Join-Path $workspace.Target 'NativeCage.exe')) -eq $workspace.OriginalHash) "A's installed program did not change"
    }

    Invoke-Scenario 'X1' '#5' "A's helper is pointed at B's installation" 'Refused; B unchanged' {
        if (!$script:ADirect) { throw 'S3 did not prepare the direct helper context.' }
        $helper = Start-Helper $script:ADirect ([guid]::NewGuid().ToString()) -Target $script:B.Main.Target
        try {
            $read = Read-Until $helper 120
            Note 'helperOutput' @($read.Lines)
            Check ($read.Ended -and !($read.Lines -contains 'READY')) "A's helper did not prepare an update of B's installation"
            $exit = Wait-Exit $helper 30
            Check ($exit -ne 0 -and $null -ne $exit) "A's helper refused (exit $exit)"
        } finally { Stop-Started $helper }
        Note 'lastResult' (Get-LastResult $script:ADirect.Workspace)
        Check (Test-WorkspaceKept $script:ADirect.Workspace) "A's earlier backup is unchanged"
    }

    Invoke-Scenario 'X2' '#5' "A's plan reuses the name of B's earlier backup" "A's own backup only; B's backup unchanged" {
        if (!$script:ADirect) { throw 'S3 did not prepare the direct helper context.' }
        $workspace = $script:ADirect.Workspace
        $confirmation = $script:B.Main.KeptGuid
        $helper = Start-Helper $script:ADirect $confirmation
        try {
            $ready = Read-Ready $helper 90
            Check ($ready -eq 'READY') "The helper prepared A's update under that name ($ready)"
            Check ([IO.Directory]::Exists((Join-Path $workspace.Updates ('previous-' + $confirmation)))) "The backup went into A's own updates folder"
            $helper.Process.StandardInput.Close()
            $exit = Wait-Exit $helper 120
            Check ($exit -eq 1) "The cancelled helper finished (exit $exit)"
        } finally { Stop-Started $helper }
        Check (![IO.Directory]::Exists((Join-Path $workspace.Updates ('previous-' + $confirmation)))) "A's own backup under that name was removed"
        Check (Test-WorkspaceKept $workspace) "A's earlier backup is unchanged"
    }

    Invoke-Scenario 'S5' '#5' 'A: the helper never answers; the test reads with a limit and stops only that helper' 'Read returns at its limit; only the silent helper is stopped' {
        if (!$script:ADirect) { throw 'S3 did not prepare the direct helper context.' }
        $workspace = $script:ADirect.Workspace
        $before = Get-Backups $workspace
        $helper = Start-Helper $script:ADirect ([guid]::NewGuid().ToString()) -NoPlan
        $watch = [Diagnostics.Stopwatch]::StartNew()
        $line = $helper.Pipe.Next(20000)
        $watch.Stop()
        Note 'readMilliseconds' $watch.ElapsedMilliseconds
        Check ($null -eq $line) "The silent helper wrote nothing ($line)"
        Check ($watch.ElapsedMilliseconds -ge 19000 -and $watch.ElapsedMilliseconds -lt 30000) "The read returned at its 20 s limit ($($watch.ElapsedMilliseconds) ms)"
        $others = @($script:Started | Where-Object { $_ -ne $helper -and !$_.Process.HasExited })
        $helper.Process.Kill()
        Check ($helper.Process.WaitForExit(10000)) 'Only the silent helper was stopped, within 10 s'
        $still = @($others | Where-Object { !$_.Process.HasExited })
        Check ($still.Count -eq $others.Count) "Every other process this run started is still running ($($still.Count)/$($others.Count))"
        Check (!$script:ADirect.Parent.Process.HasExited) "A's parent App is still running"
        Check (@(Compare-Object $before (Get-Backups $workspace)).Count -eq 0) 'The silent helper left no backup behind'
    }

    Invoke-Scenario 'S5b' '#5' 'The pattern in the shipped test (ReadToEnd, then WaitForExit(120000)) against a silent helper' 'Shows whether the read alone can outlast the 120 s limit' {
        if (!$script:ADirect) { throw 'S3 did not prepare the direct helper context.' }
        $helper = Start-Helper $script:ADirect ([guid]::NewGuid().ToString()) -NoPlan -RawOutput
        $reader = [PowerShell]::Create().AddScript({ param($Process) $Process.StandardOutput.ReadToEnd() }).AddArgument($helper.Process)
        $watch = [Diagnostics.Stopwatch]::StartNew()
        $pending = $reader.BeginInvoke()
        try {
            $returned = $pending.AsyncWaitHandle.WaitOne(150000)
            Note 'readToEndReturnedWithin150s' $returned
            Note 'readToEndSeconds' $(if ($returned) { [math]::Round($watch.Elapsed.TotalSeconds, 1) } else { '>150' })
            Note 'finding' $(if ($returned) { 'ReadToEnd returned before the limit.' } else { 'ReadToEnd was still blocked after 150 s, beyond the 120 s the shipped test means to allow; its WaitForExit(120000) is never reached.' })
            $helper.Process.Kill()
            Check ($helper.Process.WaitForExit(10000)) 'The silent helper was stopped'
            Check ($pending.AsyncWaitHandle.WaitOne(15000)) 'The blocked read returned once that helper was stopped'
        } finally {
            Stop-Started $helper
            if ($pending.IsCompleted) { [void]$reader.EndInvoke($pending) } else { $reader.Stop() }
            $reader.Dispose()
        }
    }

    Invoke-Scenario 'S6' '#5' 'A: helper prepared, then the App stops answering (no COMMIT, input left open)' 'The helper gives up by itself about 5 minutes after it started, removing only its own backup' {
        if (!$script:ADirect) { throw 'S3 did not prepare the direct helper context.' }
        $workspace = $script:ADirect.Workspace
        $confirmation = [guid]::NewGuid().ToString()
        $helper = Start-Helper $script:ADirect $confirmation
        try {
            $ready = Read-Ready $helper 90
            Check ($ready -eq 'READY') "The helper prepared the update ($ready)" -Hard
            $limit = [int](390 - ([DateTime]::UtcNow - $helper.StartedAt).TotalSeconds)
            $exit = Wait-Exit $helper $limit
            $seconds = [math]::Round(([DateTime]::UtcNow - $helper.StartedAt).TotalSeconds)
            Note 'helperSeconds' $seconds
            Check ($null -ne $exit) "The helper finished on its own within 390 s of starting ($seconds s)"
            Check ($exit -eq 1) "The abandoned helper returned failure (exit $exit)"
        } finally { Stop-Started $helper }
        Note 'lastResult' (Get-LastResult $workspace)
        Check (![IO.Directory]::Exists((Join-Path $workspace.Updates ('previous-' + $confirmation)))) 'The abandoned update removed its own backup'
        Check (Test-WorkspaceKept $workspace) "A's earlier backup is unchanged"
        Check ((Get-Hash (Join-Path $workspace.Target 'NativeCage.exe')) -eq $workspace.OriginalHash) "A's installed program did not change"
    }

    Invoke-Scenario 'R1' '#5' "Stress: A and B cancel their own updates at the same time, then A meets a backup name collision" "Every round: each removes only its own backup; earlier backups and B's state unchanged" {
        if (!$script:ADirect) { throw 'S3 did not prepare the direct helper context.' }
        $seed = [Security.Cryptography.RandomNumberGenerator]::GetInt32([int]::MaxValue)
        $random = [Random]::new($seed)
        Note 'seed' $seed
        $bContext = New-DirectContext $script:B.Stress
        $rounds = @()
        for ($round = 1; $round -le $StressRounds; $round++) {
            $record = [ordered]@{ round = $round; aConfirmation = [guid]::NewGuid().ToString(); bConfirmation = [guid]::NewGuid().ToString(); order = '' }
            $helpers = @{
                A = Start-Helper $script:ADirect $record.aConfirmation
                B = Start-Helper $bContext $record.bConfirmation
            }
            try {
                foreach ($label in @('A', 'B')) { $record["ready$label"] = Read-Ready $helpers[$label] 90 }
                $order = if ($random.Next(2) -eq 0) { @('A', 'B') } else { @('B', 'A') }
                $record.order = $order -join ''
                foreach ($label in $order) { $helpers[$label].Process.StandardInput.Close(); Start-Sleep -Milliseconds $random.Next(0, 400) }
                foreach ($label in @('A', 'B')) { $record["exit$label"] = Wait-Exit $helpers[$label] 120 }
            } finally { foreach ($entry in $helpers.Values) { Stop-Started $entry } }
            $record.aOwnBackupRemoved = ![IO.Directory]::Exists((Join-Path $script:ADirect.Workspace.Updates ('previous-' + $record.aConfirmation)))
            $record.bOwnBackupRemoved = ![IO.Directory]::Exists((Join-Path $script:B.Stress.Updates ('previous-' + $record.bConfirmation)))
            $collision = Start-Helper $script:ADirect $script:ADirect.Workspace.KeptGuid
            try {
                $read = Read-Until $collision 120
                $record.collisionReady = $read.Lines -contains 'READY'
                $record.collisionExit = Wait-Exit $collision 30
            } finally { Stop-Started $collision }
            $record.aEarlierBackupKept = Test-WorkspaceKept $script:ADirect.Workspace
            $record.bEarlierBackupKept = (Test-WorkspaceKept $script:B.Stress) -and (Test-WorkspaceKept $script:B.Main)
            $record.aInstallUnchanged = (Get-Hash (Join-Path $script:ADirect.Workspace.Target 'NativeCage.exe')) -eq $script:ADirect.Workspace.OriginalHash
            $record.bInstallUnchanged = (Get-Hash (Join-Path $script:B.Stress.Target 'NativeCage.exe')) -eq $script:B.Stress.OriginalHash
            $record.ok = $record.readyA -eq 'READY' -and $record.readyB -eq 'READY' -and $record.exitA -eq 1 -and $record.exitB -eq 1 -and
                $record.aOwnBackupRemoved -and $record.bOwnBackupRemoved -and !$record.collisionReady -and $record.collisionExit -eq 1 -and
                $record.aEarlierBackupKept -and $record.bEarlierBackupKept -and $record.aInstallUnchanged -and $record.bInstallUnchanged
            if (!$record.aEarlierBackupKept) { [void](Restore-WorkspaceKept $script:ADirect.Workspace) }
            $rounds += $record
            Log ("  round {0}: {1}" -f $round, $(if ($record.ok) { 'ok' } else { 'FAILED ' + ($record | ConvertTo-Json -Compress) }))
        }
        Note 'rounds' $rounds
        Release-Workspace $script:B.Stress
        [void]$bContext.Parent.Process.WaitForExit(15000)
        Stop-Started $bContext.Parent
        $failed = @($rounds | Where-Object { !$_.ok })
        Check ($failed.Count -eq 0) "All $StressRounds stress rounds kept every earlier backup and removed only their own ($($failed.Count) failed)"
        Check (@($rounds | Where-Object { !$_.aEarlierBackupKept }).Count -eq 0) "A's earlier backup survived every collision"
    }

    # The direct-helper parent of A is no longer needed; later scenarios count
    # A's processes, so it ends here.
    if ($script:ADirect) {
        Release-Workspace $script:ADirect.Workspace
        [void]$script:ADirect.Parent.Process.WaitForExit(15000)
        Stop-Started $script:ADirect.Parent
    }

    Invoke-Scenario 'X3' '#5' "A holds the shared installation lock (an installer in progress) while B installs into a new folder of B's" "B's installer stops without changing anything of B's; recorded as an observation" {
        $agentA = Join-Path $userA.Area 'agent'
        [IO.Directory]::CreateDirectory($agentA) | Out-Null
        Set-OwnerTree $agentA $userA
        $releaseA = Join-Path $agentA 'release.flag'
        $holder = Start-AsUser $userA $windowsPowerShell @('-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', $agentScript, '-Mode', 'mutex', '-Directory', $agentA, '-Release', $releaseA) -Label 'A installation lock' -WorkingDirectory $agentA
        try {
            $lock = Wait-Json (Join-Path $agentA 'mutex.json') 120
            Note 'aCreatedLock' $lock.created
            $workspace = New-Workspace $userB 'x3' 'success'
            $diagnostic = Join-Path $workspace.Profile 'blocked-installer.json'
            $result = Invoke-AsUser $userB $script:Old.setup -RawArguments ('/S /DESKTOPSHORTCUT=0 /STARTMENUSHORTCUT=0 /DIAGNOSTICS="' + $diagnostic + '" /D=' + $workspace.Target) `
                -Environment $workspace.Environment -TimeoutSeconds 300 -Label 'B installer while A holds the lock' -WorkingDirectory $workspace.Base
            Note 'bInstallerExit' $result.ExitCode
            Note 'bInstallerDiagnostic' (Read-Json $diagnostic)
            Note 'bTargetCreated' ([IO.Directory]::Exists($workspace.Target))
            Check ($result.ExitCode -ne 0) "B's installer did not install while another account's installer held the lock (exit $($result.ExitCode))"
            Check (![IO.File]::Exists((Join-Path $workspace.Target 'NativeCage.exe'))) "Nothing was installed into B's new folder"
        } finally {
            Write-Text $releaseA '{}'
            [void]$holder.Process.WaitForExit(15000); Stop-Started $holder
        }
    } -IgnoreRegistration

    # --- #14: compiler folders while A's TEMP is outside the ANSI code page ---------------
    $temporaryName = 'temp-' + [char]::ConvertFromUtf32(0x1F600)
    $script:A14 = $null
    $watcher = $null
    try {
        $watcher = [Hvr3TempWatcher]::new($systemTemp, $script:B.Probe)
        $script:Environment.compilerFoldersBefore = $watcher.PreexistingCount
        Invoke-Scenario 'T1' '#14' 'A installs with a TEMP outside the ANSI code page; B tries to write into the compiler folder' 'Private folder owned by A, B denied, nothing left' {
            $temporary = Join-Path $userA.Area ('t14\' + $temporaryName)
            [IO.Directory]::CreateDirectory($temporary) | Out-Null
            $script:A14 = New-Workspace $userA 't14' 'startup-failure' @{ TEMP = $temporary; TMP = $temporary }
            Set-OwnerTree $temporary $userA
            $already = @($watcher.Snapshot() | ForEach-Object { $_.Split('|')[0] })
            Install-Old $script:A14
            Assert-CompilerFolders (Measure-CompilerFolders $watcher $already $userA.Sid)
        }
        Invoke-Scenario 'T2' '#14' 'A: startup-failure rollback with the same TEMP; B probes every compiler folder' 'Rolled back; every compiler folder private to A; B denied; nothing left' {
            if (!$script:A14 -or !$script:A14.OriginalHash) { throw 'T1 did not install the workspace.' }
            $already = @($watcher.Snapshot() | ForEach-Object { $_.Split('|')[0] })
            Invoke-AppUpdate $script:A14 'startup-failure'
            Assert-CompilerFolders (Measure-CompilerFolders $watcher $already $userA.Sid)
        }
    } finally { if ($watcher) { $watcher.Dispose() } }
    }

    Invoke-Scenario 'Z1' '#5 #14' "Whole run: B's window, App and task never stopped" 'Window shown throughout; task beats contiguous; App alive' {
        $task = Read-Heartbeat (Join-Path $script:B.Agent 'task-heartbeat.log')
        $window = Read-Heartbeat (Join-Path $script:B.Agent 'window-heartbeat.log') -Window
        Note 'task' $task; Note 'window' $window
        Check ($task.contiguous -and $task.maxGapMs -lt 10000) "B's task counted without a gap over the whole run (max gap $($task.maxGapMs) ms, $($task.count) beats)"
        Check ($window.contiguous -and $window.notVisible -eq 0 -and $window.maxGapMs -lt 10000) "B's window stayed shown over the whole run (max gap $($window.maxGapMs) ms, $($window.count) beats)"
    }
    $exitCode = if (@($script:Scenarios | Where-Object { $_.status -ne 'pass' }).Count -eq 0) { 0 } else { 1 }
} catch {
    Log "Run stopped: $($_.Exception.Message)"
    $script:RunError = $_.Exception.Message
    $exitCode = 1
} finally {
    # --- Cleanup: only what this run created ---------------------------------------
    Write-Host 'Cleaning up this run''s accounts, processes, folders and trust.'
    $cleanup.errors = [Collections.Generic.List[string]]::new()
    [void](Save-Report 'before cleanup')
    # Each step runs on its own: one failing step is recorded and the others still run.
    function Invoke-CleanupStep([string]$Name, [scriptblock]$Body) {
        try { & $Body }
        catch { $cleanup.errors.Add("${Name}: $($_.Exception.Message)"); Log "  Cleanup step '$Name' failed: $($_.Exception.Message)" }
    }
    Invoke-CleanupStep 'release B' { if ($script:B -and $script:B.Release) { Write-Text $script:B.Release '{}' } }
    foreach ($label in @('A', 'B')) {
        Invoke-CleanupStep "release $label's Apps" {
            $user = $script:Users[$label]
            if ($user -and $user.Area -and [IO.Directory]::Exists($user.Area)) {
                foreach ($area in [IO.Directory]::GetDirectories($user.Area)) {
                    $profileFolder = Join-Path $area 'profile'
                    if ([IO.Directory]::Exists($profileFolder)) { Write-Text (Join-Path $profileFolder 'release.json') '{}' }
                }
            }
        }
    }
    Invoke-CleanupStep 'stop started processes' {
        $deadline = [DateTime]::UtcNow.AddSeconds(20)
        while (@($script:Started | Where-Object { !$_.Process.HasExited }).Count -and [DateTime]::UtcNow -lt $deadline) { Start-Sleep -Milliseconds 250 }
        $cleanup.stillRunningAfterRelease = @($script:Started | Where-Object { !$_.Process.HasExited } | ForEach-Object { "$($_.User):$($_.Label)" })
        foreach ($entry in $script:Started) {
            try { Stop-Started $entry } catch { $cleanup.errors.Add("stop $($entry.User):$($entry.Label): $($_.Exception.Message)") }
        }
    }
    $sids = @($script:Users.Values | ForEach-Object { $_.Sid } | Where-Object { $_ })
    Invoke-CleanupStep 'stop processes owned by the test accounts' {
        if ($sids.Count) {
            $owned = Get-OwnedProcesses $sids
            $cleanup.terminatedByOwner = @($owned | ForEach-Object { $_.Name })
            foreach ($process in $owned) {
                try { [void](Invoke-CimMethod -InputObject $process.Instance -MethodName Terminate) }
                catch { $cleanup.errors.Add("terminate $($process.Name): $($_.Exception.Message)") }
            }
            Start-Sleep -Seconds 2
        }
    }
    # Each check sets its value only when it ran, so a failed check reads as unconfirmed, never as clean.
    $cleanup.processesLeft = @('unconfirmed')
    Invoke-CleanupStep 'check processes left' {
        # Assigned from a variable so an empty result stays an empty list and is not read as missing.
        $found = if ($sids.Count) { @((Get-OwnedProcesses $sids) | ForEach-Object { $_.Name }) } else { @() }
        $cleanup.processesLeft = @($found)
    }
    $cleanup.certificateLeft = @('unconfirmed')
    Invoke-CleanupStep 'remove the temporary signer' {
        if ($certificate) {
            foreach ($storeName in @('Root', 'TrustedPublisher')) { Remove-Item "Cert:\LocalMachine\$storeName\$($certificate.Thumbprint)" -Force -ErrorAction SilentlyContinue }
            Remove-Item "Cert:\CurrentUser\My\$($certificate.Thumbprint)" -DeleteKey -Force -ErrorAction SilentlyContinue
            $left = @('Root', 'TrustedPublisher' | Where-Object { Test-Path "Cert:\LocalMachine\$_\$($certificate.Thumbprint)" })
            if (Test-Path "Cert:\CurrentUser\My\$($certificate.Thumbprint)") { $left += 'My' }
            $cleanup.certificateLeft = $left
        } else { $cleanup.certificateLeft = @() }
    }
    $cleanup.compilerFoldersLeft = @()
    foreach ($name in @($script:SeenCompilerFolders)) {
        $path = Join-Path $systemTemp $name
        Invoke-CleanupStep "remove compiler folder $name" {
            if ([IO.Directory]::Exists($path)) {
                try { [IO.Directory]::Delete($path, $true) } catch { $cleanup.errors.Add("remove ${name}: $($_.Exception.Message)") }
                if ([IO.Directory]::Exists($path)) { $cleanup.compilerFoldersLeft += $name }
            }
        }
    }
    # Every account ends as removed (this run removed it), already-gone (gone before this
    # step), left (still there) or unconfirmed (the check itself failed).
    $cleanup.profilesLeft = @(); $cleanup.accountsLeft = @(); $cleanup.accountStates = [ordered]@{}
    foreach ($user in @($script:Users.Values)) {
        $label = $user.Label
        Invoke-CleanupStep "remove $label's profile" {
            $profileDeadline = [DateTime]::UtcNow.AddSeconds(60)
            while ($true) {
                $profileRecord = Get-CimInstance Win32_UserProfile -Filter "SID='$($user.Sid)'"
                if (!$profileRecord) { break }
                if (!$profileRecord.Loaded) {
                    try { Remove-CimInstance -InputObject $profileRecord } catch { $cleanup.errors.Add("remove $label's profile: $($_.Exception.Message)") }
                }
                if ([DateTime]::UtcNow -ge $profileDeadline) { break }
                Start-Sleep -Seconds 2
            }
        }
        try { if (Get-CimInstance Win32_UserProfile -Filter "SID='$($user.Sid)'") { $cleanup.profilesLeft += $label } }
        catch { $cleanup.profilesLeft += "$label (unconfirmed: $($_.Exception.Message))" }
        $cleanup.accountStates[$label] = 'not-removed'
        Invoke-CleanupStep "remove account $label" {
            $current = $null
            try { $current = [Security.Principal.NTAccount]::new($env:COMPUTERNAME, $user.Name).Translate([Security.Principal.SecurityIdentifier]).Value }
            catch [Security.Principal.IdentityNotMappedException] { $current = $null }
            if ($current -eq $user.Sid) {
                $computer = [DirectoryServices.DirectoryEntry]::new("WinNT://$env:COMPUTERNAME,computer")
                $computer.Children.Remove($computer.Children.Find($user.Name, 'user'))
                $cleanup.accountStates[$label] = 'removed'
            } elseif ($current) {
                # The name now belongs to an account this run did not create: leave it alone.
                throw "the name now maps to another account ($current); not touched"
            }
        }
        $removed = $cleanup.accountStates[$label] -eq 'removed'
        $state = $null
        try {
            $state = if ([DirectoryServices.DirectoryEntry]::Exists("WinNT://$env:COMPUTERNAME/$($user.Name),user")) { 'left' } elseif ($removed) { 'removed' } else { 'already-gone' }
        } catch {
            # Exists throws NERR_UserNotFound (0x800708AD) once the account is gone; any other error is unconfirmed.
            $inner = if ($_.Exception.InnerException) { $_.Exception.InnerException } else { $_.Exception }
            $state = if ($inner.HResult -eq -2147022675) { if ($removed) { 'removed' } else { 'already-gone' } } else { "unconfirmed: $($inner.Message)" }
        }
        $cleanup.accountStates[$label] = $state
        if ($state -notin @('removed', 'already-gone')) { $cleanup.accountsLeft += "${label}: $state" }
    }
    Invoke-CleanupStep 'restore the secondary logon service' {
        if ($cleanup.seclogonChanged) {
            Set-Service seclogon -StartupType Disabled
            $cleanup.seclogonRestored = ((Get-Service seclogon).StartType -eq 'Disabled')
            if (!$cleanup.seclogonRestored) { throw 'its start type is not Disabled again' }
        }
    }
    $cleanup.testRootLeft = $true
    Invoke-CleanupStep 'remove the test root' {
        if ([IO.Directory]::Exists($script:Root)) {
            & cmd.exe /d /c "rmdir /s /q `"$($script:Root)`"" 2>&1 | Out-Null
            if ([IO.Directory]::Exists($script:Root)) {
                # Folders the deleted accounts made private: take them back first.
                & takeown.exe /f $script:Root /r /d y 2>&1 | Out-Null
                & icacls.exe $script:Root /grant '*S-1-5-32-544:(OI)(CI)F' /t /c /q 2>&1 | Out-Null
                & cmd.exe /d /c "rmdir /s /q `"$($script:Root)`"" 2>&1 | Out-Null
            }
        }
        $cleanup.testRootLeft = [IO.Directory]::Exists($script:Root)
    }
    $leftCount = { param($Value) if ($null -eq $Value) { 0 } else { @($Value | Where-Object { $null -ne $_ }).Count } }
    $cleanupClean = !$cleanup.testRootLeft -and (& $leftCount $cleanup.profilesLeft) -eq 0 -and (& $leftCount $cleanup.accountsLeft) -eq 0 -and
        (& $leftCount $cleanup.processesLeft) -eq 0 -and (& $leftCount $cleanup.compilerFoldersLeft) -eq 0 -and (& $leftCount $cleanup.certificateLeft) -eq 0 -and
        $cleanup.errors.Count -eq 0
    $cleanup.clean = $cleanupClean
    if (!$cleanupClean) { $exitCode = 1 }

    # --- Report ---------------------------------------------------------------------------
    if (!(Save-Report 'final')) { $exitCode = 1 }
    if ($script:ReportErrors.Count) { $exitCode = 1 }
    $lines = [Collections.Generic.List[string]]::new()
    $lines.Add("## R3 #5/#14 two-account test: $($script:Environment.os)")
    $lines.Add('')
    $lines.Add("Business commit: ``$($env:HVR3_BASE_COMMIT)``  Test commit: ``$($env:GITHUB_SHA)``")
    $lines.Add('')
    if ($script:Major.Count) { $lines.Add("**Major problem:** $($script:Major -join '; ')"); $lines.Add('') }
    if ($script:RunError) { $lines.Add("**Run stopped:** $($script:RunError)"); $lines.Add('') }
    $lines.Add('| Scenario | Issue | Result | Seconds | Failed checks |')
    $lines.Add('|---|---|---|---|---|')
    foreach ($scenario in $script:Scenarios) {
        $failedChecks = @($scenario.checks | Where-Object { !$_.ok } | ForEach-Object { $_.text })
        if ($scenario.error) { $failedChecks += "error: $($scenario.error)" }
        $lines.Add("| $($scenario.id) $($scenario.title) | $($scenario.issue) | $($scenario.status) | $($scenario.seconds) | $(($failedChecks -join '<br>').Replace('|', '/')) |")
    }
    $lines.Add('')
    $totals = @($script:Scenarios | Group-Object { $_.status } | Sort-Object Name | ForEach-Object { "$($_.Name) $($_.Count)" }) -join ', '
    $lines.Add("Totals: $totals (of $($script:Scenarios.Count) scenarios).")
    $lines.Add('')
    $lines.Add("Cleanup clean: $($cleanup.clean). Accounts: $((@($cleanup.accountStates.GetEnumerator()) | ForEach-Object { "$($_.Key)=$($_.Value)" }) -join ', '). Cleanup errors: $(@($cleanup.errors).Count). Report save errors: $($script:ReportErrors.Count).")
    $lines.Add('')
    $lines.Add('Windows Server cloud runner, temporary standard accounts. Windows 11 real device: not tested.')
    $summary = Protect-Text ($lines -join "`n")
    if ($env:GITHUB_STEP_SUMMARY) { Add-Content -LiteralPath $env:GITHUB_STEP_SUMMARY -Value $summary }
    Write-Host $summary
    Write-Host "Report: $(Protect-Text $script:ReportPath)"
}
exit $exitCode
