using System.IO.Pipes;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;

namespace Cage.Windows;

// One desktop window per user and profile. Its mutex and wake pipe are shared
// by the whole logon session, but a session can hold several Win32 desktops
// (an automation sandbox creates its own), and a window on another desktop
// cannot be shown on this one. A launch therefore asks an instance on the
// same desktop to show its window, and one on another desktop to close its
// window so the launch can open one here (#1512).
internal static class SingleInstance
{
    // Show the window. The only request earlier versions send.
    internal const byte Wake = 1;
    // Close the window; the control service and the environment keep running.
    internal const byte HandOver = 2;

    [DllImport("user32.dll")] private static extern IntPtr GetProcessWindowStation();
    [DllImport("user32.dll")] private static extern IntPtr GetThreadDesktop(int thread);
    [DllImport("kernel32.dll")] private static extern int GetCurrentThreadId();
    [DllImport("user32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool GetUserObjectInformationW(IntPtr handle, int index, [Out] char[] name, int bytes, out int needed);
    [DllImport("user32.dll")] private static extern bool AllowSetForegroundWindow(int process);

    private static string ObjectName(IntPtr handle)
    {
        const int UOI_NAME = 2;
        var name = new char[256];
        if (handle == IntPtr.Zero || !GetUserObjectInformationW(handle, UOI_NAME, name, name.Length * sizeof(char), out _)) return "";
        var end = Array.IndexOf(name, '\0');
        return new string(name, 0, end < 0 ? name.Length : end);
    }

    // The window station and desktop the calling thread draws on, such as
    // WinSta0\Default. Empty when Windows does not say: every instance then
    // counts as being on the same desktop, as before.
    internal static string CurrentDesktop()
    {
        var station = ObjectName(GetProcessWindowStation());
        var desktop = ObjectName(GetThreadDesktop(GetCurrentThreadId()));
        return station.Length == 0 || desktop.Length == 0 ? "" : station + "\\" + desktop;
    }

    // Named object the running instance keeps open to say which desktop its
    // window is on. Object names are case-insensitive, and so is this one.
    internal static string DesktopMarker(string key, string desktop) =>
        @"Local\NativeCage-" + key + "-" + Convert.ToHexString(SHA256.HashData(Encoding.UTF8.GetBytes(desktop.ToUpperInvariant())))[..16];

    // What a launch that found another instance asks of it.
    internal static byte Request(bool instanceOnThisDesktop) => instanceOnThisDesktop ? Wake : HandOver;

    internal static void Signal(string key, byte request)
    {
        using var client = new NamedPipeClientStream(".", "NativeCage-" + key, PipeDirection.Out, PipeOptions.CurrentUserOnly);
        client.Connect(3000);
        // Only the process the user just started may bring another to the front.
        if (request == Wake && CliUpdatePipe.GetNamedPipeServerProcessId(client.SafePipeHandle, out int server))
            AllowSetForegroundWindow(server);
        client.WriteByte(request);
    }

    internal static async Task Serve(string key, Action wake, Action handOver, CancellationToken lifetime)
    {
        while (!lifetime.IsCancellationRequested)
        {
            try
            {
                await using var pipe = new NamedPipeServerStream("NativeCage-" + key, PipeDirection.In, 1,
                    PipeTransmissionMode.Byte, PipeOptions.Asynchronous | PipeOptions.CurrentUserOnly);
                await pipe.WaitForConnectionAsync(lifetime);
                var data = new byte[1];
                using var readLimit = CancellationTokenSource.CreateLinkedTokenSource(lifetime);
                readLimit.CancelAfter(TimeSpan.FromSeconds(2));
                if (await pipe.ReadAsync(data, readLimit.Token) != 1) continue;
                if (data[0] == Wake) wake();
                else if (data[0] == HandOver && IsSameExecutablePeer(pipe)) handOver();
            }
            catch (OperationCanceledException) when (lifetime.IsCancellationRequested) { break; }
            catch (OperationCanceledException) { /* Stalled client timed out; keep serving. */ }
            catch (IOException) { }
        }
    }

    private static bool IsSameExecutablePeer(NamedPipeServerStream pipe)
    {
        if (!OperatingSystem.IsWindows() || string.IsNullOrEmpty(Environment.ProcessPath)) return true;
        if (!CliUpdatePipe.GetNamedPipeClientProcessId(pipe.SafePipeHandle, out int peer)) return false;
        try
        {
            _ = UpdateProcess.Identify(peer, Environment.ProcessPath);
            return true;
        }
        catch (Exception) { return false; }
    }
}
