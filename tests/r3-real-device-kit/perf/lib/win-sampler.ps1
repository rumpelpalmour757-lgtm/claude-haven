#requires -Version 7.0
# Process sampler for the R3 harness. Reads one command per line on stdin and
# answers one JSON line: every process with its parent, image path, CPU time,
# working set, peak working set, private bytes, handles and threads. Handles of
# processes seen earlier stay open, so the final CPU time of a process that has
# exited is still reported once (with exited = 1). Read-only: it opens processes
# with PROCESS_QUERY_LIMITED_INFORMATION | SYNCHRONIZE and changes nothing.
$ErrorActionPreference = 'Stop'
$source = @'
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Text;
public static class HavenSampler {
  [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
  struct ENTRY { public uint dwSize; public uint cntUsage; public uint pid; public IntPtr heap; public uint module; public uint threads; public uint ppid; public int pri; public uint flags; [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 260)] public string exe; }
  [StructLayout(LayoutKind.Sequential)]
  struct PMC { public uint cb; public uint faults; public UIntPtr peakWs; public UIntPtr ws; public UIntPtr a; public UIntPtr b; public UIntPtr c; public UIntPtr d; public UIntPtr pagefile; public UIntPtr peakPagefile; }
  [DllImport("kernel32.dll", SetLastError = true)] static extern IntPtr CreateToolhelp32Snapshot(uint flags, uint pid);
  [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)] static extern bool Process32FirstW(IntPtr snap, ref ENTRY e);
  [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)] static extern bool Process32NextW(IntPtr snap, ref ENTRY e);
  [DllImport("kernel32.dll", SetLastError = true)] static extern bool CloseHandle(IntPtr h);
  [DllImport("kernel32.dll", SetLastError = true)] static extern IntPtr OpenProcess(uint access, bool inherit, uint pid);
  [DllImport("kernel32.dll", SetLastError = true)] static extern bool GetProcessTimes(IntPtr h, out long created, out long exited, out long kernel, out long user);
  [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)] static extern bool QueryFullProcessImageNameW(IntPtr h, uint flags, StringBuilder name, ref uint size);
  [DllImport("kernel32.dll", SetLastError = true)] static extern bool GetProcessHandleCount(IntPtr h, out uint count);
  [DllImport("kernel32.dll", SetLastError = true)] static extern uint WaitForSingleObject(IntPtr h, uint ms);
  [DllImport("psapi.dll", SetLastError = true)] static extern bool GetProcessMemoryInfo(IntPtr h, out PMC pmc, uint cb);
  class Held { public IntPtr h; public long created; public string path; public uint ppid; public string name; public long peakWs; public long ws; public long priv; public long handles; public uint threads; }
  static readonly Dictionary<uint, Held> held = new Dictionary<uint, Held>();
  static readonly HashSet<string> dead = new HashSet<string>();
  static string Esc(string s) { return s == null ? "" : s.Replace("\\", "\\\\").Replace("\"", "\\\""); }
  static void Emit(StringBuilder o, uint pid, Held x, bool exited) {
    long c, e, k, u; long cpu = -1;
    if (x.h != IntPtr.Zero && GetProcessTimes(x.h, out c, out e, out k, out u)) cpu = (k + u) / 10000;
    if (o.Length > 1) o.Append(',');
    o.Append('[').Append(pid).Append(',').Append(x.ppid).Append(",\"").Append(Esc(x.name)).Append("\",\"").Append(Esc(x.path)).Append("\",")
     .Append(x.created).Append(',').Append(cpu).Append(',').Append(x.ws / 1024).Append(',').Append(x.peakWs / 1024).Append(',')
     .Append(x.priv / 1024).Append(',').Append(x.handles).Append(',').Append(x.threads).Append(',').Append(exited ? 1 : 0).Append(']');
  }
  public static string Snapshot() {
    var seen = new HashSet<uint>();
    var o = new StringBuilder("[");
    IntPtr snap = CreateToolhelp32Snapshot(2, 0);
    if (snap == new IntPtr(-1)) return "[]";
    try {
      var e = new ENTRY(); e.dwSize = (uint)Marshal.SizeOf(typeof(ENTRY));
      for (bool ok = Process32FirstW(snap, ref e); ok; ok = Process32NextW(snap, ref e)) {
        uint pid = e.pid; if (pid == 0) continue;
        Held x;
        IntPtr h = IntPtr.Zero;
        if (held.TryGetValue(pid, out x)) {
          // A held handle keeps the PID from being reused; without one, a
          // different image name means a new process under the same PID.
          if (x.h != IntPtr.Zero && WaitForSingleObject(x.h, 0) == 0) { Emit(o, pid, x, true); dead.Add(pid + ":" + x.created); CloseHandle(x.h); held.Remove(pid); x = null; }
          else if (x.h == IntPtr.Zero && x.name != e.exe) { Emit(o, pid, x, true); held.Remove(pid); x = null; }
        }
        if (x == null) {
          h = OpenProcess(0x1000 | 0x00100000, false, pid);
          x = new Held { h = h, ppid = e.ppid, name = e.exe };
          if (h != IntPtr.Zero) {
            long c, ex, k, u; if (GetProcessTimes(h, out c, out ex, out k, out u)) x.created = c / 10000 - 11644473600000;
            // An exited process can stay listed while others hold it open.
            if (dead.Contains(pid + ":" + x.created) || WaitForSingleObject(h, 0) == 0) { CloseHandle(h); continue; }
            var sb = new StringBuilder(1024); uint size = 1024;
            if (QueryFullProcessImageNameW(h, 0, sb, ref size)) x.path = sb.ToString();
          }
          held[pid] = x;
        }
        x.threads = e.threads;
        seen.Add(pid);
        if (x.h != IntPtr.Zero) {
          PMC m; if (GetProcessMemoryInfo(x.h, out m, (uint)Marshal.SizeOf(typeof(PMC)))) { x.ws = (long)m.ws; x.peakWs = (long)m.peakWs; x.priv = (long)m.pagefile; }
          uint hc; if (GetProcessHandleCount(x.h, out hc)) x.handles = hc;
        }
        Emit(o, pid, x, false);
      }
    } finally { CloseHandle(snap); }
    var gone = new List<uint>();
    foreach (var kv in held) if (!seen.Contains(kv.Key)) gone.Add(kv.Key);
    foreach (var pid in gone) { var x = held[pid]; Emit(o, pid, x, true); if (x.h != IntPtr.Zero) CloseHandle(x.h); held.Remove(pid); }
    o.Append(']');
    return o.ToString();
  }
}
'@
Add-Type -TypeDefinition $source -Language CSharp -IgnoreWarnings
[Console]::Out.WriteLine('ready')
while ($null -ne ($line = [Console]::In.ReadLine())) {
    if ($line -eq 'q') { break }
    if ($line.StartsWith('w ') -or $line.StartsWith('c ')) {
        # Window check of one process: alive, has a main window, answers
        # window messages (Process.Responding uses SendMessageTimeout). 'c'
        # also asks the window to close, like the title-bar close button.
        $o = @{ alive = $false }
        try {
            $p = [Diagnostics.Process]::GetProcessById([int]$line.Substring(2))
            $p.Refresh()
            $o = @{ alive = -not $p.HasExited; window = ($p.MainWindowHandle -ne [IntPtr]::Zero); responding = $p.Responding; titled = ($p.MainWindowTitle.Length -gt 0) }
            if ($line.StartsWith('c ')) { $o.closeSent = $p.CloseMainWindow() }
        } catch { }
        [Console]::Out.WriteLine(($o | ConvertTo-Json -Compress))
        continue
    }
    if ($line.StartsWith('a ')) {
        # What a process was started to do: only plain words and flags from
        # its command line (no paths, addresses, tokens or values).
        $o = @{ args = @() }
        try {
            $c = (Get-CimInstance Win32_Process -Filter ("ProcessId = " + [int]$line.Substring(2)) -ErrorAction Stop).CommandLine
            if ($c) {
                $rest = if ($c.StartsWith('"')) { $c.Substring($c.IndexOf('"', 1) + 1) } else { $i = $c.IndexOf(' '); if ($i -lt 0) { '' } else { $c.Substring($i) } }
                $o.args = @(($rest -split '\s+') | Where-Object { $_ -cmatch '^(--?)?[a-z][a-z0-9-]{0,30}$' } | Select-Object -First 4)
            }
        } catch { }
        [Console]::Out.WriteLine(($o | ConvertTo-Json -Compress))
        continue
    }
    [Console]::Out.WriteLine([HavenSampler]::Snapshot())
}
