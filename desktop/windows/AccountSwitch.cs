using System.Diagnostics;
using System.Text.Json;

namespace Cage.Windows;

internal sealed partial class MainWindow
{
    private readonly AccountWindows<DesktopWindow> openAccounts = new();
    private bool ManagedAccount => workspace != null && Program.QueueAddress != null && Program.SmokeOutput == null;
    private long pageEpoch;
    private string? grantedFolder;
    private string? lastAccountFailure;
    private TaskCompletionSource<string>? accountReply;
    private string? requestKey, requestOp, childConnection;

    private void InvalidateAccountPage()
    {
        pageEpoch++;
        shortcuts.Clear();
        grantedFolder = null;
        accountReply?.TrySetResult("unknown");
        childConnection = null;
    }

    private async Task VerifyLauncher(string generation)
    {
        RequireLauncher();
        var epoch = pageEpoch;
        var core = web.CoreWebView2;
        if (core == null || !UpdatePolicy.IsWorkbench(core.Source, expectedPort) || new Uri(core.Source).AbsolutePath != "/")
            throw new InvalidOperationException();
        await AccountEnvironmentShortcuts.RequireLocalUnlock(generation,
            args => Backend.Json(args, lifetime.Token, TimeSpan.FromSeconds(12), 4 << 20));
        RequireLauncher();
        if (epoch != pageEpoch || core != web.CoreWebView2) throw new InvalidOperationException();
    }

    private sealed class DesktopWindow(Process process, AccountPipe pipe, string instanceKey, CancellationToken token)
    {
        internal readonly AccountQueue Idle = new();
        internal readonly SemaphoreSlim IO = new(1, 1);
        internal bool Closed { get; set; }
        internal bool Connected;
        internal bool Activated;
        internal bool Available => Connected && !Idle.Stopping && !process.HasExited;
        internal long Revision { get; private set; }
        internal void Touched()
        {
            Revision++;
            if (!Idle.Stopping) Idle.Deferred();
        }

        // Wake uses the profile's existing signal, independent of the activity
        // stream. Even a slow status request cannot hold up switching windows.
        internal async Task Wake()
        {
            if (process.HasExited || Idle.Stopping) throw new InvalidOperationException();
            Touched();
            int pid = process.Id;
            await Task.Run(() => SingleInstance.Signal(instanceKey, SingleInstance.Wake, pid), token);
        }

        internal async Task<string> Request(string verb, string? directory = null, Rectangle? bounds = null)
        {
            using var timeout = CancellationTokenSource.CreateLinkedTokenSource(token);
            timeout.CancelAfter(TimeSpan.FromMinutes(verb is "stop-hidden" or "project" ? 6 : 2));
            try
            {
                await pipe.Send(verb, timeout.Token);
                if (directory != null) await pipe.SendWorkspace(directory, timeout.Token);
                if (bounds != null) await pipe.SendBounds(bounds.Value, timeout.Token);
                return await pipe.Read(timeout.Token);
            }
            catch
            {
                Connected = false;
                pipe.Dispose(); // A partial frame may never be reused for another operation.
                throw;
            }
        }
    }

    private object AccountStatus()
    {
        var windows = shortcuts.OpenWindows(a => {
            var window = openAccounts.Find(a);
            if (window == null) return null;
            var phase = window.Idle.Stopping ? "stopping" : window.Activated ? "active" : "starting";
            return (phase, window.Idle.KeepRunning);
        });
        return new { phase = lastAccountFailure == null ? "idle" : "failed", message = lastAccountFailure, windows };
    }

    private (DesktopWindow Window, string Next) RenewWindow(string connection, string handle)
    {
        var (account, next) = shortcuts.Renew(connection, handle);
        if (openAccounts.Find(account) is not { Available: true } window)
            throw new InvalidOperationException();
        return (window, next);
    }

    private async Task<object> WakeAccount(string connection, string handle, long epoch)
    {
        var (window, next) = RenewWindow(connection, handle);
        var revision = shortcuts.Revision;
        await window.Wake();
        if (revision != shortcuts.Revision || epoch != pageEpoch) throw new InvalidOperationException();
        lastAccountFailure = null;
        return new { next, status = AccountStatus() };
    }

    private object KeepAccountRunning(string connection, string handle, bool enabled)
    {
        var (window, next) = RenewWindow(connection, handle);
        if (!window.Activated) throw new InvalidOperationException();
        window.Touched();
        window.Idle.SetKeepRunning(enabled);
        return new { next, status = AccountStatus() };
    }

    private async Task SelectAccount(AccountEnvironment selected)
    {
        var start = AccountEnvironments.Local.Launch(selected, Environment.ProcessPath!);
        lastAccountFailure = null;
        var existing = openAccounts.Find(selected);
        if (existing != null)
        {
            await existing.Wake();
            return;
        }
        var key = Program.InstanceKey(Path.GetDirectoryName(start.Environment["NATIVECAGE_CONFIG"]!)!);
        var pipe = AccountPipe.Create(start);
        try
        {
            using var relay = BrowserRelay.Prepare(start);
            var child = Process.Start(start) ?? throw new IOException();
            var window = new DesktopWindow(child, pipe, key, lifetime.Token);
            window.Idle.Begin(selected);
            openAccounts.Attach(selected, window);
            WatchBrowserRelay(relay.Take(), selected, window, child.Id);
            _ = WatchAccount(selected, window, pipe, child);
        }
        catch { pipe.Dispose(); throw; }
    }

    private async Task WatchAccount(AccountEnvironment selected, DesktopWindow window, AccountPipe pipe, Process child)
    {
        using (pipe)
        using (child)
        {
            var token = lifetime.Token;
            var exited = child.WaitForExitAsync(token);
            try
            {
                using (var accepting = CancellationTokenSource.CreateLinkedTokenSource(token))
                {
                    accepting.CancelAfter(TimeSpan.FromMinutes(2));
                    var accepted = pipe.Accept(child, accepting.Token);
                    if (await Task.WhenAny(accepted, exited) == exited) accepting.Cancel();
                    await accepted;
                }
                window.Connected = true;
                while (!token.IsCancellationRequested && !exited.IsCompleted && window.Connected)
                {
                    if (!window.Idle.KeepRunning && window.IO.Wait(0))
                    {
                        try
                        {
                            if (!window.Activated) window.Activated = await window.Request("activate") == "active";
                            var revision = window.Revision;
                            var reply = (await window.Request("probe")).Split(':');
                            if (reply.Length != 2 || reply[0] is not ("hidden" or "visible"))
                                throw new InvalidDataException();
                            if (window.Activated && revision == window.Revision &&
                                window.Idle.Observe(reply[1], reply[0] == "hidden", Environment.TickCount64) == "stop")
                            {
                                window.Idle.CommitStop();
                                if (await window.Request("stop-hidden") == "stopped")
                                {
                                    await exited.WaitAsync(TimeSpan.FromSeconds(45), token);
                                    return;
                                }
                                window.Idle.Deferred();
                            }
                        }
                        finally { window.IO.Release(); }
                    }
                    await Task.WhenAny(Task.Delay(window.Activated ? 4000 : 2000, token), exited);
                }
            }
            catch (Exception) when (token.IsCancellationRequested) { }
            catch (Exception)
            {
                if (!child.HasExited || child.ExitCode != 0)
                    lastAccountFailure = "独立窗口连接中断，请检查对应窗口。其他桌面继续运行。";
            }
            finally
            {
                window.Closed = true;
                window.Connected = false;
                openAccounts.Detach(selected, window);
            }
        }
    }

    private async Task ServeAccount(string address)
    {
        var token = lifetime.Token;
        try
        {
            using var pipe = await AccountPipe.Connect(address, token);
            while (!token.IsCancellationRequested)
            {
                var command = await pipe.Read(token);
                if (command == "tile")
                {
                    var region = await pipe.ReadBounds(token);
                    var safe = Screen.AllScreens.Any(s => AccountPipe.Half(s.WorkingArea, true) == region ||
                        AccountPipe.Half(s.WorkingArea, false) == region);
                    if (safe && region.Width >= 480 && region.Height >= 420)
                    {
                        RestoreWindow();
                        WindowState = FormWindowState.Normal;
                        MinimumSize = new Size(Math.Min(MinimumSize.Width, region.Width), Math.Min(MinimumSize.Height, region.Height));
                        Bounds = region;
                        if (Bounds == region) { await pipe.Send("shown", token); continue; }
                    }
                    await pipe.Send("unavailable", token);
                    continue;
                }
                if (command is not ("activate" or "probe" or "stop-hidden" or "project")) return;
                var op = command == "stop-hidden" ? "stop" : command;
                bool Hidden() => !Visible || WindowState == FormWindowState.Minimized;
                if (op == "project") grantedFolder = await pipe.ReadWorkspace(token);
                string response;
                try
                {
                    response = (command is "probe" or "stop-hidden") && !Hidden() ? "busy" :
                        await AccountCommand(op, false, op == "project");
                }
                finally { grantedFolder = null; }
                if (op == "probe") response = (Hidden() ? "hidden:" : "visible:") + response;
                if (op == "stop" && response == "stopped")
                {
                    try { await pipe.Send(response, token); }
                    finally { allowQuit = true; Close(); }
                    return;
                }
                await pipe.Send(response, token);
            }
        }
        catch (Exception) { /* Launcher exited. Keep this workspace alive. */ }
    }

    private async Task<string> AccountCommand(string op, bool queued, bool confirmed)
    {
        if (!ManagedAccount || bootstrapping || initializing || controllerNeedsUpdate || allowQuit ||
            webFailed || web.IsDisposed || IsDisposed) return "unknown";
        if (nativeRequests != 0 || pickerOpen || quitProbeInFlight) return "busy";
        var core = web.CoreWebView2;
        if (core == null || !UpdatePolicy.IsWorkbench(core.Source, expectedPort) || new Uri(core.Source).AbsolutePath != "/")
            return "unknown";
        var id = Guid.NewGuid().ToString();
        var waiting = new TaskCompletionSource<string>(TaskCreationOptions.RunContinuationsAsynchronously);
        requestKey = id;
        requestOp = op;
        accountReply = waiting;
        try
        {
            var detail = JsonSerializer.Serialize(new { id, op, queued, confirmed });
            var unhandled = await core.ExecuteScriptAsync(
                "window.dispatchEvent(new CustomEvent('haven-account-command',{cancelable:true,detail:" + detail + "}))");
            if (unhandled != "false") return "unknown";
            return await waiting.Task.WaitAsync(TimeSpan.FromSeconds(op is "stop" or "project" ? 300 : 25), lifetime.Token);
        }
        catch (Exception) { return "unknown"; }
        finally { accountReply = null; requestKey = requestOp = null; }
    }

    private object AccountReply(JsonElement request)
    {
        if (!ManagedAccount || accountReply == null || request.Text("requestId") != requestKey) return false;
        var connection = request.Text("connection_id");
        if (connection.Length != 64 || !connection.All(char.IsAsciiHexDigitLower) ||
            (childConnection != null && connection != childConnection)) return accountReply.TrySetResult("unknown");
        var state = request.Text("state");
        if (requestOp == "project" && state == "projectGrant")
        {
            if (grantedFolder == null || accountReply.Task.IsCompleted || allowQuit || webFailed) return false;
            var path = grantedFolder;
            grantedFolder = null;
            childConnection = connection;
            return new { workspace = path };
        }
        bool valid = requestOp switch {
            "project" => state is "busy" or "unknown" or "setup" || (state == "shared" && grantedFolder == null),
            "activate" => state is "active" or "setup" or "unknown",
            "probe" or "stop" => state is "busy" or "idle" or "stopped" or "review" or "unknown",
            _ => false
        };
        if (valid && state is not ("setup" or "unknown")) childConnection = connection;
        return accountReply.TrySetResult(valid ? state : "unknown");
    }
}
