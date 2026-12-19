using System.ComponentModel;
using System.Diagnostics;
using System.Runtime.InteropServices;
using System.Security;
using System.Security.Cryptography;
using System.Security.Principal;
using Microsoft.Win32;
using Microsoft.Win32.SafeHandles;

namespace Cage.Windows;

internal static class UpdateRecovery
{
    public static string BackendPath(string backup) => Path.Combine(backup, "resources", "ncage.exe");

    // NSIS may reject an update or restore its original directory before it
    // exits. A started installer alone does not mean the App was replaced.
    public static bool OriginalIntact(string target, string backup)
    {
        try
        {
            if (File.Exists(target + ".cage-installation.json") || !Directory.Exists(target) || !Directory.Exists(backup)) return false;
            UpdatePolicy.PlainPath(target); UpdatePolicy.PlainPath(backup);
            if (!File.Exists(Path.Combine(backup, "NativeCage.exe")) || !File.Exists(Path.Combine(backup, "NativeCage.install-id"))) return false;
            foreach (var source in Directory.EnumerateFiles(backup, "*", SearchOption.AllDirectories))
            {
                var installed = Path.Combine(target, Path.GetRelativePath(backup, source));
                UpdatePolicy.PlainPath(source); UpdatePolicy.PlainPath(installed);
                using var before = File.OpenRead(source);
                using var after = File.OpenRead(installed);
                if (before.Length != after.Length || !SHA256.HashData(before).AsSpan().SequenceEqual(SHA256.HashData(after))) return false;
            }
            return true;
        }
        catch (IOException) { return false; }
        catch (UnauthorizedAccessException) { return false; }
    }

    internal static bool MatchesRegistration(string target, string candidateVersion, string? location, string? version) =>
        !string.IsNullOrWhiteSpace(location) && Path.IsPathFullyQualified(location) &&
        string.Equals(Path.TrimEndingDirectorySeparator(location), Path.TrimEndingDirectorySeparator(target), StringComparison.OrdinalIgnoreCase) &&
        string.Equals(version, candidateVersion, StringComparison.Ordinal);

    // NSIS writes the candidate's DisplayVersion before its first launch.
    // Reconcile it under the install lock after the old files are back. Do not
    // create a key or overwrite a different installation's registration.
    internal static void RestoreDisplayVersion(string target, string candidateVersion)
    {
        if (!OperatingSystem.IsWindows()) return;
        using var user = RegistryKey.OpenBaseKey(RegistryHive.CurrentUser, RegistryView.Registry64);
        using var registration = user.OpenSubKey(@"Software\Microsoft\Windows\CurrentVersion\Uninstall\NativeCage", writable: true);
        RestoreDisplayVersion(registration, target, candidateVersion,
            () => FileVersionInfo.GetVersionInfo(Path.Combine(target, "NativeCage.exe")).ProductVersion);
    }

    internal static void RestoreDisplayVersion(RegistryKey? registration, string target, string candidateVersion, Func<string?> restoredVersion)
    {
        if (!OperatingSystem.IsWindows()) return;
        if (registration == null || !MatchesRegistration(target, candidateVersion,
            registration.GetValue("InstallLocation") as string, registration.GetValue("DisplayVersion") as string)) return;
        var restored = restoredVersion();
        if (string.IsNullOrWhiteSpace(restored) || !UpdatePolicy.IsNewer(candidateVersion, restored))
            throw new IOException("无法确认已恢复的程序版本，Windows 卸载登记未修改。");
        registration.SetValue("DisplayVersion", restored, RegistryValueKind.String);
    }

    // The installed candidate may be unable to start. Use the existing backup's
    // verified controller to check the shared profile and stop any new process.
    public static async Task PrepareRollback(string backup, CancellationToken cancellation = default)
    {
        var (exit, result) = await Backend.JsonAt(BackendPath(backup), ["prepare-update", "--json", "--stop"], cancellation, Backend.UpdateStopDeadline);
        if (exit != 0 || result.Text("status") != "prepared")
            throw new IOException("旧版后台无法确认环境已停止，原应用备份已保留");
    }

    // A second start hands its window to the App already running and exits, so
    // the launched process need not be the one showing the candidate. An App
    // left running from the installation restarts the controller that rollback
    // stopped and holds program files open. Only its exact launcher path is
    // matched; other Cage installations keep running. Several Windows accounts
    // can run one shared program folder, and an elevated updater could stop
    // their windows too: only this account's processes in this Windows session
    // are stopped. Another account's App keeps running, and the wait for the
    // folder to come free then stops the rollback before any file moves.
    public static async Task<bool> StopInstalledApps(string target)
    {
        var launcher = Path.Combine(target, "NativeCage.exe");
        var stopped = false;
        foreach (var process in Process.GetProcessesByName(Path.GetFileNameWithoutExtension(launcher)))
            using (process)
            {
                if (!OwnedByCurrentUser(process) || !string.Equals(ImagePath(process), launcher, StringComparison.OrdinalIgnoreCase)) continue;
                try
                {
                    process.Kill(); stopped = true;
                    await process.WaitForExitAsync().WaitAsync(TimeSpan.FromSeconds(10));
                }
                catch (Exception error) when (error is Win32Exception or InvalidOperationException or TimeoutException) { }
            }
        return stopped;
    }

    // Rollback moves the installed program folders. Windows refuses to move a
    // folder while a process runs an image inside it, which would leave the
    // candidate half detached. Wait for the stopped controller's children.
    public static async Task WaitForInstalledProcesses(string target, TimeSpan timeout)
    {
        var prefix = Path.GetFullPath(target).TrimEnd(Path.DirectorySeparatorChar) + Path.DirectorySeparatorChar;
        var deadline = DateTime.UtcNow + timeout;
        while (RunningFrom(prefix) is { } running)
        {
            if (DateTime.UtcNow >= deadline)
                throw new IOException("新版 Claude Haven 的 " + running + " 仍在运行（也可能是其他 Windows 账号打开的），安装目录尚未改动。请退出所有账号中的 Claude Haven 后重试恢复");
            await Task.Delay(250);
        }
    }

    // Detach moves program folders even while a process runs an image inside
    // them, so a candidate started after the installation check runs from the
    // failed folder, where cleanup can neither delete nor move its files. Stop
    // it as before detach. One that keeps running leaves its unchanged program
    // files to the cleanup retention path rather than failing the rollback.
    public static async Task StopDetachedCandidate(string backup, string failed, TimeSpan timeout)
    {
        var prefix = Path.GetFullPath(failed).TrimEnd(Path.DirectorySeparatorChar) + Path.DirectorySeparatorChar;
        if (!await StopInstalledApps(failed) && RunningFrom(prefix) == null) return;
        try { await PrepareRollback(backup); }
        catch (Exception error) when (error is IOException or OperationCanceledException or Win32Exception or UnauthorizedAccessException) { }
        try { await WaitForInstalledProcesses(failed, timeout); }
        catch (IOException) { }
    }

    // NSIS refuses to start while an earlier transaction awaits recovery and
    // only reports exit code 2, which hides why the update cannot proceed.
    public static void EnsureNoPendingTransaction(string target)
    {
        var receipt = target + ".cage-installation.json";
        if (File.Exists(receipt))
            throw new IOException("上一次安装或更新尚未完成恢复，本次更新未开始，原应用未改动。请先处理 " + receipt + " 中记录的目录");
    }

    private static string? RunningFrom(string prefix)
    {
        foreach (var process in Process.GetProcesses())
            using (process)
                if (ImagePath(process) is { } path && path.StartsWith(prefix, StringComparison.OrdinalIgnoreCase))
                    return Path.GetFileName(path);
        return null;
    }

    [DllImport("advapi32.dll", SetLastError = true)]
    private static extern bool OpenProcessToken(SafeProcessHandle process, uint access, out SafeAccessTokenHandle token);

    // A process whose session or owner cannot be read is treated as another
    // account's: leaving it running only delays the rollback.
    internal static bool OwnedByCurrentUser(Process process)
    {
        if (!OperatingSystem.IsWindows()) return false;
        try
        {
            using var self = Process.GetCurrentProcess();
            if (process.SessionId != self.SessionId) return false;
            // Pin this process through Kill instead of looking it up by PID again.
            if (!OpenProcessToken(process.SafeHandle, 0x0008 /* TOKEN_QUERY */, out var token)) return false;
            using (token)
            {
                using var owner = new WindowsIdentity(token.DangerousGetHandle());
                using var current = WindowsIdentity.GetCurrent();
                return owner.User is { } user && current.User is { } me && user == me;
            }
        }
        catch (Exception error) when (error is Win32Exception or InvalidOperationException or ArgumentException or
                                      UnauthorizedAccessException or SecurityException or NotSupportedException) { return false; }
    }

    private static string? ImagePath(Process process)
    {
        try { return process.MainModule?.FileName; }
        catch (Exception error) when (error is Win32Exception or InvalidOperationException or NotSupportedException) { return null; }
    }

    public static void CleanupDirectory(string? path)
    {
        if (path == null) return;
        try { Directory.Delete(path, true); }
        catch (IOException) { }
        catch (UnauthorizedAccessException) { }
    }

    // This only runs after workbench acknowledgement. Cleanup failures leave
    // files for later removal and cannot change the installation result.
    public static void CleanupAfterSuccess(string backup, string download, string marker)
    {
        CleanupDirectory(backup);
        CleanupDirectory(download);
        try { File.Delete(marker); }
        catch (IOException) { }
        catch (UnauthorizedAccessException) { }
    }
}
