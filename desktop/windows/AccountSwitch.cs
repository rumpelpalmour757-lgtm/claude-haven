using System.Diagnostics;
using System.Text.Json;

namespace Cage.Windows;

internal sealed partial class MainWindow
{
    private readonly AccountWindows<DesktopWindow> openAccounts = new();
    private bool ManagedAccount => workspace != null && Program.QueueAddress != null && Program.SmokeOutput == null;
    private long pageEpoch;
    private string? lastAccountFailure;
    private readonly AccountCommandReplies replies = new();

    private void InvalidateAccountPage()
    {
        pageEpoch++;
        fileSelections.Invalidate();
        shortcuts.Clear();
        replies.Invalidate();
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
            catch (Exception)
            {
                // A closed pipe can accompany either a user close or a crash.
                // Use the same exit check as the polling and idle-stop paths.
            }
            finally
            {
                window.Closed = true;
                window.Connected = false;
                if (openAccounts.Detach(selected, window) &&
                    await AccountWindowExit.ShouldReport(exited, () => child.ExitCode, token) &&
                    !openAccounts.Windows.Any(w => w.Account.Id == selected.Id))
                    lastAccountFailure = "独立窗口连接中断，请检查对应窗口。其他桌面继续运行。";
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
                var epoch = pageEpoch;
                var folder = op == "project" ? await pipe.ReadWorkspace(token) : null;
                if (epoch != pageEpoch)
                {
                    await pipe.Send("unknown", token);
                    continue;
                }
                var response = (command is "probe" or "stop-hidden") && !Hidden() ? "busy" :
                    await AccountCommand(op, folder);
                // A completed reply can still be waiting for the UI thread
                // when a lock or reload retires its original document.
                if (epoch != pageEpoch) response = "unknown";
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

    private async Task<string> AccountCommand(string op, string? folder)
    {
        if (!ManagedAccount || bootstrapping || initializing || controllerNeedsUpdate || allowQuit ||
            webFailed || web.IsDisposed || IsDisposed) return "unknown";
        if (nativeRequests != 0 || pickerOpen || quitProbeInFlight) return "busy";
        var core = web.CoreWebView2;
        if (core == null || !UpdatePolicy.IsWorkbench(core.Source, expectedPort) || new Uri(core.Source).AbsolutePath != "/")
            return "unknown";
        var id = Guid.NewGuid().ToString();
        var waiting = replies.Begin(id, op, folder);
        try
        {
            var detail = JsonSerializer.Serialize(new { id, op, queued = false, confirmed = folder != null });
            var unhandled = await core.ExecuteScriptAsync(
                "window.dispatchEvent(new CustomEvent('haven-account-command',{cancelable:true,detail:" + detail + "}))");
            if (unhandled != "false") return "unknown";
            return await waiting.WaitAsync(TimeSpan.FromSeconds(op is "stop" or "project" ? 300 : 25), lifetime.Token);
        }
        catch (Exception) { return "unknown"; }
        finally { replies.End(id); }
    }

    private object AccountReply(JsonElement request)
    {
        if (!ManagedAccount || allowQuit || webFailed) return false;
        return replies.Receive(request.Text("requestId"), request.Text("connection_id"), request.Text("state"));
    }
}
