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
$root = "C:\havenlab-$tag"; $drop = "$root\drop"; $shots = "$PWD\shots"
$null = mkdir $root, $drop, $shots
Copy-Item $Lab "$root\nwlab.exe"; $lab = "$root\nwlab.exe"
$b = New-LocalUser -Name $user -Password (ConvertTo-SecureString $pw -AsPlainText -Force) -AccountExpires (Get-Date).AddHours(2)
$sid = $b.SID.Value
if ($sid -notin (Get-LocalGroupMember -SID S-1-5-32-545).SID.Value) { Add-LocalGroupMember -SID S-1-5-32-545 -Member $b }
icacls $root /inheritance:r /grant '*S-1-5-32-544:(OI)(CI)F' '*S-1-5-18:(OI)(CI)F' "*${sid}:(OI)(CI)RX" | Out-Null
icacls $root /grant "*$([Security.Principal.WindowsIdentity]::GetCurrent().User.Value):(OI)(CI)F" | Out-Null
icacls $drop /grant "*${sid}:(OI)(CI)M" | Out-Null
$env:HAVEN_LAB_B = $sid

function Case($n, $v) { "CASE $n $($v -join ' ')" -replace [regex]::Escape($user), '[B]' -replace 'S-1-5-21(-\d+){4}', '[sid]' -replace 'C:\\Users\\[^\\ "]+', '[profile]' | Tee-Object -Append "$PWD\cases.txt" }
function Shot($n) { try { $r = [Windows.Forms.SystemInformation]::VirtualScreen; $i = [Drawing.Bitmap]::new($r.Width, $r.Height); $g = [Drawing.Graphics]::FromImage($i); $g.CopyFromScreen($r.Location, [Drawing.Point]::Empty, $r.Size); $i.Save("$shots\$n.png"); $g.Dispose(); $i.Dispose() } catch { "shot ${n}: $($_.Exception.Message)" } }
function AsB($cmd, $wait = 60000) { [AsUser]::Run($user, $pw, $cmd, $drop, $wait) }
# Runs a console command as B and returns what it printed.
function OutB($cmd, $wait = 60000) { $o = "$drop\$([guid]::NewGuid().ToString('N')).txt"; $r = AsB "cmd.exe /d /c `"$cmd > `"$o`" 2>&1`"" $wait; "$r $((Get-Content $o -Raw -ErrorAction Ignore) -replace '\s+', ' ')" }
function PsB($script, $wait = 120000) { $f = "$root\$([guid]::NewGuid().ToString('N')).ps1"; Set-Content $f $script; OutB "powershell.exe -NoProfile -ExecutionPolicy Bypass -File $f" $wait }
# Only processes this run could have started: every Claude on a fresh machine.
function StopClaude($who) { Get-CimInstance Win32_Process -Filter "Name='claude.exe'" | Where-Object { $s = (Invoke-CimMethod -InputObject $_ -MethodName GetOwnerSid).Sid; $who -eq 'all' -or ($who -eq 'B') -eq ($s -eq $sid) } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction Ignore }; Start-Sleep 2 }
function Look($n, $more, $typed = 'unknown', $wait = '45s') { $r = & $lab observe -baseline "$root\base.json" -attest "$drop\attest.json" -switched no -typed $typed -wait $wait @more 2>&1; Case $n $r; Shot $n }
function Owners($name) { $n = @{ A = 0; B = 0 }; Get-CimInstance Win32_Process -Filter "Name='$name'" | ForEach-Object { $s = (Invoke-CimMethod -InputObject $_ -MethodName GetOwnerSid).Sid; if ($s) { $n[$(if ($s -eq $sid) { 'B' } else { 'A' })]++ } }; "$name A=$($n.A) B=$($n.B)" }
function Base($name = 'claude.exe') { & $lab baseline -name $name -out "$root\base.json"; Remove-Item "$drop\attest.json" -ErrorAction Ignore }
function Attest { $null = AsB "$lab attest -out $drop\attest.json" 20000 }

try {
  $os = Get-CimInstance Win32_OperatingSystem
  Case 'machine' "$($os.Caption) $($os.Version) $env:PROCESSOR_ARCHITECTURE"
  Case 'who-A' (& $lab whoami); Case 'who-B' (OutB "$lab whoami")

  # A fresh hosted Windows 11 still shows its first-run page over everything.
  Shot 'desktop-before'
  Get-Process WWAHost, CloudExperienceHost*, UserOOBEBroker, WebExperienceHostApp, SearchHost, StartMenuExperienceHost -ErrorAction Ignore | ForEach-Object { Case 'first-run-page' $_.ProcessName; Stop-Process $_ -Force -ErrorAction Ignore }
  Start-Sleep 3; Shot 'desktop-ready'

  # Control: a plain native window of B on A's desktop, typed into by A.
  Base 'nwlab.exe'
  Case 'control-start' (AsB "$lab window -out $drop\typed.txt -life 60s" 0)
  Look 'control-B' @('-plain', '-name', 'nwlab.exe') unknown 15s
  $c = & $lab click -name nwlab.exe -y 0.5; Case 'control-click' $c
  if (($c | ConvertFrom-Json).target_in_front) { [Windows.Forms.SendKeys]::SendWait('虚构测试 lab42'); Start-Sleep 2 }
  $got = Get-Content "$drop\typed.txt" -Raw -Encoding utf8 -ErrorAction Ignore
  $typed = if ($got -like '*虚构测试 lab42*') { 'yes' } else { 'no' }
  Look 'control-B-typed' @('-plain', '-name', 'nwlab.exe') $typed 15s
  Get-Process nwlab -ErrorAction Ignore | Stop-Process -Force; Start-Sleep 1
  Base 'nwlab.exe'; $p = Start-Process $lab "window -out $root\a.txt -life 20s" -PassThru
  Look 'control-A-must-fail' @('-plain', '-name', 'nwlab.exe') unknown 8s
  Stop-Process $p -Force -ErrorAction Ignore

  # Files. A's private sample sits in A's profile with its normal permissions.
  $private = "$env:USERPROFILE\haven-private-$tag.txt"; 'made-up private text' | Set-Content $private
  'made-up work text' | Set-Content "$drop\work.txt"
  Case 'work-sample-B' (OutB "type $drop\work.txt")
  Case 'private-sample-B' (OutB "type $private")

  . "$PSScriptRoot\ci-windows-claude.ps1"
} catch { Case 'stopped' "$($_.Exception.Message) line $($_.InvocationInfo.ScriptLineNumber)"; throw } finally {
  Shot 'end'; StopClaude all; Get-Process nwlab -ErrorAction Ignore | Stop-Process -Force
  Remove-Item $private -ErrorAction Ignore
  Remove-LocalUser -SID $sid; $pw = $null
}
