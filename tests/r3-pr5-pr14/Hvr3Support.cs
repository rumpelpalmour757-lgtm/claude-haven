// Support types for two-account-update.ps1. Test code only.
using System;
using System.Collections.Concurrent;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Runtime.InteropServices;
using System.Security.AccessControl;
using System.Text;
using System.Threading;

// Reads a child's output without ever blocking the test: every read has a
// time limit, and the end of output is reported separately from a timeout.
public sealed class Hvr3Pipe
{
    public const string End = "\u0000END";
    private readonly BlockingCollection<string> lines = new BlockingCollection<string>();
    private readonly StringBuilder output = new StringBuilder();
    private readonly StringBuilder errors = new StringBuilder();

    public static Hvr3Pipe Attach(Process process, bool readOutput)
    {
        var pipe = new Hvr3Pipe();
        if (readOutput)
        {
            process.OutputDataReceived += (sender, e) =>
            {
                if (e.Data == null) { pipe.lines.CompleteAdding(); return; }
                lock (pipe.output) if (pipe.output.Length < 65536) pipe.output.AppendLine(e.Data);
                pipe.lines.Add(e.Data);
            };
            process.BeginOutputReadLine();
        }
        process.ErrorDataReceived += (sender, e) =>
        {
            if (e.Data == null) return;
            lock (pipe.errors) if (pipe.errors.Length < 65536) pipe.errors.AppendLine(e.Data);
        };
        process.BeginErrorReadLine();
        return pipe;
    }

    // The next line, End once the child closed its output, or null on timeout.
    public string Next(int milliseconds)
    {
        string line;
        if (lines.TryTake(out line, milliseconds)) return line;
        return lines.IsCompleted ? End : null;
    }

    public string Output { get { lock (output) return output.ToString(); } }
    public string Errors { get { lock (errors) return errors.ToString(); } }
}

public static class Hvr3Native
{
    [DllImport("user32.dll")] public static extern bool IsWindow(IntPtr window);
    [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr window);
    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr window, out uint processId);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] private static extern int InternalGetWindowText(IntPtr window, StringBuilder text, int length);

    public static string Title(IntPtr window)
    {
        var text = new StringBuilder(512);
        InternalGetWindowText(window, text, text.Capacity);
        return text.ToString();
    }

    public static uint Owner(IntPtr window)
    {
        uint processId;
        GetWindowThreadProcessId(window, out processId);
        return processId;
    }
}

// Watches the system temporary folder for compiler folders (cage-*) while the
// first account installs or updates. For each new folder it records the
// owner and DACL at once and asks the other account's probe to try to add a
// file. Folders that existed before the watch started are ignored.
public sealed class Hvr3TempWatcher : IDisposable
{
    private readonly string temporary;
    private readonly string probeDirectory;
    private readonly HashSet<string> before;
    private readonly ConcurrentDictionary<string, string> seen = new ConcurrentDictionary<string, string>(StringComparer.OrdinalIgnoreCase);
    private readonly FileSystemWatcher watcher;
    private readonly Thread poller;
    private volatile bool stopping;
    private int sequence;

    public Hvr3TempWatcher(string temporary, string probeDirectory)
    {
        this.temporary = temporary;
        this.probeDirectory = probeDirectory;
        before = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
        foreach (var path in Directory.EnumerateDirectories(temporary, "cage-*")) before.Add(Path.GetFileName(path));
        watcher = new FileSystemWatcher(temporary, "cage-*");
        watcher.NotifyFilter = NotifyFilters.DirectoryName;
        watcher.InternalBufferSize = 65536;
        watcher.Created += (sender, e) => Handle(e.FullPath);
        watcher.EnableRaisingEvents = true;
        poller = new Thread(Poll) { IsBackground = true };
        poller.Start();
    }

    public int PreexistingCount { get { return before.Count; } }

    private void Poll()
    {
        while (!stopping)
        {
            try { foreach (var path in Directory.EnumerateDirectories(temporary, "cage-*")) Handle(path); }
            catch (IOException) { }
            catch (UnauthorizedAccessException) { }
            Thread.Sleep(10);
        }
    }

    private void Handle(string path)
    {
        var name = Path.GetFileName(path);
        if (before.Contains(name) || !seen.TryAdd(name, "pending")) return;
        var id = Interlocked.Increment(ref sequence);
        var observed = DateTime.UtcNow.Ticks;
        try
        {
            var request = Path.Combine(probeDirectory, "req-" + id + ".tmp");
            File.WriteAllText(request, path);
            File.Move(request, Path.Combine(probeDirectory, "req-" + id + ".txt"));
        }
        catch (Exception) { }
        string sddl;
        try
        {
            var security = new DirectoryInfo(path).GetAccessControl(AccessControlSections.Owner | AccessControlSections.Access);
            sddl = security.GetSecurityDescriptorSddlForm(AccessControlSections.Owner | AccessControlSections.Access);
        }
        catch (Exception error) { sddl = "error:" + error.GetType().Name; }
        seen[name] = id + "|" + observed + "|" + sddl;
    }

    // name|probe id|observed ticks|SDDL or error
    public string[] Snapshot()
    {
        var result = new List<string>();
        foreach (var entry in seen) result.Add(entry.Key + "|" + entry.Value);
        return result.ToArray();
    }

    public void Dispose()
    {
        stopping = true;
        watcher.EnableRaisingEvents = false;
        watcher.Dispose();
        poller.Join(2000);
    }
}
