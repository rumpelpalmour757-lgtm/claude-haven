#requires -Version 5.1
# Runs inside a throwaway standard test account for two-account-update.ps1.
# It stands in for what the other account is doing while the first account's
# update fails, is cancelled or rolls back:
#   window  a visible window, with a heartbeat that records whether it is shown
#   task    a background task that counts without gaps
#   probe   tries to add a file to a folder path the test hands it
#   mutex   holds the shared installation lock, as an installer in progress does
# Each mode stops when the release file exists. It never touches files outside
# the folders the test passes in.
param(
    [Parameter(Mandatory)][ValidateSet('window', 'task', 'probe', 'mutex')][string]$Mode,
    [Parameter(Mandatory)][string]$Directory,
    [Parameter(Mandatory)][string]$Release,
    [string]$Title = ''
)
$ErrorActionPreference = 'Stop'

function Write-Atomic([string]$Path, [string]$Text) {
    $temporary = $Path + '.' + [guid]::NewGuid().ToString('N') + '.tmp'
    [IO.File]::WriteAllText($temporary, $Text)
    if ([IO.File]::Exists($Path)) { [IO.File]::Delete($Path) }
    [IO.File]::Move($temporary, $Path)
}

# The test reads these logs while they grow. A sharing conflict on one append
# is retried so that it never shows up as a gap in the heartbeat.
function Add-Line([string]$Path, [string]$Text) {
    for ($attempt = 0; ; $attempt++) {
        try { [IO.File]::AppendAllText($Path, $Text + "`r`n"); return }
        catch { if ($attempt -ge 20) { throw }; Start-Sleep -Milliseconds 10 }
    }
}

function Get-Kind($Exception) {
    for ($current = $Exception; $current; $current = $current.InnerException) {
        if ($current -is [UnauthorizedAccessException]) { return 'denied' }
        if ($current -is [IO.DirectoryNotFoundException] -or $current -is [IO.FileNotFoundException]) { return 'gone' }
    }
    return 'error:' + $Exception.GetType().Name
}

[IO.Directory]::CreateDirectory($Directory) | Out-Null
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$who = @{ pid = $PID; sid = $identity.User.Value; session = [Diagnostics.Process]::GetCurrentProcess().SessionId }

if ($Mode -eq 'window') {
    Add-Type -AssemblyName System.Windows.Forms
    $form = New-Object Windows.Forms.Form
    $form.Text = $Title
    $form.Width = 360; $form.Height = 160
    $form.StartPosition = 'Manual'; $form.Left = 40; $form.Top = 40
    $script:sequence = 0
    $log = Join-Path $Directory 'window-heartbeat.log'
    $timer = New-Object Windows.Forms.Timer
    $timer.Interval = 250
    $timer.add_Tick({
        $script:sequence++
        Add-Line $log ('{0} {1} {2} {3}' -f $script:sequence, [DateTime]::UtcNow.Ticks, $form.Visible, $form.Text)
        if ([IO.File]::Exists($Release)) { $timer.Stop(); $form.Close() }
    })
    $form.add_Shown({
        $who.hwnd = $form.Handle.ToInt64()
        $who.title = $form.Text
        Write-Atomic (Join-Path $Directory 'window.json') ($who | ConvertTo-Json -Compress)
        $timer.Start()
    })
    [Windows.Forms.Application]::Run($form)
    exit 0
}

if ($Mode -eq 'task') {
    $log = Join-Path $Directory 'task-heartbeat.log'
    Write-Atomic (Join-Path $Directory 'task.json') ($who | ConvertTo-Json -Compress)
    $sequence = 0
    while (![IO.File]::Exists($Release)) {
        $sequence++
        Add-Line $log ('{0} {1}' -f $sequence, [DateTime]::UtcNow.Ticks)
        Start-Sleep -Milliseconds 250
    }
    exit 0
}

if ($Mode -eq 'mutex') {
    $created = $false
    $mutex = New-Object Threading.Mutex($false, 'Global\NativeCage.Installation', [ref]$created)
    try {
        $who.created = $created
        Write-Atomic (Join-Path $Directory 'mutex.json') ($who | ConvertTo-Json -Compress)
        while (![IO.File]::Exists($Release)) { Start-Sleep -Milliseconds 100 }
    } finally { $mutex.Dispose() }
    exit 0
}

# probe: requests are req-<id>.txt files holding one folder path.
Write-Atomic (Join-Path $Directory 'probe.json') ($who | ConvertTo-Json -Compress)
while (![IO.File]::Exists($Release)) {
    foreach ($request in [IO.Directory]::GetFiles($Directory, 'req-*.txt')) {
        $id = [IO.Path]::GetFileNameWithoutExtension($request).Substring(4)
        $target = [IO.File]::ReadAllText($request).Trim()
        [IO.File]::Delete($request)
        $write = 'unknown'; $list = 'unknown'
        $file = Join-Path $target ('hvr3-probe-' + [guid]::NewGuid().ToString('N') + '.tmp')
        try {
            $stream = [IO.File]::Open($file, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::None)
            $stream.Dispose()
            $write = 'allowed'
            # Leave nothing behind in the other account's folder.
            try { [IO.File]::Delete($file) } catch { $write = 'allowed-not-removed' }
        } catch { $write = Get-Kind $_.Exception }
        try { [void][IO.Directory]::GetFileSystemEntries($target); $list = 'allowed' } catch { $list = Get-Kind $_.Exception }
        Write-Atomic (Join-Path $Directory "res-$id.txt") ("$write|$list|" + [DateTime]::UtcNow.Ticks)
    }
    Start-Sleep -Milliseconds 15
}
exit 0
