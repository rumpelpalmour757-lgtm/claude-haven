<#
Read-only window ownership observer (Windows PowerShell 5.1+).
Real device use, from A's desktop:
  .\observe.ps1 -BUser <local user name> -DelaySeconds 5 -Repeat 3
then click the window to be checked during the delay.
Prints roles only. It never prints user names, SIDs, window titles or full paths.
#>
param(
  [string]$BUser, [string]$ASid, [string]$BSid,
  [int]$DelaySeconds = 0, [int]$Repeat = 1,
  [string]$ProbePath, [string]$ListPath,
  [int]$ClickPid, [int]$ClosePid, [switch]$HideSetup, [switch]$EnvOnly, [string]$OutFile
)
$ErrorActionPreference = 'Stop'
if (-not ('Lv.Native' -as [type])) {
Add-Type -TypeDefinition @'
using System; using System.Text; using System.Collections.Generic; using System.Runtime.InteropServices;
namespace Lv {
public class Win { public long Hwnd; public int Pid; public uint Tid; public string Cls; public bool Visible; public bool Cloaked; public int W; public int H; public string Desktop; }
public class Proc { public string Sid; public string SidError; public long CreatedFileTime; public string Path; public int Session; public string Package; public bool? Elevated; }
public static class Native {
 [DllImport("user32.dll")] static extern IntPtr GetForegroundWindow();
 [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr h, out int pid);
 [DllImport("user32.dll", CharSet=CharSet.Unicode)] static extern int GetClassName(IntPtr h, StringBuilder s, int n);
 [DllImport("user32.dll")] static extern bool IsWindowVisible(IntPtr h);
 [DllImport("user32.dll")] static extern bool GetWindowRect(IntPtr h, out RECT r);
 [DllImport("user32.dll")] static extern IntPtr GetThreadDesktop(uint tid);
 [DllImport("user32.dll")] static extern IntPtr OpenInputDesktop(uint f, bool inh, uint acc);
 [DllImport("user32.dll")] static extern bool CloseDesktop(IntPtr h);
 [DllImport("user32.dll", SetLastError=true, CharSet=CharSet.Unicode)] static extern bool GetUserObjectInformation(IntPtr h, int idx, StringBuilder s, int n, out int need);
 [DllImport("user32.dll")] static extern bool EnumWindows(EnumProc cb, IntPtr l);
 [DllImport("user32.dll")] static extern IntPtr WindowFromPoint(POINT p);
 [DllImport("user32.dll")] static extern IntPtr GetAncestor(IntPtr h, uint f);
 [DllImport("user32.dll")] static extern bool SetCursorPos(int x, int y);
 [DllImport("user32.dll")] static extern void mouse_event(uint f, uint x, uint y, uint d, UIntPtr e);
 [DllImport("user32.dll")] static extern bool PostMessage(IntPtr h, uint m, IntPtr w, IntPtr l);
 [DllImport("user32.dll")] static extern bool SetWindowPos(IntPtr h, IntPtr a, int x, int y, int cx, int cy, uint f);
 [DllImport("dwmapi.dll")] static extern int DwmGetWindowAttribute(IntPtr h, int a, out int v, int n);
 [DllImport("kernel32.dll", SetLastError=true)] static extern IntPtr OpenProcess(uint a, bool i, int pid);
 [DllImport("kernel32.dll")] static extern bool CloseHandle(IntPtr h);
 [DllImport("kernel32.dll")] static extern bool ProcessIdToSessionId(int pid, out int s);
 [DllImport("kernel32.dll")] static extern int WTSGetActiveConsoleSessionId();
 [DllImport("kernel32.dll")] static extern bool GetProcessTimes(IntPtr h, out long c, out long e, out long k, out long u);
 [DllImport("kernel32.dll", CharSet=CharSet.Unicode)] static extern bool QueryFullProcessImageName(IntPtr h, int f, StringBuilder s, ref int n);
 [DllImport("kernel32.dll", CharSet=CharSet.Unicode)] static extern int GetPackageFullName(IntPtr h, ref int n, StringBuilder s);
 [DllImport("advapi32.dll", SetLastError=true)] static extern bool OpenProcessToken(IntPtr h, uint a, out IntPtr t);
 [DllImport("advapi32.dll", SetLastError=true)] static extern bool GetTokenInformation(IntPtr t, int c, IntPtr b, int n, out int need);
 [DllImport("advapi32.dll", CharSet=CharSet.Unicode)] static extern bool ConvertSidToStringSid(IntPtr sid, out IntPtr s);
 [DllImport("kernel32.dll")] static extern IntPtr LocalFree(IntPtr p);
 delegate bool EnumProc(IntPtr h, IntPtr l);
 [StructLayout(LayoutKind.Sequential)] struct RECT { public int L,T,R,B; }
 [StructLayout(LayoutKind.Sequential)] struct POINT { public int X,Y; }
 static string ObjName(IntPtr h){ if(h==IntPtr.Zero) return null; var s=new StringBuilder(256); int n; return GetUserObjectInformation(h,2,s,512,out n)?s.ToString():null; }
 public static string InputDesktop(){ var h=OpenInputDesktop(0,false,1); if(h==IntPtr.Zero) return null; try{return ObjName(h);} finally{CloseDesktop(h);} }
 public static int ConsoleSession(){ return WTSGetActiveConsoleSessionId(); }
 static Win Describe(IntPtr h){ if(h==IntPtr.Zero) return null; var w=new Win(); w.Hwnd=h.ToInt64(); w.Tid=GetWindowThreadProcessId(h,out w.Pid);
  var c=new StringBuilder(256); GetClassName(h,c,256); w.Cls=c.ToString(); w.Visible=IsWindowVisible(h); int k=0; DwmGetWindowAttribute(h,14,out k,4); w.Cloaked=k!=0;
  RECT r; if(GetWindowRect(h,out r)){w.W=r.R-r.L;w.H=r.B-r.T;} w.Desktop=ObjName(GetThreadDesktop(w.Tid)); return w; }
 public static Win Foreground(){ return Describe(GetForegroundWindow()); }
 public static Win AtCentre(long hwnd){ RECT r; if(!GetWindowRect(new IntPtr(hwnd),out r)) return null; var p=new POINT(); p.X=(r.L+r.R)/2; p.Y=(r.T+r.B)/2; return Describe(GetAncestor(WindowFromPoint(p),2)); }
 public static List<Win> TopLevel(int pid){ var l=new List<Win>(); EnumWindows(delegate(IntPtr h, IntPtr x){ int p; GetWindowThreadProcessId(h,out p); if(p==pid) l.Add(Describe(h)); return true;}, IntPtr.Zero); return l; }
 public static bool Real(Win w){ return w.Visible && !w.Cloaked && w.W>1 && w.H>1; }
 public static bool Click(int pid){ foreach(var w in TopLevel(pid)) if(Real(w)){ var h=new IntPtr(w.Hwnd);
   SetWindowPos(h,new IntPtr(-1),0,0,0,0,3); SetWindowPos(h,new IntPtr(-2),0,0,0,0,3);
   RECT r; GetWindowRect(h,out r); SetCursorPos((r.L+r.R)/2,(r.T+r.B)/2); System.Threading.Thread.Sleep(80); mouse_event(2,0,0,0,UIntPtr.Zero); mouse_event(4,0,0,0,UIntPtr.Zero); return true;} return false; }
 [DllImport("user32.dll")] static extern bool ShowWindow(IntPtr h, int c);
 public static bool HideForeground(){ return ShowWindow(GetForegroundWindow(),0); }
 public static int CloseWindows(int pid){ int n=0; foreach(var w in TopLevel(pid)) if(Real(w)){ PostMessage(new IntPtr(w.Hwnd),0x112,new IntPtr(0xF060),IntPtr.Zero); n++; } return n; }
 public static Proc Query(int pid){ var r=new Proc(); int s; r.Session=ProcessIdToSessionId(pid,out s)?s:-1; var h=OpenProcess(0x1000,false,pid);
  if(h==IntPtr.Zero){ r.SidError="open-process-"+Marshal.GetLastWin32Error(); return r; }
  try{ long c,e,k,u; if(GetProcessTimes(h,out c,out e,out k,out u)) r.CreatedFileTime=c;
   var sb=new StringBuilder(2048); int n=2048; if(QueryFullProcessImageName(h,0,sb,ref n)) r.Path=sb.ToString();
   n=1024; sb=new StringBuilder(1024); if(GetPackageFullName(h,ref n,sb)==0) r.Package=sb.ToString();
   IntPtr t; if(!OpenProcessToken(h,8,out t)){ r.SidError="open-token-"+Marshal.GetLastWin32Error(); return r; }
   try{ int need; GetTokenInformation(t,1,IntPtr.Zero,0,out need); var b=Marshal.AllocHGlobal(need);
    try{ if(GetTokenInformation(t,1,b,need,out need)){ IntPtr p; if(ConvertSidToStringSid(Marshal.ReadIntPtr(b),out p)){ r.Sid=Marshal.PtrToStringUni(p); LocalFree(p);} } } finally{ Marshal.FreeHGlobal(b);} 
    b=Marshal.AllocHGlobal(4); try{ if(GetTokenInformation(t,20,b,4,out need)) r.Elevated=Marshal.ReadInt32(b)!=0; } finally{ Marshal.FreeHGlobal(b);} 
   } finally{ CloseHandle(t);} 
  } finally{ CloseHandle(h);} return r; }
}}
'@
}
if (-not $ASid) { $ASid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value }
if (-not $BSid -and $BUser) { $BSid = (New-Object Security.Principal.NTAccount($env:COMPUTERNAME, $BUser)).Translate([Security.Principal.SecurityIdentifier]).Value }
function RoleOfSid($s) { if (-not $s) { 'unknown' } elseif ($s -eq $ASid) { 'A' } elseif ($BSid -and $s -eq $BSid) { 'B' } else { 'other' } }
function RoleOfName($n) { if (-not $n -or $n -match '^N/A') { return 'unknown' }
  try { RoleOfSid ((New-Object Security.Principal.NTAccount($n)).Translate([Security.Principal.SecurityIdentifier]).Value) } catch { 'unknown' } }
function Iso($ft) { if ($ft) { [DateTime]::FromFileTimeUtc($ft).ToString('o') } else { $null } }
function AppIdentity($p) {
  $r = [ordered]@{ file = $null; official = $false; signature = $null; packaged = [bool]$p.Package; isProbe = $false }
  if ($p.Path) {
    $r.file = [IO.Path]::GetFileName($p.Path)
    $r.isProbe = [bool]($ProbePath -and ($p.Path -ieq $ProbePath))
    try { $g = Get-AuthenticodeSignature -LiteralPath $p.Path; $r.signature = "$($g.Status)"
      # The publisher name has to be a whole CN/O value, not a substring.
      $r.official = ($g.Status -eq 'Valid') -and ($g.SignerCertificate.Subject -match '(^|, )O="?Anthropic, PBC"?(,|$)') } catch { $r.signature = 'unreadable' }
    # Packaged build: name and publisher hash as documented for the direct-download package.
    # A Store build has another identity, so it is only flagged for a manual check.
    if ($p.Package -and $p.Path -like "$env:ProgramFiles\WindowsApps\*") {
      if ($p.Package -match '^Claude_[\d.]+_\w+_[^_]*_pzs8sxrjxfjjc$') { $r.official = $true; $r.signature = 'package-family' }
      elseif ($p.Package -match '^AnthropicPBC\.Claude_') { $r.signature = 'store-package-check-by-hand' } }
  }; $r }
function Observe {
  # Sample first. Anything slow comes afterwards.
  $w = [Lv.Native]::Foreground(); $inp = [Lv.Native]::InputDesktop(); $at = [DateTime]::UtcNow.ToString('o')
  if (-not $w) { return [ordered]@{ at = $at; verdict = 'NO_FOREGROUND'; inputDesktop = $inp } }
  $c = [Lv.Native]::AtCentre($w.Hwnd); $p = [Lv.Native]::Query($w.Pid)
  $role = RoleOfSid $p.Sid
  $cim = 'unknown'; $cimCreated = $null
  try { $q = Get-CimInstance Win32_Process -Filter "ProcessId=$($w.Pid)"; $o = Invoke-CimMethod -InputObject $q -MethodName GetOwnerSid
    $cim = RoleOfSid $o.Sid; $cimCreated = $q.CreationDate.ToUniversalTime().ToString('o') } catch {}
  $tl = 'unknown'; $tlSession = $null
  try { $row = @(& tasklist.exe /v /fo csv /nh /fi "PID eq $($w.Pid)") | ConvertFrom-Csv -Header a,pid,c,session,e,f,user,h,i; $tl = RoleOfName $row.user; $tlSession = [int]$row.session } catch {}
  # A reused PID, or a window that changed while we looked, makes the sample unusable.
  $p2 = [Lv.Native]::Query($w.Pid); $same = $p2.CreatedFileTime -eq $p.CreatedFileTime -and $p.CreatedFileTime -ne 0
  $v = if ($w.Cls -eq 'ApplicationFrameWindow') { 'UNCLEAR_HOSTED' }
    elseif (-not $same) { 'UNCLEAR_PROCESS_CHANGED' }
    elseif ($role -eq 'unknown') { 'UNCLEAR_NO_RIGHTS' }
    elseif (($cim -ne 'unknown' -and $cim -ne $role) -or ($tl -ne 'unknown' -and $tl -ne $role)) { 'UNCLEAR_DISAGREE' }
    elseif ($cim -eq 'unknown' -and $tl -eq 'unknown') { 'UNCLEAR_NO_CROSSCHECK' }
    else { "OWNER_$role" }
  [ordered]@{ at = $at; verdict = $v; pid = $w.Pid; created = (Iso $p.CreatedFileTime); createdCim = $cimCreated
    roleToken = $role; tokenError = $p.SidError; roleCim = $cim; roleTasklist = $tl; elevated = $p.Elevated
    session = $p.Session; sessionTasklist = $tlSession; consoleSession = [Lv.Native]::ConsoleSession(); windowDesktop = $w.Desktop; inputDesktop = $inp
    visible = [Lv.Native]::Real($w); size = "$($w.W)x$($w.H)"; class = $w.Cls; topAtCentreSamePid = ($c -and $c.Pid -eq $w.Pid)
    app = (AppIdentity $p) } }
function ListByPath($path) {
  $n = [IO.Path]::GetFileNameWithoutExtension($path)
  @(Get-Process -Name $n -ErrorAction SilentlyContinue | ForEach-Object { $q = [Lv.Native]::Query($_.Id)
    if ($q.Path -ieq $path -or -not $q.Path) { [ordered]@{ pid = $_.Id; role = (RoleOfSid $q.Sid); created = (Iso $q.CreatedFileTime); session = $q.Session
      visibleWindows = @([Lv.Native]::TopLevel($_.Id) | Where-Object { [Lv.Native]::Real($_) }).Count } } }) }
if ($ClickPid) { $out = [Lv.Native]::Click($ClickPid) }
elseif ($ClosePid) { $out = [Lv.Native]::CloseWindows($ClosePid) }
elseif ($HideSetup) { # First-run setup screen of a fresh hosted Windows 11. Hidden, not ended.
  $w = [Lv.Native]::Foreground(); $f = if ($w) { [IO.Path]::GetFileName([Lv.Native]::Query($w.Pid).Path) }
  $out = [ordered]@{ found = ($f -eq "WWAHost.exe"); hidden = $false }; if ($out.found) { $null = [Lv.Native]::HideForeground(); Start-Sleep 1; $n = [Lv.Native]::Foreground(); $out.hidden = (-not $n -or $n.Hwnd -ne $w.Hwnd) } }
elseif ($ListPath) { $out = @(ListByPath $ListPath) }
elseif ($EnvOnly) { $me = [Lv.Native]::Query($PID); $os = Get-CimInstance Win32_OperatingSystem
  $out = [ordered]@{ os = $os.Caption; build = $os.BuildNumber; arch = $env:PROCESSOR_ARCHITECTURE; productType = $os.ProductType; session = $me.Session; consoleSession = [Lv.Native]::ConsoleSession(); inputDesktop = [Lv.Native]::InputDesktop(); interactive = [Environment]::UserInteractive; elevated = $me.Elevated } }
else { $out = @(1..$Repeat | ForEach-Object { if ($DelaySeconds) { Start-Sleep $DelaySeconds }; Observe }) }
$json = ConvertTo-Json -InputObject $out -Depth 6
if ($OutFile) { [IO.File]::WriteAllText($OutFile, $json) } else { $json }
