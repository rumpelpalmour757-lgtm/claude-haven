using System.IO.Pipes;
using System.Security.Cryptography;
using System.Security.Principal;
using System.Text;
using System.Text.Json;
using System.Runtime.InteropServices;

namespace Cage.Windows;

internal static class Program
{
    public static string? SmokeOutput { get; private set; }
    internal static string? QueueAddress { get; private set; }
    [STAThread]
    private static int Main(string[] args)
    {
        QueueAddress = AccountPipe.TakeAddress();
        if (args is ["--install-update"]) return UpdateInstaller.Run().GetAwaiter().GetResult();
        if (args is ["--cli-update"])
        {
            try
            {
                var profileKey = InstanceKey();
                using var cliMutex = new Mutex(true, @"Local\NativeCage-" + profileKey, out bool ownsDesktop);
                return CliUpdatePipe.Start(profileKey, ownsDesktop).GetAwaiter().GetResult();
            }
            catch (Exception error) { return CliUpdate.Failure(Console.OpenStandardOutput(), error.Message).GetAwaiter().GetResult(); }
        }
        if (args is ["--smoke-test", var output] && Path.IsPathFullyQualified(output))
        {
            SmokeOutput = output;
            if (File.Exists(output)) File.Delete(output);
        }
        else if (args.Length != 0) return 2;
        // Exit before starting anything from this folder, including the backend
        // that supplies translations: a dialog would also keep this image busy.
        // The update helper opens the installed version when it finishes.
        if (UpdateInstaller.InstallationInProgress(AppContext.BaseDirectory.TrimEnd(Path.DirectorySeparatorChar),
                Guid.TryParse(Environment.GetEnvironmentVariable("CAGE_UPDATE_CONFIRMATION"), out _)))
            return SmokeOutput == null ? 0 : 3;
        AppDomain.CurrentDomain.UnhandledException += (_, e) => Backend.Report(e.ExceptionObject is Exception error ? error.ToString() : "Unhandled native exception").GetAwaiter().GetResult();
        Application.ThreadException += (_, e) => {
            Backend.Report(e.Exception.ToString()).GetAwaiter().GetResult();
            using var dialog = new ThreadExceptionDialog(e.Exception);
            if (dialog.ShowDialog() == DialogResult.Abort) Application.Exit();
        };
        TaskScheduler.UnobservedTaskException += (_, e) => _ = Backend.Report(e.Exception.ToString());
        ApplicationConfiguration.Initialize();
        AccountEnvironment? workspace;
        try { workspace = AccountEnvironments.Local.Current(Backend.Root); }
        catch (Exception error)
        {
            MessageBox.Show(error.Message, InterfaceLanguage.DisplayName);
            return 1; // Never start the default or a damaged profile instead.
        }
        InterfaceLanguage.Refresh().GetAwaiter().GetResult();
        var architecture = RuntimeInformation.OSArchitecture;
        var minimumBuild = architecture switch
        {
            Architecture.X64 => 19045,
            Architecture.Arm64 => 26100,
            _ => int.MaxValue,
        };
        if (RuntimeInformation.ProcessArchitecture != architecture || Environment.OSVersion.Version.Build < minimumBuild)
        {
            if (SmokeOutput == null)
                MessageBox.Show(InterfaceLanguage.Text("Cage 需要匹配的原生 Windows 架构。x64 需要 Windows 10 22H2 或更高版本，ARM64 需要 Windows 11 24H2 或更高版本。"), InterfaceLanguage.DisplayName);
            return 1;
        }
        var key = InstanceKey();
        using var mutex = new Mutex(true, @"Local\NativeCage-" + key, out var owner);
        var desktopMarker = SingleInstance.DesktopMarker(key, SingleInstance.CurrentDesktop());
        if (!owner)
        {
            if (SmokeOutput != null) return 3;
            var here = Mutex.TryOpenExisting(desktopMarker, out var marker);
            marker?.Dispose();
            try
            {
                SingleInstance.Signal(key, SingleInstance.Request(here));
                if (!here)
                {
                    // The other instance closes its window and exits. Its
                    // mutex then passes to this launch, which opens here.
                    try { owner = mutex.WaitOne(TimeSpan.FromSeconds(15)); }
                    catch (AbandonedMutexException) { owner = true; }
                    if (!owner) MessageBox.Show(InterfaceLanguage.Text("Cage 已在运行，但窗口暂时无法唤起。请从任务栏打开 Cage。"), InterfaceLanguage.DisplayName);
                }
            }
            // CurrentUserOnly rejects a pipe whose owner is the other elevation's
            // default owner (the user or Administrators) with UnauthorizedAccessException.
            catch (Exception error) when (error is IOException or UnauthorizedAccessException)
            {
                MessageBox.Show(InterfaceLanguage.Text("Cage 已在运行，但窗口暂时无法唤起。请从任务栏打开 Cage。"), InterfaceLanguage.DisplayName);
            }
            catch (TimeoutException) { MessageBox.Show(InterfaceLanguage.Text("Cage 正在启动，请稍候。"), InterfaceLanguage.DisplayName); }
            if (!owner) return 0;
        }
        // Held, never locked: its existence tells a later launch that this
        // instance's window is on the same desktop.
        using var onThisDesktop = new Mutex(false, desktopMarker);
        // The ordinary launcher stays open. Do not kill another environment
        // (or replay its pending GUI commands) in order to switch accounts.
        using var exclusive = workspace == null ? null : new Mutex(false, @"Local\NativeCage-AccountWindow-" + WindowsIdentity.GetCurrent().User?.Value);
        if (exclusive != null)
        {
            try
            {
                if (!exclusive.WaitOne(0))
                {
                    MessageBox.Show("请在另一个独立窗口中保存工作并停止环境后退出，再打开此环境。", InterfaceLanguage.DisplayName);
                    return 1;
                }
            }
            catch (AbandonedMutexException) { /* Previous GUI exited unexpectedly. */ }
        }
        try { return RunWindow(workspace, key); }
        finally { exclusive?.ReleaseMutex(); }
    }

    private static int RunWindow(AccountEnvironment? workspace, string key)
    {
        using var form = new MainWindow(workspace);
        using var cancellation = new CancellationTokenSource();
        _ = Task.Run(() => SingleInstance.Serve(key,
            () => { if (form.IsHandleCreated) form.BeginInvoke(form.RestoreWindow); },
            () => { if (form.IsHandleCreated) form.BeginInvoke(form.HandOver); },
            cancellation.Token));
        // The wake pipe remains available while a terminal downloads an update.
        form.Shown += (_, _) => _ = Task.Run(() => CliUpdatePipe.Serve(key, form.RunCLIUpdate, cancellation.Token));
        Application.Run(form); cancellation.Cancel();
        if (SmokeOutput == null) return 0;
        try
        {
            using var report = JsonDocument.Parse(File.ReadAllText(SmokeOutput));
            return report.RootElement.TryGetProperty("success", out var success) && success.ValueKind == JsonValueKind.True ? 0 : 1;
        }
        catch (Exception error) when (error is IOException or UnauthorizedAccessException or JsonException) { return 1; }
    }

    private static string InstanceKey()
    {
        var sid = WindowsIdentity.GetCurrent().User?.Value ?? Environment.UserName;
        return Convert.ToHexString(SHA256.HashData(Encoding.UTF8.GetBytes(sid + "\0" + Path.GetFullPath(Backend.Root).TrimEnd(Path.DirectorySeparatorChar).ToUpperInvariant())))[..24];
    }
}
