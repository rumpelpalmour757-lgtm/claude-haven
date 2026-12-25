# Unattended Windows run on a disposable GitHub machine. Made-up users and
# files only, no Claude sign-in. Prints no user name, SID or path.
param([Parameter(Mandatory)][string]$Lab)
$ErrorActionPreference = 'Stop'
if ($env:RUNNER_ENVIRONMENT -ne 'github-hosted') { throw 'Disposable hosted runner required' }
Add-Type -AssemblyName System.Windows.Forms, System.Drawing
# The same documented call that "Run as different user" uses, with B's own
# profile and environment and A's current desktop.
Add-Type -TypeDefinition @'
using System; using System.ComponentModel; using System.Runtime.InteropServices;
public static class AsUser {
  [StructLayout(LayoutKind.Sequential, CharSet=CharSet.Unicode)] struct SI { public int cb; public string r1, desktop, title; public int x,y,xs,ys,xc,yc,fill,flags; public short show, r2; public IntPtr r3,i,o,e; }
  [StructLayout(LayoutKind.Sequential)] struct PI { public IntPtr p,t; public int pid,tid; }
  [DllImport("advapi32", CharSet=CharSet.Unicode, SetLastError=true)] static extern bool CreateProcessWithLogonW(string u,string d,string w,int f,string a,string c,int cf,IntPtr env,string dir,ref SI si,out PI pi);
  [DllImport("kernel32")] static extern uint WaitForSingleObject(IntPtr h,uint ms);
  [DllImport("kernel32")] static extern bool GetExitCodeProcess(IntPtr h,out uint c);
  [DllImport("kernel32")] static extern bool CloseHandle(IntPtr h);
  public static string Run(string user,string pw,string cmd,string dir,uint wait) {
    var si = new SI(); si.cb = Marshal.SizeOf(si); PI pi;
    if (!CreateProcessWithLogonW(user, ".", pw, 1, null, cmd, 0x08000000, IntPtr.Zero, dir, ref si, out pi)) return "error " + Marshal.GetLastWin32Error();
    try { if (wait == 0) return "started"; if (WaitForSingleObject(pi.p, wait) != 0) return "timeout"; uint c; GetExitCodeProcess(pi.p, out c); return "exit " + c; }
    finally { CloseHandle(pi.p); CloseHandle(pi.t); }
  }
}
'@
$tag = [guid]::NewGuid().ToString('N').Substring(0, 8)
$user = "HvnB$tag"; $pw = 'Q7!z' + [guid]::NewGuid().ToString('N')
$root = "C:\havenlab-$tag"; $drop = "$root\drop"; $shots = "$PWD\shots"; $sid = $null
$private = "$env:USERPROFILE\haven-private-$tag.txt"
$null = mkdir $root, $drop, $shots
Copy-Item $Lab "$root\nwlab.exe"; $lab = "$root\nwlab.exe"
function Case($n, $v) { "CASE $n $($v -join ' ')" -replace [regex]::Escape($user), '[B]' -replace 'S-1-5-21(-\d+){4}', '[sid]' -replace 'C:\\Users\\[^\\ "]+', '[profile]' | Tee-Object -Append "$PWD\cases.txt" }
function Shot($n) { try { $r = [Windows.Forms.SystemInformation]::VirtualScreen; $i = [Drawing.Bitmap]::new($r.Width, $r.Height); $g = [Drawing.Graphics]::FromImage($i); $g.CopyFromScreen($r.Location, [Drawing.Point]::Empty, $r.Size); $i.Save("$shots\$n.png"); $g.Dispose(); $i.Dispose() } catch { "shot ${n}: $($_.Exception.Message)" } }
function AsB($cmd, $wait = 60000) { [AsUser]::Run($user, $pw, $cmd, $drop, $wait) }
# Runs a console command as B and returns what it printed.
function OutB($cmd, $wait = 60000) { $o = "$drop\$([guid]::NewGuid().ToString('N')).txt"; $r = AsB "cmd.exe /d /c `"$cmd > `"$o`" 2>&1`"" $wait; "$r $((Get-Content $o -Raw -ErrorAction Ignore) -replace '\s+', ' ')" }
function PsB($script, $wait = 120000) { $f = "$root\$([guid]::NewGuid().ToString('N')).ps1"; Set-Content $f $script; OutB "powershell.exe -NoProfile -ExecutionPolicy Bypass -File $f" $wait }
# Owner of every process of that name, read before anything is stopped.
function Mine($name) { foreach ($p in Get-CimInstance Win32_Process -Filter "Name='$name'") { $o = Invoke-CimMethod -InputObject $p -MethodName GetOwnerSid -ErrorAction Ignore; if ($o.Sid) { [pscustomobject]@{ Id = $p.ProcessId; Who = $(if ($o.Sid -eq $sid) { 'B' } else { 'A' }) } } } }
# Every Claude on this fresh machine was started by this run.
function StopClaude($who) { foreach ($i in 1..3) { $l = @(Mine claude.exe | Where-Object { $who -eq 'all' -or $_.Who -eq $who }); if (!$l) { break }; $l | ForEach-Object { Stop-Process -Id $_.Id -Force -ErrorAction Ignore }; Start-Sleep 1 } }
function Owners($name) { $l = @(Mine $name); "$name A=$(@($l | Where-Object Who -eq A).Count) B=$(@($l | Where-Object Who -eq B).Count)" }
function Look($n, $more, $typed = 'unknown', $wait = '30s') { $r = & $lab observe -requested -accepted yes -baseline "$root\base.json" -attest "$drop\attest.json" -switched no -typed $typed -wait $wait @more 2>&1 | Out-String; Case $n $r.Trim(); Shot $n; $script:last = try { $r | ConvertFrom-Json } catch { $null } }
# The hosted Windows 11 image opens a WSL install prompt over everything.
function NoWsl { Get-Process wsl -ErrorAction Ignore | Stop-Process -Force -ErrorAction Ignore }
function Base($name = 'claude.exe') { NoWsl; & $lab baseline -name $name -out "$root\base.json"; Remove-Item "$drop\attest.json" -ErrorAction Ignore }
function Attest { $null = AsB "$lab attest -out $drop\attest.json" 20000 }

try {
$b = New-LocalUser -Name $user -Password (ConvertTo-SecureString $pw -AsPlainText -Force) -AccountExpires (Get-Date).AddHours(2)
$sid = $b.SID.Value
if ($sid -notin (Get-LocalGroupMember -SID S-1-5-32-545).SID.Value) { Add-LocalGroupMember -SID S-1-5-32-545 -Member $b }
icacls $root /inheritance:r /grant '*S-1-5-32-544:(OI)(CI)F' '*S-1-5-18:(OI)(CI)F' "*${sid}:(OI)(CI)RX" | Out-Null
icacls $root /grant "*$([Security.Principal.WindowsIdentity]::GetCurrent().User.Value):(OI)(CI)F" | Out-Null
icacls $drop /grant "*${sid}:(OI)(CI)M" | Out-Null
$env:HAVEN_LAB_B = $sid
  $os = Get-CimInstance Win32_OperatingSystem
  Case 'machine' "$($os.Caption) $($os.Version) $env:PROCESSOR_ARCHITECTURE"
  Case 'who-A' (& $lab whoami); Case 'who-B' (OutB "$lab whoami")

  # A fresh hosted Windows 11 still shows its first-run page over everything.
  Shot 'desktop-before'
  Get-Process WWAHost, CloudExperienceHost*, UserOOBEBroker, WebExperienceHostApp -ErrorAction Ignore | ForEach-Object { Case 'first-run-page' $_.ProcessName; Stop-Process $_ -Force -ErrorAction Ignore }
  foreach ($i in 1..6) { Start-Sleep 2; $f = & $lab front-kind; if ($f -notmatch 'searchhost|startmenu') { break }; [Windows.Forms.SendKeys]::SendWait('{ESC}') }
  Case 'desktop-front' (& $lab front-kind); Shot 'desktop-ready'

  # Control: a plain native window of B on A's desktop, typed into by A.
  $plain = '-plain', '-name', 'nwlab-window.exe'; Copy-Item $lab "$root\nwlab-window.exe"; $w = "$root\nwlab-window.exe"
  Base 'nwlab-window.exe'
  Case 'control-start' (AsB "$w window -out $drop\typed.txt -life 60s" 0)
  Look 'control-B' $plain unknown 15s
  NoWsl; $c = & $lab click -name nwlab-window.exe -y 0.5; Case 'control-click' $c
  $typed = 'unknown'
  if (($c | ConvertFrom-Json).target_in_front) {
    [Windows.Forms.SendKeys]::SendWait('虚构测试 lab42'); Start-Sleep 2
    $typed = if ((Get-Content "$drop\typed.txt" -Raw -Encoding utf8 -ErrorAction Ignore) -like '*虚构测试 lab42*') { 'yes' } else { 'no' }
  }
  Look 'control-B-typed' ($plain + '-page', 'chat') $typed 15s; $okB = $last.result.window -eq 'PASS'
  Get-Process nwlab-window -ErrorAction Ignore | Stop-Process -Force; Start-Sleep 1
  # The same request answered by A's window must be caught.
  Base 'nwlab-window.exe'; $p = Start-Process $w "window -out $root\a.txt -life 20s" -PassThru -NoNewWindow
  Look 'control-A-must-fail' $plain unknown 8s; $okA = $last.result.window -eq 'FAIL'
  Stop-Process $p -Force -ErrorAction Ignore
  Case 'calibrated' "B-window-operable=$okB A-window-caught=$okA"

  # Files. A's private sample sits in A's profile with its normal permissions.
  'made-up private text' | Set-Content $private
  'made-up work text' | Set-Content "$drop\work.txt"
  Case 'work-sample-B' (OutB "type $drop\work.txt")
  Case 'private-sample-B' (OutB "type $private")

  . "$PSScriptRoot\ci-windows-claude.ps1"
} catch { Case 'stopped' "$($_.Exception.Message) line $($_.InvocationInfo.ScriptLineNumber)"; throw } finally {
  foreach ($step in { StopClaude all }, { Get-Process nwlab, nwlab-window -ErrorAction Ignore | Stop-Process -Force }, { Remove-Item $private -ErrorAction Ignore },
    { if ($sid) { Remove-LocalUser -SID $sid } }, { Get-CimInstance Win32_UserProfile | Where-Object { $sid -and $_.SID -eq $sid } | Remove-CimInstance }, { Remove-Item $root -Recurse -Force }) {
    try { & $step } catch { "cleanup: $($_.Exception.GetType().Name)" }
  }
  $pw = $null; Case 'cleanup' "user-left=$([bool](Get-LocalUser -Name $user -ErrorAction Ignore))"
}
