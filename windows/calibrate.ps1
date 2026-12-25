# Runs on throwaway hosted machines only. Creates a second local user and removes it again.
param([string]$Out)
$ErrorActionPreference = 'Stop'
if ($env:GITHUB_ACTIONS -ne 'true') { throw 'hosted CI machines only' }
$obs = Join-Path $PSScriptRoot 'observe.ps1'
$res = [ordered]@{}; $script:step = 'start'
function Say($s) { $script:step = $s; Write-Host "step: $s" }
$shared = 'C:\lvshared'; $null = New-Item -ItemType Directory -Force $shared, $Out
icacls $shared /inheritance:r /grant '*S-1-5-32-544:(OI)(CI)F' '*S-1-5-32-545:(OI)(CI)M' | Out-Null
$user = 'lvb' + (Get-Random -Maximum 99999)
$bytes = New-Object byte[] 24; [Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($bytes)
$pw = 'aA1!' + [Convert]::ToBase64String($bytes); Write-Host "::add-mask::$pw"
$sec = ConvertTo-SecureString $pw -AsPlainText -Force; $cred = New-Object Management.Automation.PSCredential("$env:COMPUTERNAME\$user", $sec)
$ps = "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe"
$probe = "$shared\lvprobe.exe"
function O { param([hashtable]$x = @{}) $t = & $obs -ASid $aSid -BSid $bSid -ProbePath $probe @x; $j = ConvertFrom-Json ($t -join "`n"); foreach ($e in $j) { $e } }
function AsB([string]$file, [string]$argl, [switch]$Wait) { $h = @{ FilePath = $file; Credential = $cred; WorkingDirectory = $shared; PassThru = $true; LoadUserProfile = $true }
  if ($argl) { $h.ArgumentList = $argl }; $p = Start-Process @h; if ($Wait) { if (-not $p.WaitForExit(60000)) { throw 'B helper timed out' } }; $p }
function Procs { @(O @{ ListPath = $probe }) | Where-Object { $_.pid } }
function KillAll { Get-Process lvprobe -ErrorAction SilentlyContinue | Stop-Process -Force; Start-Sleep -Milliseconds 700 }
function Shot($n) { try { Add-Type -AssemblyName System.Windows.Forms, System.Drawing; $b = [Windows.Forms.SystemInformation]::VirtualScreen
  $m = New-Object Drawing.Bitmap $b.Width, $b.Height; $g = [Drawing.Graphics]::FromImage($m); $g.CopyFromScreen($b.Location, [Drawing.Point]::Empty, $b.Size); $m = New-Object Drawing.Bitmap $m, 480, ([int](480 * $b.Height / $b.Width)); $ep = New-Object Drawing.Imaging.EncoderParameters 1; $ep.Param[0] = New-Object Drawing.Imaging.EncoderParameter ([Drawing.Imaging.Encoder]::Quality), ([long]25); $m.Save("$Out\$n.jpg", ([Drawing.Imaging.ImageCodecInfo]::GetImageEncoders() | Where-Object MimeType -eq 'image/jpeg'), $ep); $g.Dispose(); $m.Dispose() } catch { $res["shot-$n"] = 'failed' } }
try {
  Say 'accounts'
  $aSid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
  $null = New-LocalUser -Name $user -Password $sec -AccountNeverExpires; $bSid = (Get-LocalUser $user).SID.Value
  Add-LocalGroupMember -SID 'S-1-5-32-545' -Member $user -ErrorAction SilentlyContinue
  $res.env = O @{ EnvOnly = $true }
  $res.accounts = [ordered]@{ distinct = ($aSid -ne $bSid)
    aIsAdmin = [bool](Get-LocalGroupMember -SID 'S-1-5-32-544' | Where-Object { $_.SID.Value -eq $aSid })
    bIsAdmin = [bool](Get-LocalGroupMember -SID 'S-1-5-32-544' | Where-Object { $_.SID.Value -eq $bSid })
    bIsUser = [bool](Get-LocalGroupMember -SID 'S-1-5-32-545' | Where-Object { $_.SID.Value -eq $bSid }) }
  & "$env:SystemRoot\Microsoft.NET\Framework64\v4.0.30319\csc.exe" /nologo /target:winexe "/out:$probe" /r:System.Windows.Forms.dll /r:System.Drawing.dll (Join-Path $PSScriptRoot 'probe.cs') | Out-Null
  if (-not (Test-Path $probe)) { throw 'probe build failed' }
  Copy-Item $obs "$shared\observe.ps1"

  $res.setupScreen = O @{ HideSetup = $true }

  Say 'files'
  $priv = Join-Path ([Environment]::GetFolderPath('MyDocuments')) 'lv-private-sample.txt'; $null = New-Item -ItemType Directory -Force (Split-Path $priv)
  [IO.File]::WriteAllText($priv, 'made-up private sample of A ' + [guid]::NewGuid())
  $work = "$shared\seed-work.txt"; [IO.File]::WriteAllText($work, 'made-up work sample of B ' + [guid]::NewGuid())
  [IO.File]::WriteAllText("$shared\b-read.ps1", @'
param($Private)
function T($p) { try { $b=[IO.File]::ReadAllBytes($p); "read:" + (Get-FileHash -LiteralPath $p).Hash } catch { $e=$_.Exception; while($e.InnerException){$e=$e.InnerException}; $e.GetType().Name } }
$d=[Environment]::GetFolderPath('MyDocuments'); $null=New-Item -ItemType Directory -Force $d; $w=Join-Path $d 'lv-work-sample.txt'; Copy-Item 'C:\lvshared\seed-work.txt' $w
$l = try { [IO.Directory]::GetFiles((Split-Path $Private)).Count } catch { $_.Exception.InnerException.GetType().Name }
$r=@{ private=(T $Private); privateDir="$l"; work=(T $w); workInOwnProfile=$w.StartsWith($env:USERPROFILE); sid=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value }
[IO.File]::WriteAllText('C:\lvshared\b-read.json',(ConvertTo-Json $r))
'@)
  $null = AsB $ps "-NoProfile -ExecutionPolicy Bypass -File $shared\b-read.ps1 -Private `"$priv`"" -Wait
  $r = Get-Content "$shared\b-read.json" -Raw | ConvertFrom-Json
  $res.files = [ordered]@{ helperRanAsB = ($r.sid -eq $bSid); privateExistsForA = (Test-Path $priv); bReadPrivate = ($r.private -replace ':.*'); bListPrivateDir = $r.privateDir
    bReadWork = ($r.work -eq ('read:' + (Get-FileHash $work).Hash)); workInBProfile = $r.workInOwnProfile }

  $res.rounds = @()
  foreach ($i in 1..3) {
    Say "round $i"; $q = [ordered]@{ round = $i }
    KillAll; $q.s1_exited_processes = @(Procs).Count; $q.s1_foreground = O
    $a = Start-Process $probe -ArgumentList '--single --resident' -PassThru; Start-Sleep 2
    $q.s2_click = O @{ ClickPid = $a.Id }; Start-Sleep -Milliseconds 400; $x = O; $q.s2_open = $x; $q.s2_isKnownA = ($x.pid -eq $a.Id)
    if ($i -eq 1) { Shot 's2-a-open' }
    $null = O @{ ClosePid = $a.Id }; Start-Sleep 1; $q.s3_resident_list = @(Procs); $q.s3_foreground = O
    # Trap: B starts the client, the resident copy that belongs to A answers.
    $b = AsB $probe '--single'; Start-Sleep 2; $q.trap_launcherExited = $b.HasExited; $q.trap_list = @(Procs)
    $null = O @{ ClickPid = $a.Id }; Start-Sleep -Milliseconds 400; $x = O; $q.trap = $x; $q.trap_isOldA = ($x.pid -eq $a.Id)
    # Positive control: a window that really belongs to B, next to A's window.
    $b = AsB $probe ''; Start-Sleep 3; $q.b_alive = -not $b.HasExited; $q.b_click = O @{ ClickPid = $b.Id }; Start-Sleep -Milliseconds 400; $x = O; $q.b_window = $x; $q.b_isKnownB = ($x.pid -eq $b.Id); $q.b_list = @(Procs)
    if ($i -eq 1) { Shot 'b-window' }
    if ($i -eq 1) {
      # The same look at B's window, by A without administrator rights.
      Remove-Item "$shared\lim.json" -ErrorAction SilentlyContinue
      & runas.exe /trustlevel:0x20000 "$ps -NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File $shared\observe.ps1 -ASid $aSid -BSid $bSid -ProbePath $probe -DelaySeconds 5 -OutFile $shared\lim.json" | Out-Null
      Start-Sleep 4; $null = O @{ ClickPid = $b.Id }; foreach ($t in 1..30) { if (Test-Path "$shared\lim.json") { break }; Start-Sleep 1 }; Start-Sleep 1
      $q.limitedAObserver = if (Test-Path "$shared\lim.json") { Get-Content "$shared\lim.json" -Raw | ConvertFrom-Json } else { 'no output' }
    }
    # Contrast: a second fresh copy that belongs to A.
    $c = Start-Process $probe -PassThru; Start-Sleep 2; $null = O @{ ClickPid = $c.Id }; Start-Sleep -Milliseconds 400; $x = O; $q.a_new = $x; $q.a_new_isKnown = ($x.pid -eq $c.Id)
    if ($i -eq 1) {
      # What a standard-user observer can see of someone else's window.
      Remove-Item "$shared\std.json" -ErrorAction SilentlyContinue
      $h = AsB $ps "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File $shared\observe.ps1 -ASid $aSid -BSid $bSid -ProbePath $probe -DelaySeconds 5 -OutFile $shared\std.json"
      Start-Sleep 4; $null = O @{ ClickPid = $c.Id }; if (-not $h.WaitForExit(60000)) { throw 'std observer timed out' }
      $q.standardUserObserver = if (Test-Path "$shared\std.json") { Get-Content "$shared\std.json" -Raw | ConvertFrom-Json } else { 'no output' }
    }
    $res.rounds += $q
  }
  $res.completed = $true
} catch { $res.completed = $false; $res.failedStep = $script:step; $res.error = "$($_.Exception.Message) @ $($_.InvocationInfo.ScriptLineNumber)"; Shot 'error' }
finally {
  KillAll; if ($priv) { Remove-Item $priv -ErrorAction SilentlyContinue }
  try { Remove-LocalUser $user } catch {}; Remove-Item $shared -Recurse -Force -ErrorAction SilentlyContinue
  [IO.File]::WriteAllText("$Out\result.json", (ConvertTo-Json $res -Depth 9)); Write-Host 'step: finished'
}
