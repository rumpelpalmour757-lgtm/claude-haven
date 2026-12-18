using System.Diagnostics;
using System.Text.Json;

namespace Cage.Windows;

internal sealed partial class MainWindow
{
    private readonly AccountQueue accountQueue = new();
    private bool ManagedAccount => workspace != null && Program.QueueAddress != null && Program.SmokeOutput == null;
    private bool showAccount;
    private long pageEpoch, selectedEpoch;
    private string? selectedConnection;
    private TaskCompletionSource<string>? accountReply;
    private string? requestKey, requestOp, childConnection;

    private void InvalidateAccountPage()
    {
        pageEpoch++;
        shortcuts.Clear();
        accountQueue.Cancel();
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

    private void SelectAccount(AccountEnvironment selected, string generation)
    {
        if (accountQueue.Current == selected)
        {
            showAccount = true;
            return;
        }
        if (accountQueue.Current != null)
        {
            // Validate now and again at the actual launch. A name alone is
            // never authority to resume a deleted or replaced environment.
            AccountEnvironments.Local.Launch(selected, Environment.ProcessPath!);
            accountQueue.Enqueue(selected);
            selectedConnection = generation;
            selectedEpoch = pageEpoch;
            return;
        }
        var start = AccountEnvironments.Local.Launch(selected, Environment.ProcessPath!);
        var pipe = AccountPipe.Create(start);
        try
        {
            var child = Process.Start(start) ?? throw new IOException();
            accountQueue.Begin(selected);
            showAccount = false;
            _ = WatchAccount(pipe, child);
        }
        catch { pipe.Dispose(); throw; }
    }

    // Only the launcher owns the pending selection. The child sees a fixed
    // verb and never receives another account's ID, project or credentials.
    private async Task WatchAccount(AccountPipe pipe, Process child)
    {
        using (pipe)
        using (child)
        using (var live = CancellationTokenSource.CreateLinkedTokenSource(lifetime.Token))
        {
            var token = live.Token;
            try
            {
                var exited = child.WaitForExitAsync(token);
                using (var accepting = CancellationTokenSource.CreateLinkedTokenSource(token))
                {
                    accepting.CancelAfter(TimeSpan.FromMinutes(2));
                    var accepted = pipe.Accept(child, accepting.Token);
                    if (await Task.WhenAny(accepted, exited) == exited) accepting.Cancel();
                    await accepted;
                }
                async Task<string> Ask(string command)
                {
                    using var timeout = CancellationTokenSource.CreateLinkedTokenSource(token);
                    timeout.CancelAfter(TimeSpan.FromMinutes(command.StartsWith("stop", StringComparison.Ordinal) ? 6 : 2));
                    await pipe.Send(command, timeout.Token);
                    return await pipe.Read(timeout.Token);
                }
                bool activated = false;
                while (!token.IsCancellationRequested && !exited.IsCompleted)
                {
                    if (showAccount)
                    {
                        showAccount = false;
                        if (await Ask("show") != "shown") break;
                    }
                    var revision = accountQueue.Revision;
                    var queued = accountQueue.Next != null;
                    if (!activated && !queued)
                        activated = await Ask("activate") == "active";
                    if (revision != accountQueue.Revision) continue;
                    var reply = (await Ask(queued ? "queued" : "probe")).Split(':');
                    if (reply.Length != 2 || reply[0] is not ("hidden" or "visible")) break;
                    if (revision != accountQueue.Revision) continue;
                    var decision = accountQueue.Observe(reply[1], reply[0] == "hidden", Environment.TickCount64);
                    if (decision != "wait")
                    {
                        if (queued)
                        {
                            var generation = selectedConnection!;
                            try
                            {
                                await VerifyLauncher(generation);
                                if (revision != accountQueue.Revision || pageEpoch != selectedEpoch) continue;
                                AccountEnvironments.Local.Launch(accountQueue.Next!, Environment.ProcessPath!);
                            }
                            catch
                            {
                                if (revision == accountQueue.Revision) accountQueue.Cancel();
                                continue;
                            }
                            if (decision == "review")
                            {
                                RestoreWindow();
                                var consent = MessageBox.Show(this,
                                    $"无法自动判断「{accountQueue.Current!.Name}」中的桌面或浏览器是否仍在工作。\n请先确认任务结束、文件已保存。停止当前虚拟机并打开「{accountQueue.Next!.Name}」吗？",
                                    WindowTitle, MessageBoxButtons.YesNo, MessageBoxIcon.Warning, MessageBoxDefaultButton.Button2);
                                if (revision != accountQueue.Revision || pageEpoch != selectedEpoch) continue;
                                if (consent != DialogResult.Yes) { accountQueue.Cancel(); continue; }
                            }
                        }
                        if (showAccount || token.IsCancellationRequested || revision != accountQueue.Revision) continue;
                        accountQueue.CommitStop();
                        var stopped = await Ask(decision == "review" ? "stop-confirmed" : queued ? "stop" : "stop-hidden");
                        if (stopped == "stopped")
                        {
                            await exited.WaitAsync(TimeSpan.FromSeconds(45), token);
                            if (accountQueue.Next != null && child.ExitCode == 0)
                            {
                                await VerifyLauncher(selectedConnection!);
                                if (selectedEpoch != pageEpoch) throw new InvalidOperationException();
                            }
                            var next = accountQueue.Finish(true, child.ExitCode == 0);
                            if (next != null) SelectAccount(next, selectedConnection!);
                            return;
                        }
                        accountQueue.Deferred();
                        if (stopped is not ("busy" or "idle" or "review")) accountQueue.Cancel();
                    }
                    await Task.WhenAny(Task.Delay(activated ? 4000 : 2000, token), exited);
                }
            }
            catch (Exception) { /* No paths or private data in the launcher. Never replay after failure. */ }
            finally { live.Cancel(); }
            accountQueue.Finish(false, false);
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
                if (command == "show")
                {
                    RestoreWindow();
                    await pipe.Send("shown", token);
                    continue;
                }
                if (command is not ("activate" or "queued" or "probe" or "stop" or "stop-confirmed" or "stop-hidden")) return;
                var op = command switch { "activate" => "activate", "probe" or "queued" => "probe", _ => "stop" };
                bool Hidden() => !Visible || WindowState == FormWindowState.Minimized;
                // A foreground window with no pending switch cannot auto-stop.
                // Avoid sending a guest activity probe while the user is working.
                var response = (command is "probe" or "stop-hidden") && !Hidden() ? "busy" :
                    await AccountCommand(op, command is "queued" or "stop" or "stop-confirmed", command == "stop-confirmed");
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
            return await waiting.Task.WaitAsync(TimeSpan.FromSeconds(op == "stop" ? 300 : 25), lifetime.Token);
        }
        catch (Exception) { return "unknown"; }
        finally { accountReply = null; requestKey = requestOp = null; }
    }

    private bool AccountReply(JsonElement request)
    {
        if (!ManagedAccount || accountReply == null || request.Text("requestId") != requestKey) return false;
        var connection = request.Text("connection_id");
        if (connection.Length != 64 || !connection.All(char.IsAsciiHexDigitLower) ||
            (childConnection != null && connection != childConnection)) return accountReply.TrySetResult("unknown");
        var state = request.Text("state");
        bool valid = requestOp switch {
            "activate" => state is "active" or "setup" or "unknown",
            "probe" or "stop" => state is "busy" or "idle" or "stopped" or "review" or "unknown",
            _ => false
        };
        if (valid && state is not ("setup" or "unknown")) childConnection = connection;
        return accountReply.TrySetResult(valid ? state : "unknown");
    }
}
