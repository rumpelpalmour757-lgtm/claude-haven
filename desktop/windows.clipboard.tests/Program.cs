using System.ComponentModel;
using System.Runtime.InteropServices;
using System.Text.Json;
using Cage.Windows;

// This is a separate executable. A station, not a desktop alone, owns the
// clipboard. Never open any clipboard until our fresh station is verified.
internal static class Program
{
    private const uint CreateOnly = 1, GenericAll = 0x10000000;
    private const uint ObjectName = 2, UnicodeText = 13;

    [DllImport("user32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern nint CreateWindowStation(string name, uint flags, uint access, nint security);
    [DllImport("user32.dll", SetLastError = true)]
    private static extern bool SetProcessWindowStation(nint station);
    [DllImport("user32.dll")]
    private static extern nint GetProcessWindowStation();
    [DllImport("user32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern nint CreateDesktop(string name, nint device, nint mode, uint flags, uint access, nint security);
    [DllImport("user32.dll", SetLastError = true)]
    private static extern bool SetThreadDesktop(nint desktop);
    [DllImport("user32.dll")]
    private static extern nint GetThreadDesktop(uint thread);
    [DllImport("kernel32.dll")]
    private static extern uint GetCurrentThreadId();
    [DllImport("user32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool GetUserObjectInformation(nint obj, uint index, [Out] byte[] data, uint length, out uint needed);
    [DllImport("user32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern nint CreateWindowEx(uint ex, string cls, string title, uint style, int x, int y,
        int width, int height, nint parent, nint menu, nint instance, nint param);
    [DllImport("user32.dll")]
    private static extern bool DestroyWindow(nint window);
    [DllImport("user32.dll", SetLastError = true)]
    private static extern uint EnumClipboardFormats(uint format);
    [DllImport("user32.dll")]
    private static extern bool IsClipboardFormatAvailable(uint format);

    private static void VerifyName(nint obj, string expected)
    {
        var data = new byte[512];
        if (!GetUserObjectInformation(obj, ObjectName, data, (uint)data.Length, out uint size))
            throw new Win32Exception();
        if (size < 2 || size > data.Length ||
            !System.Text.Encoding.Unicode.GetString(data, 0, (int)size - 2).Equals(expected, StringComparison.OrdinalIgnoreCase))
            throw new InvalidOperationException("Private window station or desktop not active");
    }

    private static void RequireEmpty(WindowsPrivateClipboard clipboard, nint window, int round)
    {
        if (!clipboard.Open(window)) throw new Exception($"Round {round}: cannot verify empty clipboard");
        try
        {
            // Enum returns zero for both an empty clipboard and a failure.
            // .NET clears last-error before a SetLastError=true P/Invoke.
            if (EnumClipboardFormats(0) != 0 || Marshal.GetLastPInvokeError() != 0)
                throw new Exception($"Round {round}: clipboard not verified empty");
        }
        finally { clipboard.Close(); }
    }

    private static uint VerifyPrivate(WindowsPrivateClipboard observer, nint owner, int round)
    {
        var revision = observer.Revision;
        if (revision == 0 || observer.Owner != owner || !IsClipboardFormatAvailable(UnicodeText))
            throw new Exception($"Round {round}: clipboard owner, revision or text format missing");
        // Only inspect the policy DWORDs written in this process. Never request
        // text data or report a clipboard payload, even on the test station.
        foreach (string flag in new[] { ClipboardPrivacy.Private, ClipboardPrivacy.Exclude, ClipboardPrivacy.History, ClipboardPrivacy.Cloud })
            if (!observer.Has(flag) || !observer.OptedOut(flag))
                throw new Exception($"Round {round}: missing or disabled privacy flag");
        if (observer.Revision != revision) throw new Exception($"Round {round}: unstable ownership");
        return revision;
    }

    private static void Main(string[] args)
    {
        if (args is not ["--private-station"] || !OperatingSystem.IsWindows() ||
            Environment.GetEnvironmentVariable("GITHUB_ACTIONS") != "true" ||
            Environment.GetEnvironmentVariable("RUNNER_ENVIRONMENT") != "github-hosted" ||
            Environment.GetEnvironmentVariable("RUNNER_OS") != "Windows")
            throw new InvalidOperationException("Only supported on disposable GitHub hosted Windows runners");

        string stationName = "HavenTest" + Guid.NewGuid().ToString("N");
        string desktopName = "Desk" + Guid.NewGuid().ToString("N");
        var station = CreateWindowStation(stationName, CreateOnly, GenericAll, 0);
        if (station == 0 || !SetProcessWindowStation(station)) throw new Win32Exception();
        VerifyName(GetProcessWindowStation(), stationName);
        var desktop = CreateDesktop(desktopName, 0, 0, 0, GenericAll, 0);
        if (desktop == 0 || !SetThreadDesktop(desktop)) throw new Win32Exception();
        VerifyName(GetThreadDesktop(GetCurrentThreadId()), desktopName);
        nint[] windows = new nint[2];
        try
        {
            for (int i = 0; i < windows.Length; i++)
            {
                windows[i] = CreateWindowEx(0, "STATIC", "", 0, 0, 0, 1, 1, 0, 0, 0, 0);
                if (windows[i] == 0) throw new Win32Exception();
            }
            if (windows[0] == windows[1]) throw new Exception("Duplicate window handles");
            VerifyName(GetProcessWindowStation(), stationName);
            VerifyName(GetThreadDesktop(GetCurrentThreadId()), desktopName);
            Run(windows);
        }
        finally
        {
            foreach (var window in windows)
                if (window != 0) DestroyWindow(window);
            // The isolated process exits on its own station and desktop. The
            // OS closes the assigned handles. Do not switch back to WinSta0.
        }
    }

    private static void Run(nint[] windows)
    {
        var clips = new[] { new WindowsPrivateClipboard(), new WindowsPrivateClipboard() };
        var policies = new[] { new ClipboardPrivacy(clips[0]), new ClipboardPrivacy(clips[1]) };
        int[] to = [0, 0];
        int preserved = 0, expired = 0;
        const int rounds = 1000;
        long ttl = ClipboardPrivacy.LifetimeSeconds * 1000L;
        RequireEmpty(clips[0], windows[0], 0);
        for (int step = 1; step <= rounds; ++step)
        {
            int old = step % 2, next = 1 - old;
            long now = step * (ttl + 1000);
            policies[old].Copy(windows[old], "synthetic-old", true, now);
            var prior = VerifyPrivate(clips[next], windows[old], step);
            policies[next].Copy(windows[next], "synthetic-new", true, now + 100);
            var fresh = VerifyPrivate(clips[old], windows[next], step);
            if (prior == fresh || !policies[old].Expire(now + ttl) ||
                VerifyPrivate(clips[old], windows[next], step) != fresh)
                throw new Exception($"Round {step}: stale expiration changed the new owner's copy");
            preserved++;
            if (policies[next].Expire(now + ttl + 99) || clips[next].Revision != fresh ||
                !policies[next].Expire(now + ttl + 100) || clips[next].Revision == fresh)
                throw new Exception($"Round {step}: expiry deadline mismatch");
            RequireEmpty(clips[next], windows[next], step);
            expired++;
            to[next]++;
        }
        Console.WriteLine("HAVEN_WINCLIP " + JsonSerializer.Serialize(new {
            rounds, toA = to[0], toB = to[1], preserved, expired,
            scope = "private Win32 station, two real hidden HWNDs in one process, synthetic payloads",
            clock = "injected milliseconds", foregroundTested = false, textRead = false
        }));
    }
}
