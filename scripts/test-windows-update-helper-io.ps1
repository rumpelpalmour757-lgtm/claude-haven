#requires -Version 7.0
# The update flow test reads the helper's redirected output. A helper that
# never replies must end in a timeout error, not a hang, and stopping it must
# leave everything this run did not start: another helper using the same
# program and another run's files. Runs on any PowerShell 7 host; the helper
# here is PowerShell itself, so no Windows build is needed.
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'windows-update-helper-io.ps1')

$checks = 0
function Check([bool]$Value, [string]$Message) {
    if (!$Value) { throw $Message }
    $script:checks++
}

$runId = [guid]::NewGuid().ToString('N')
$root = Join-Path ([IO.Path]::GetTempPath()) ('cage-update-helper-io-' + $runId)
# Stands in for files of another, concurrent update-flow run.
$foreign = Join-Path ([IO.Path]::GetTempPath()) ('cage-update-helper-io-other-' + [guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($root) | Out-Null
[IO.Directory]::CreateDirectory($foreign) | Out-Null
[IO.File]::WriteAllText((Join-Path $foreign 'previous-backup.txt'), 'fictional backup of another run')

# A PowerShell installed as a .NET tool runs through dotnet.
$powerShell = [Environment]::ProcessPath
$powerShellPrefix = if ((Split-Path -Leaf $powerShell) -match '^dotnet(\.exe)?$') { (Join-Path $PSHOME 'pwsh.dll') } else { '' }
function New-PowerShellStart([string]$Command, [switch]$Redirect) {
    $start = [Diagnostics.ProcessStartInfo]::new($powerShell)
    if ($powerShellPrefix) { $start.ArgumentList.Add($powerShellPrefix) }
    foreach ($argument in @('-NoProfile', '-NonInteractive', '-Command', $Command)) { $start.ArgumentList.Add($argument) }
    $start.UseShellExecute = $false
    $start.WorkingDirectory = $root
    if ($Redirect) { $start.RedirectStandardInput = $true; $start.RedirectStandardOutput = $true }
    return $start
}

# A helper that accepts its plan but never writes a line or exits. It starts a
# child of its own that inherits the output pipe, as a helper's installer can.
function Start-SilentHelper([string]$Name) {
    $childPid = Join-Path $root "$Name-child.pid"
    $command = @"
`$start = [Diagnostics.ProcessStartInfo]::new('$powerShell')
foreach (`$a in @('$powerShellPrefix', '-NoProfile', '-NonInteractive', '-Command', 'Start-Sleep -Seconds 600')) { if (`$a) { `$start.ArgumentList.Add(`$a) } }
`$start.UseShellExecute = `$false
`$child = [Diagnostics.Process]::Start(`$start)
[IO.File]::WriteAllText('$childPid', [string]`$child.Id)
[void][Console]::In.ReadLine()
Start-Sleep -Seconds 600
"@
    $process = [Diagnostics.Process]::Start((New-PowerShellStart $command -Redirect))
    $process.StandardInput.WriteLine('{"Confirmation":"fictional-plan"}')
    $process.StandardInput.Flush()
    $deadline = [DateTime]::UtcNow.AddSeconds(60)
    while (!(Test-Path -LiteralPath $childPid)) {
        if ([DateTime]::UtcNow -ge $deadline -or $process.HasExited) { throw "The silent helper fixture did not start its child ($Name)." }
        Start-Sleep -Milliseconds 50
    }
    Start-Sleep -Milliseconds 200
    return @{ process = $process; child = [Diagnostics.Process]::GetProcessById([int](Get-Content -LiteralPath $childPid -Raw)) }
}

function Test-Running([Diagnostics.Process]$Process) {
    $Process.Refresh()
    return !$Process.HasExited
}

$decoy = $null
$helpers = @()
$passed = $false
try {
    # Another run's helper: same program, not started by this read.
    $decoy = [Diagnostics.Process]::Start((New-PowerShellStart 'Start-Sleep -Seconds 600'))

    foreach ($case in @(
        @{ name = 'whole output'; read = { param($p) Read-HelperOutput $p 3000 'the fictional collision result' } },
        @{ name = 'first line'; read = { param($p) Read-HelperLine $p 3000 'the fictional READY line' } }
    )) {
        $helper = Start-SilentHelper ($case.name -replace ' ', '-')
        $helpers += $helper
        $watch = [Diagnostics.Stopwatch]::StartNew()
        $message = $null
        try { $null = & $case.read $helper.process } catch { $message = $_.Exception.Message }
        $watch.Stop()
        Check ($null -ne $message) "Reading the $($case.name) of a helper that never replies returned without an error."
        Check ($message -match 'timed out') "Reading the $($case.name) failed with an error other than a timeout: $message"
        Check ($watch.Elapsed -lt [TimeSpan]::FromSeconds(30)) "Reading the $($case.name) took $($watch.Elapsed) instead of ending at its timeout."
        Check ($helper.process.WaitForExit(10000)) "A helper that timed out ($($case.name)) was left running."
        $helper.child.WaitForExit(10000) | Out-Null
        Check (!(Test-Running $helper.child)) "The child of a helper that timed out ($($case.name)) was left running."
        Check (Test-Running $decoy) "Stopping a helper that timed out ($($case.name)) also stopped another run's helper."
        Check ((Test-Path -LiteralPath (Join-Path $foreign 'previous-backup.txt')) -and (Get-Content -LiteralPath (Join-Path $foreign 'previous-backup.txt') -Raw) -eq 'fictional backup of another run') "Stopping a helper that timed out ($($case.name)) changed another run's files."
        Write-Host "PASS: helper that never replies ($($case.name)): '$message'"
    }

    # A helper that does reply is still read completely.
    $replying = [Diagnostics.Process]::Start((New-PowerShellStart "[Console]::Out.WriteLine('READY'); [Console]::Out.WriteLine('done'); exit 1" -Redirect))
    try {
        Check ((Read-HelperLine $replying 60000 'the READY line') -eq 'READY') 'A helper that replied READY was not read.'
        $rest = Read-HelperOutput $replying 60000 'the helper result'
        Check ($rest.Trim() -eq 'done') "A helper's remaining output was not read: '$rest'"
        Check ($replying.HasExited -and $replying.ExitCode -eq 1) 'A replying helper did not report its exit code.'
    } finally { $replying.Dispose() }
    $passed = $true
} finally {
    foreach ($helper in $helpers) {
        foreach ($process in @($helper.process, $helper.child)) {
            if (Test-Running $process) { $process.Kill($true); $process.WaitForExit() }
            $process.Dispose()
        }
    }
    if ($decoy) {
        if (Test-Running $decoy) { $decoy.Kill(); $decoy.WaitForExit() }
        $decoy.Dispose()
    }
    # Only this run's directory goes; the other run's stays until its own cleanup.
    Remove-Item -LiteralPath $root -Recurse -Force
    $foreignKept = Test-Path -LiteralPath (Join-Path $foreign 'previous-backup.txt')
    Remove-Item -LiteralPath $foreign -Recurse -Force
    if ($passed) {
        Check $foreignKept "Cleanup removed another run's files."
        Write-Host "Windows update helper output: $checks checks passed."
    }
}
