#requires -Version 7.0
# Runs real updater/helper/NSIS transactions on an elevated disposable runner.
# Release transport and workbench acknowledgement use headless local fixtures.
# WebView2 must already be installed by the owning CI job.
[CmdletBinding()]
param([switch]$DisposableMachine)
$ErrorActionPreference = 'Stop'
if (!$IsWindows) { throw 'Complete updater transactions require Windows.' }
if ($env:GITHUB_ACTIONS -ne 'true' -and !$DisposableMachine) { throw 'Use -DisposableMachine only on an isolated Windows test machine.' }
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
try { $administrator = [Security.Principal.WindowsPrincipal]::new($identity).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator) }
finally { $identity.Dispose() }
if (!$administrator) { throw 'Use an elevated disposable Windows runner for temporary test certificate trust.' }
$repository = Split-Path $PSScriptRoot -Parent
. (Join-Path $PSScriptRoot 'windows-install-fixture.ps1')
$registration = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\NativeCage'
if (Test-Path $registration) { throw 'Use a test account without an installed Cage application.' }
$root = Join-Path ([IO.Path]::GetTempPath()) ('cage-update-flow-' + [guid]::NewGuid().ToString('N'))
$reportBase = if ($env:RUNNER_TEMP) { $env:RUNNER_TEMP } else { [IO.Path]::GetTempPath() }
$reportPath = Join-Path $reportBase ('cage-smoke-update-' + [guid]::NewGuid().ToString('N') + '.json')
$certificate = $null
$passed = $false
$results = @()
function Check([bool]$Value, [string]$Message) { if (!$Value) { throw $Message } }
function Write-Text([string]$Path, [string]$Value) {
    [IO.Directory]::CreateDirectory((Split-Path $Path -Parent)) | Out-Null
    [IO.File]::WriteAllText($Path, $Value)
}
function Wait-File([string]$Path) {
    $deadline = [DateTime]::UtcNow.AddMinutes(3)
    while ($true) {
        if ((Split-Path $Path -Leaf) -ne 'parent-failed.json' -and (Test-Path -LiteralPath (Join-Path $profile 'parent-failed.json'))) {
            $failure = Get-Content -LiteralPath (Join-Path $profile 'parent-failed.json') -Raw | ConvertFrom-Json
            throw "Native updater rejected the fixture: $($failure.message)"
        }
        if (Test-Path -LiteralPath $Path) {
            try {
                $value = Get-Content -LiteralPath $Path -Raw | ConvertFrom-Json
                if ($null -ne $value) { return $value }
            } catch [IO.IOException] { } catch [ArgumentException] { }
        }
        if ([DateTime]::UtcNow -ge $deadline) { throw "Update transaction timed out waiting for $Path" }
        Start-Sleep -Milliseconds 100
    }
}
function Run-Tool([string]$File, [string[]]$Arguments) {
    & $File @Arguments | Out-Host
    if ($LASTEXITCODE -ne 0) { throw "$File failed with exit $LASTEXITCODE" }
}
function Sign([string]$Path) {
    $signature = Set-AuthenticodeSignature -LiteralPath $Path -Certificate $certificate -HashAlgorithm SHA256
    Check ($signature.Status -eq 'Valid') "Fixture signature was not trusted: $Path ($($signature.Status))"
}
function Start-Fixture([string]$Executable, [string]$Profile, [string[]]$Arguments) {
    $start = [Diagnostics.ProcessStartInfo]::new($Executable)
    $start.UseShellExecute = $false
    $start.WorkingDirectory = $root
    # Test relative-to-absolute profile inheritance through the real launcher.
    $start.Environment['NATIVECAGE_CONFIG'] = [IO.Path]::GetRelativePath($root, (Join-Path $Profile 'config.json'))
    foreach ($argument in $Arguments) { $start.ArgumentList.Add($argument) }
    return [Diagnostics.Process]::Start($start)
}
function Assert-Version([string]$Target, [string]$Expected) {
    $entry = Get-ItemProperty -LiteralPath $registration
    $program = [Diagnostics.FileVersionInfo]::GetVersionInfo((Join-Path $Target 'NativeCage.exe'))
    Check ($entry.InstallLocation -eq $Target) 'Current-user registration points at a different installation.'
    Check ($program.ProductVersion -eq $Expected -and $entry.DisplayVersion -eq $Expected) "Expected $Expected, found program $($program.ProductVersion) and registration $($entry.DisplayVersion)."
}
function Run-Installer([string]$Installer, [string]$Target, [string]$Diagnostic, [int]$ExpectedExitCode = 0) {
    $start = [Diagnostics.ProcessStartInfo]::new($Installer)
    $start.UseShellExecute = $false
    $start.WorkingDirectory = $root
    $start.Arguments = '/S /DESKTOPSHORTCUT=0 /STARTMENUSHORTCUT=0 /DIAGNOSTICS="' + $Diagnostic + '" /D=' + $Target
    $process = [Diagnostics.Process]::Start($start)
    try {
        Check ($process.WaitForExit(180000)) 'The fixture installer timed out.'
        Check ($process.ExitCode -eq $ExpectedExitCode) "The fixture installer exited $($process.ExitCode), expected $ExpectedExitCode."
    } finally { $process.Dispose() }
}
function Read-InstallerDiagnostic([string]$Path) {
    try {
        $file = Get-Item -LiteralPath $Path -ErrorAction SilentlyContinue
        if ($file -and !$file.PSIsContainer -and $file.Length -le 8192) {
            return Get-Content -LiteralPath $Path -Raw | ConvertFrom-Json
        }
    } catch {
        Write-Warning "Could not read installer diagnostic: $(Split-Path $Path -Leaf)"
    }
}
function Build-Package([string]$Version) {
    $directory = Join-Path $root $Version
    $app = Join-Path $directory 'app'
    Run-Tool 'dotnet' @('publish', (Join-Path $repository 'desktop/windows.update-tests/UpdateFlow.csproj'), '-c', 'Release', '-r', 'win-x64',
        '--self-contained', 'true', '-p:PublishSingleFile=true', '-p:IncludeNativeLibrariesForSelfExtract=true',
        "-p:Version=$Version", "-p:InformationalVersion=$Version", '-o', $app)
    Sign (Join-Path $app 'NativeCage.exe')
    [IO.Directory]::CreateDirectory((Join-Path $app 'resources')) | Out-Null
    Copy-Item -LiteralPath (Join-Path $app 'NativeCage.exe') -Destination (Join-Path $app 'resources/ncage.exe')
    Write-Text (Join-Path $app 'NativeCage.install-id') 'io.github.rumpelpalmour757.nativecage'
    Write-Text (Join-Path $app 'version.txt') $Version
    Write-Text (Join-Path $app 'LICENSE.txt') 'Isolated updater transaction fixture; not a Cage distribution.'
    $files = @(Get-ChildItem -LiteralPath $app -File -Recurse | ForEach-Object {
        @{path = [IO.Path]::GetRelativePath($app, $_.FullName).Replace('\','/'); sha256 = (Get-FileHash -LiteralPath $_.FullName -Algorithm SHA256).Hash.ToLowerInvariant()}
    })
    @{version = 1; files = $files} | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath (Join-Path $app 'NativeCage.install-files.json')
    $setup = Join-Path $directory 'setup.exe'
    $compiler = (Get-Command makensis.exe -ErrorAction Stop).Source
    Run-Tool $compiler @('/V2', '/INPUTCHARSET', 'UTF8', "/DAPP_DIR=$app", "/DVERSION=$Version", "/DVERSION_NUMERIC=$Version.0",
        "/DFILE_MANIFEST=$app\NativeCage.install-files.json", "/DOUTPUT_FILE=$setup", (Join-Path $repository 'packaging/windows/Cage.nsi'))
    Sign $setup
    return @{setup = $setup; app = $app}
}

try {
    [IO.Directory]::CreateDirectory($root) | Out-Null
    Write-Host 'Creating a temporary test signing certificate.'
    $certificate = New-SelfSignedCertificate -Type CodeSigningCert -Subject ('CN=Updater transaction ' + [guid]::NewGuid().ToString('N')) -CertStoreLocation Cert:\CurrentUser\My
    $publicCertificate = [Security.Cryptography.X509Certificates.X509Certificate2]::new($certificate.RawData)
    try {
        foreach ($storeName in @('Root','TrustedPublisher')) {
            # CurrentUser Root prompts for interactive confirmation even through
            # X509Store.Add. Only public trust goes into the disposable machine.
            Write-Host "Trusting the temporary signer in LocalMachine/$storeName."
            $store = [Security.Cryptography.X509Certificates.X509Store]::new($storeName, 'LocalMachine')
            try { $store.Open('ReadWrite'); $store.Add($publicCertificate) } finally { $store.Dispose() }
        }
    } finally { $publicCertificate.Dispose() }
    Write-Host 'Building signed old and new fixture packages.'
    $old = Build-Package '0.1.7'
    $new = Build-Package '0.1.8'
    foreach ($mode in @('success','cli-success','cli-active','installer-failure','startup-failure','signature-failure','digest-failure')) {
        $success = $mode -in @('success','cli-success')
        Write-Host "Running Windows update transaction: $mode"
        $scenario = Join-Path $root $mode
        $target = Join-Path $scenario 'installed application'
        $profile = Join-Path $scenario 'selected profile'
        $installer = $new.setup
        if ($mode -eq 'signature-failure') {
            [IO.Directory]::CreateDirectory($scenario) | Out-Null
            $installer = Join-Path $scenario 'tampered-setup.exe'
            $bytes = [IO.File]::ReadAllBytes($new.setup)
            $bytes[1024] = $bytes[1024] -bxor 1
            [IO.File]::WriteAllBytes($installer, $bytes)
        }
        $initialDiagnostic = Join-Path $profile 'initial-installer.json'
        $updateDiagnostic = Join-Path $profile 'update-installer.json'
        $holder = $null; $parent = $null; $helper = $null; $disk = $null
        try {
            Write-Text (Join-Path $profile 'fixture.json') (@{mode = $mode; installer = $installer} | ConvertTo-Json)
            Run-Installer $old.setup $target $initialDiagnostic
            Assert-Version $target '0.1.7'
            Check ((Read-InstallerDiagnostic $initialDiagnostic).status -eq 'success') 'The initial installer did not record success.'
            $originalHash = (Get-FileHash -LiteralPath (Join-Path $target 'NativeCage.exe')).Hash
            $personal = @{
                'account.json' = 'existing-account'; 'favorites.json' = 'existing-favorites';
                'credentials/private.txt' = 'existing-login'; 'config.json' = 'existing-config'
            }
            foreach ($entry in $personal.GetEnumerator()) { Write-Text (Join-Path $profile $entry.Key) $entry.Value }
            if ($mode -eq 'success') {
                # A historical installer removed its stage after a failed rollback
                # finalization. The installed updater must recover before handoff.
                $staleStage = Join-Path $scenario 'cancelled-upgrade'
                # Copying the whole folder would give its new root the elevated
                # runner's default owner. A historical installer created its stage
                # for the current user, so model that root; the helper keeps its
                # strict owner check.
                New-UserInstallFixture $staleStage
                Get-ChildItem -LiteralPath $target -Force | Copy-Item -Destination $staleStage -Recurse -Force
                Check (Test-Path -LiteralPath (Join-Path $staleStage 'NativeCage.install-files.json') -PathType Leaf) 'The stale stage did not copy the manifest into its root.'
                $staleReceipt = $target + '.cage-installation.json'
                $fileHelper = Join-Path $repository 'packaging/windows/installation-files.ps1'
                Run-Tool 'powershell.exe' @('-NoProfile','-ExecutionPolicy','Bypass','-File',$fileHelper,'-Operation','prepare','-Source',$target,'-Target',$staleStage,'-Backup',(Join-Path $scenario 'unused-backup'),'-Receipt',$staleReceipt,'-KeepInPlace','NativeCageData')
                $staleHash = (Get-FileHash -LiteralPath $staleReceipt).Hash
                Remove-Item -LiteralPath $staleStage -Recurse -Force
            }
            Write-Text (Join-Path $target 'my-project/work.txt') 'original project'
            Write-Text (Join-Path $target 'NativeCageData/state/persistent.img') 'existing-disk'
            Write-Text (Join-Path $scenario 'outside-project/file.txt') 'outside-project'
            $linkCommand = 'mklink /J "' + (Join-Path $target 'linked-project') + '" "' + (Join-Path $scenario 'outside-project') + '"'
            & cmd.exe /d /c $linkCommand | Out-Null
            Check ($LASTEXITCODE -eq 0) 'Could not create the isolated project junction.'
            if ($success) {
                # A registered VM can keep its disk open while the update runs.
                # NativeCageData stays in place, so the open disk must not block it (#108).
                $disk = [IO.File]::Open((Join-Path $target 'NativeCageData/state/persistent.img'), 'Open', 'Read', 'Read')
            }
            if ($mode -eq 'installer-failure') {
                $holder = Start-Fixture (Join-Path $old.app 'NativeCage.exe') $profile @('--hold-directory', $target)
                $null = Wait-File (Join-Path $profile 'held.json')
            }
            $parent = if ($mode -in @('cli-success','cli-active')) {
                Start-Fixture (Join-Path $target 'resources/ncage.exe') $profile @('--drive-cli')
            } else { Start-Fixture (Join-Path $target 'NativeCage.exe') $profile @('--start-update') }
            $rejected = $mode -in @('signature-failure','digest-failure','cli-active')
            if ($mode -eq 'cli-active') {
                $failure = Wait-File (Join-Path $profile 'parent-failed.json')
                Check ($failure.phase -eq 'failed' -and $failure.message -like '*cage stop*') 'The terminal did not report the active-work prerequisite.'
                Check ($parent.WaitForExit(30000) -and $parent.ExitCode -eq 1) 'The terminal did not finish after the active-work refusal.'
                $probe = Get-Content (Join-Path $profile 'handoff-0.1.7.json') -Raw | ConvertFrom-Json
                Check (!$probe.stop -and !(Test-Path -LiteralPath $updateDiagnostic)) 'The terminal stopped work or launched the installer after refusal.'
            } elseif ($rejected) {
                $failure = Wait-File (Join-Path $profile 'parent-failed.json')
                Check ($failure.phase -eq 'failed') 'An invalid update did not report failure.'
                Check ($parent.WaitForExit(30000) -and $parent.ExitCode -eq 1) 'The fixture did not finish after rejecting an invalid update.'
                Check (!(Test-Path -LiteralPath (Join-Path $profile 'helper.json'))) 'An invalid update started the installer helper.'
                Check (!(Test-Path -LiteralPath (Join-Path $profile 'handoff-0.1.7.json'))) 'An invalid update stopped the original environment.'
            } else {
                $helperInfo = Wait-File (Join-Path $profile 'helper.json')
                Check ($helperInfo.directory.TrimEnd('\') -eq (Join-Path $profile 'updates').TrimEnd('\')) 'The real AppUpdater launched its helper inside the installation directory.'
                try {
                    $helper = [Diagnostics.Process]::GetProcessById($helperInfo.pid)
                    # Pin the live process handle before it exits. PID lookup
                    # alone cannot retain the exit code after Windows reaps it.
                    $null = $helper.SafeHandle
                } catch [ArgumentException] { $helper = $null }
                Check ($parent.WaitForExit(180000)) 'The parent did not hand off installation.'
                Check ($parent.ExitCode -eq 0) 'The real AppUpdater failed before committing the installation.'
                $finished = Wait-File (Join-Path $profile 'helper-finished.json')
                if ($helper) { Check ($helper.WaitForExit(180000)) 'The updater helper did not exit.' }
                $result = Wait-File (Join-Path $profile 'updates/last-result.json')
                Check ([bool]$result.success -eq $success) "Unexpected installation result: $($result.message)"
                $expectedInstallerStatus = if ($mode -eq 'installer-failure') { 'failed' } else { 'success' }
                Check ((Read-InstallerDiagnostic $updateDiagnostic).status -eq $expectedInstallerStatus) "The update installer did not record $expectedInstallerStatus."
                Check ($finished.exit -eq $(if ($success) { 0 } else { 1 })) 'The helper result and transaction return value disagreed.'
                if ($helper) { Check ($helper.ExitCode -eq $finished.exit) "The helper process exit ($($helper.ExitCode)) disagreed with the transaction result ($($finished.exit))." }
            }
            if ($success) {
                if ($mode -eq 'success') {
                    $archived = @(Get-ChildItem -LiteralPath $scenario -Filter 'installed application.cage-installation.json.*.bak')
                    Check ($archived.Count -eq 1 -and (Get-FileHash -LiteralPath $archived[0].FullName).Hash -eq $staleHash) 'Automatic update failed to archive the original stranded receipt.'
                }
                $null = Wait-File (Join-Path $profile 'active.json')
                if ($mode -eq 'cli-success') {
                    $handoff = Wait-File (Join-Path $profile 'cli-handoff.json')
                    Check ($handoff.confirmed -and $handoff.waited) 'The installer ran before the confirmed terminal caller released its installed executable.'
                }
                Check ([Diagnostics.FileVersionInfo]::GetVersionInfo((Join-Path $target 'NativeCage.exe')).ProductVersion -eq '0.1.8') 'The update did not install the requested version.'
            } elseif (!$rejected) {
                $reopened = Wait-File (Join-Path $profile 'reopened.json')
                Check ($reopened.version -eq '0.1.7' -and $reopened.profile -eq $profile) 'The original application did not reopen with its original profile.'
            }
            if (!$success) {
                Check ((Get-FileHash -LiteralPath (Join-Path $target 'NativeCage.exe')).Hash -eq $originalHash) 'The failed update did not retain the original program bytes.'
            }
            Assert-Version $target $(if ($success) { '0.1.8' } else { '0.1.7' })
            if ($mode -eq 'startup-failure') {
                # C7 then C8, without reinstalling in between. The restored App
                # is still open. A refused update must keep the old registration.
                Run-Installer $new.setup $target (Join-Path $profile 'refused-after-rollback.json') 2
                Assert-Version $target '0.1.7'
                Check ((Get-FileHash -LiteralPath (Join-Path $target 'NativeCage.exe')).Hash -eq $originalHash) 'A refused update changed the restored program.'
            }
            $project = if ($mode -eq 'startup-failure') { 'saved by new version' } else { 'original project' }
            Check ((Get-Content -LiteralPath (Join-Path $target 'my-project/work.txt') -Raw) -eq $project) 'Update or rollback lost the latest project contents.'
            Check ((Get-Content -LiteralPath (Join-Path $target 'NativeCageData/state/persistent.img') -Raw) -eq 'existing-disk') 'Persistent data in the installation directory changed.'
            Check ((Get-Item -LiteralPath (Join-Path $target 'linked-project')).LinkType -eq 'Junction') 'Update or rollback replaced the project junction.'
            Check ((Get-Content -LiteralPath (Join-Path $target 'linked-project/file.txt') -Raw) -eq 'outside-project') 'The project junction target changed.'
            foreach ($entry in $personal.GetEnumerator()) { Check ((Get-Content -LiteralPath (Join-Path $profile $entry.Key) -Raw) -eq $entry.Value) "Personal data changed: $($entry.Key)" }
            Check (!(Test-Path -LiteralPath ($target + '.cage-installation.json'))) 'A completed failure left a blocking recovery receipt.'
            Check (@(Get-ChildItem -LiteralPath (Join-Path $profile 'updates') -Directory -Filter 'previous-*').Count -eq 0) 'A finished transaction retained an unnecessary program backup.'
            if ($mode -eq 'installer-failure') {
                Check (!(Test-Path -LiteralPath (Join-Path $profile 'handoff-0.1.8.json'))) 'An untouched original was treated as an installed candidate.'
                Check (@(Get-ChildItem -LiteralPath $scenario -Directory -Filter '*.restore-*').Count -eq 0) 'Installer rejection created an unnecessary rollback tree.'
            }
            if ($mode -eq 'startup-failure') {
                $rollback = Wait-File (Join-Path $profile 'handoff-0.1.7.json')
                $backupPrefix = Join-Path $profile 'updates/previous-'
                Check ($rollback.stop -and $rollback.executable.StartsWith($backupPrefix, [StringComparison]::OrdinalIgnoreCase)) 'Rollback did not stop the environment through the backed-up original backend.'
                Check (!(Test-Path -LiteralPath (Join-Path $profile 'handoff-0.1.8.json'))) 'Rollback executed the failed candidate backend.'
            }
            $results += @{scenario = $mode; passed = $true; signatureVerification = $true; personalDataPreserved = $true}
            Write-Host "PASS: complete Windows update transaction ($mode)."
        } catch {
            $diagnostics = @{
                initialInstaller = Read-InstallerDiagnostic $initialDiagnostic
                initialFileHelper = Read-InstallerDiagnostic "$initialDiagnostic.helper.json"
                updateInstaller = Read-InstallerDiagnostic $updateDiagnostic
                updateFileHelper = Read-InstallerDiagnostic "$updateDiagnostic.helper.json"
            }
            $results += @{scenario = $mode; passed = $false; error = $_.Exception.Message; diagnostics = $diagnostics}
            Write-Host "Windows installer diagnostics ($mode): $($diagnostics | ConvertTo-Json -Depth 6 -Compress)"
            throw
        } finally {
            if ($disk) { $disk.Dispose() }
            Write-Text (Join-Path $profile 'release.json') '{}'
            foreach ($owned in @($parent, $helper, $holder)) {
                if (!$owned) { continue }
                try { if (!$owned.WaitForExit(10000)) { $owned.Kill($true); $owned.WaitForExit() } } finally { $owned.Dispose() }
            }
            foreach ($name in @('candidate','reopened')) {
                $record = Join-Path $profile ($name + '.json')
                if (!(Test-Path -LiteralPath $record)) { continue }
                $pidValue = (Get-Content -LiteralPath $record -Raw | ConvertFrom-Json).pid
                $owned = Get-Process -Id $pidValue -ErrorAction SilentlyContinue
                if ($owned) {
                    try {
                        if ($owned.MainModule.FileName -eq (Join-Path $target 'NativeCage.exe') -and !$owned.WaitForExit(10000)) { $owned.Kill(); $owned.WaitForExit() }
                    } finally { $owned.Dispose() }
                }
            }
            if (Test-Path $registration) {
                Check ((Get-ItemProperty $registration).InstallLocation -eq $target) 'Fixture registration changed owner; retained for inspection.'
                Remove-Item -LiteralPath $registration -Recurse
            }
        }
    }
    # A plan names its backup folder after its confirmation. A folder already
    # under that name (a backup an unfinished recovery kept, or a replayed plan)
    # must keep every byte; a transaction that never commits removes only the
    # backup it made itself. The helper runs directly with a fixed plan.
    Write-Host 'Running Windows update transaction: backup-collision'
    $scenario = Join-Path $root 'backup-collision'
    $target = Join-Path $scenario 'installed application'
    $profile = Join-Path $scenario 'selected profile'
    $hold = Join-Path $scenario 'parent hold'
    $parent = $null
    try {
        Write-Text (Join-Path $profile 'fixture.json') (@{mode = 'backup-collision'; installer = $new.setup} | ConvertTo-Json)
        Run-Installer $old.setup $target (Join-Path $profile 'initial-installer.json')
        $originalHash = (Get-FileHash -LiteralPath (Join-Path $target 'NativeCage.exe')).Hash
        $updates = Join-Path $profile 'updates'
        $download = Join-Path $updates ('download-' + [guid]::NewGuid().ToString())
        [IO.Directory]::CreateDirectory($download) | Out-Null
        $archive = Join-Path $download 'NativeCage-setup.exe'
        Copy-Item -LiteralPath $new.setup -Destination $archive
        $digest = (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash.ToLowerInvariant()
        $publisher = [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($certificate.PublicKey.ExportSubjectPublicKeyInfo()))
        $helperPath = Join-Path $updates ('helper-' + [guid]::NewGuid().ToString() + '.exe')
        Copy-Item -LiteralPath (Join-Path $target 'NativeCage.exe') -Destination $helperPath
        # The plan's parent must be a live process of the installed launcher.
        Write-Text (Join-Path $hold 'NativeCage.install-id') 'parent'
        $parent = Start-Fixture (Join-Path $target 'NativeCage.exe') $profile @('--hold-directory', $hold)
        $null = Wait-File (Join-Path $profile 'held.json')
        $parentTicks = $parent.StartTime.ToUniversalTime().Ticks
        function Start-Helper([string]$Confirmation) {
            $start = [Diagnostics.ProcessStartInfo]::new($helperPath)
            $start.ArgumentList.Add('--install-update')
            $start.UseShellExecute = $false
            $start.WorkingDirectory = $updates
            $start.RedirectStandardInput = $true
            $start.RedirectStandardOutput = $true
            $start.Environment['NATIVECAGE_CONFIG'] = Join-Path $profile 'config.json'
            $process = [Diagnostics.Process]::Start($start)
            $plan = [ordered]@{
                Archive = $archive; Digest = $digest; Version = '0.1.8'; Publisher = $publisher; Target = $target
                ParentPid = $parent.Id; ParentStartTicks = $parentTicks; Confirmation = $Confirmation; UnsignedSource = $false
            } | ConvertTo-Json -Compress
            $process.StandardInput.WriteLine($plan)
            $process.StandardInput.Flush()
            return $process
        }
        # 1. Same name as an existing backup: refused, existing bytes unchanged.
        $kept = [guid]::NewGuid().ToString()
        $keptBackup = Join-Path $updates ('previous-' + $kept)
        $keptFile = Join-Path $keptBackup 'NativeCage.exe'
        [IO.Directory]::CreateDirectory($keptBackup) | Out-Null
        $keptBytes = [Security.Cryptography.RandomNumberGenerator]::GetBytes(4096)
        [IO.File]::WriteAllBytes($keptFile, $keptBytes)
        $keptHash = (Get-FileHash -LiteralPath $keptFile).Hash
        $helper = Start-Helper $kept
        try {
            $helper.StandardInput.Close()
            $output = $helper.StandardOutput.ReadToEnd()
            Check ($helper.WaitForExit(120000)) 'The helper did not finish after a backup name collision.'
            Check ($helper.ExitCode -eq 1) "A backup name collision returned $($helper.ExitCode)."
            Check ($output -notmatch 'READY') 'The helper prepared an update over an existing backup.'
        } finally { $helper.Dispose() }
        $collision = Wait-File (Join-Path $updates 'last-result.json')
        # The cancelled run below reaches READY with the same plan, so this run
        # stopped at the backup name and not at an earlier check.
        Check (!$collision.success) "Unexpected collision result: $($collision.message)"
        Check ((Test-Path -LiteralPath $keptFile -PathType Leaf) -and (Get-FileHash -LiteralPath $keptFile).Hash -eq $keptHash) 'A refused update removed or changed the existing backup.'
        Check (@(Get-ChildItem -LiteralPath $keptBackup -Force).Count -eq 1) 'A refused update wrote into the existing backup.'
        # 2. Prepared, then cancelled before COMMIT: only its own backup goes.
        Remove-Item -LiteralPath (Join-Path $updates 'last-result.json')
        $cancelled = [guid]::NewGuid().ToString()
        $helper = Start-Helper $cancelled
        try {
            Check ($helper.StandardOutput.ReadLine() -eq 'READY') 'The helper did not prepare the cancelled update.'
            Check (Test-Path -LiteralPath (Join-Path $updates ('previous-' + $cancelled)) -PathType Container) 'The prepared update made no backup.'
            $helper.StandardInput.Close()
            Check ($helper.WaitForExit(120000)) 'The helper did not finish after cancellation.'
            Check ($helper.ExitCode -eq 1) "A cancelled update returned $($helper.ExitCode)."
        } finally { $helper.Dispose() }
        Check (!(Test-Path -LiteralPath (Join-Path $updates ('previous-' + $cancelled)))) 'A cancelled update left its own backup behind.'
        Check ((Get-FileHash -LiteralPath $keptFile).Hash -eq $keptHash) 'A cancelled update changed another backup.'
        Check ((Get-FileHash -LiteralPath (Join-Path $target 'NativeCage.exe')).Hash -eq $originalHash) 'A refused or cancelled update changed the installed program.'
        Check (!(Test-Path -LiteralPath ($target + '.cage-installation.json'))) 'A refused or cancelled update left a recovery receipt.'
        Check (!(Test-Path -LiteralPath (Join-Path $profile 'handoff-0.1.7.json'))) 'A refused or cancelled update stopped the environment.'
        # Clean C8. No candidate has ever replaced the installed launcher.
        Run-Installer $new.setup $target (Join-Path $profile 'refused-while-running.json') 2
        Assert-Version $target '0.1.7'
        Check ((Get-FileHash -LiteralPath $keptFile).Hash -eq $keptHash) 'A refused upgrade changed another backup.'
        $results += @{scenario = 'backup-collision'; passed = $true; existingBackupPreserved = $true}
        Write-Host 'PASS: complete Windows update transaction (backup-collision).'
    } catch {
        $results += @{scenario = 'backup-collision'; passed = $false; error = $_.Exception.Message}
        throw
    } finally {
        Write-Text (Join-Path $profile 'release.json') '{}'
        if ($parent) {
            try { if (!$parent.WaitForExit(10000)) { $parent.Kill($true); $parent.WaitForExit() } } finally { $parent.Dispose() }
        }
        if (Test-Path $registration) {
            Check ((Get-ItemProperty $registration).InstallLocation -eq $target) 'Fixture registration changed owner; retained for inspection.'
            Remove-Item -LiteralPath $registration -Recurse
        }
    }
    $passed = $true
} finally {
    @{success = $passed; scenarios = $results; transport = 'local fixture'; readiness = 'headless acknowledgement'} | ConvertTo-Json -Depth 8 | Set-Content -LiteralPath $reportPath
    if ($certificate) {
        foreach ($storeName in @('Root','TrustedPublisher')) { Remove-Item "Cert:\LocalMachine\$storeName\$($certificate.Thumbprint)" -Force -ErrorAction SilentlyContinue }
        Remove-Item "Cert:\CurrentUser\My\$($certificate.Thumbprint)" -DeleteKey -Force -ErrorAction SilentlyContinue
    }
    # All paths below were created by this invocation. Preserve a failed run.
    if ($passed) { Remove-Item -LiteralPath $root -Recurse -Force }
    else { Write-Warning "Update fixture evidence retained at $root" }
    Write-Host "Windows update report: $reportPath"
}
