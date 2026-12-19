using System.Diagnostics;
using System.Text.Json;

namespace Cage.Windows;

internal sealed partial class MainWindow
{
    private readonly TaskCompletionSource<AccountPipe> browserChannel = new(TaskCreationOptions.RunContinuationsAsynchronously);
    private readonly SemaphoreSlim browserRequests = new(1, 1);
    private readonly SemaphoreSlim browserDispatch = new(1, 1);
    private TaskCompletionSource<string>? browserAck;
    private string? browserKey, browserConnection;
    private long browserEpoch;
    private int launcherPid;

    private async Task ConnectBrowser(string address)
    {
        try
        {
            var pipe = await AccountPipe.Connect(address, lifetime.Token);
            launcherPid = int.Parse(address.Split(':')[0], System.Globalization.CultureInfo.InvariantCulture);
            lifetime.Token.Register(pipe.Dispose);
            browserChannel.TrySetResult(pipe);
        }
        catch { browserChannel.TrySetCanceled(); }
    }

    private async Task<bool> OpenMainBrowser(JsonElement request)
    {
        var mode = request.Text("mode");
        if (!ManagedAccount || Program.BrowserAddress == null || !BrowserRelay.Allows(mode) ||
            Form.ActiveForm != this || allowQuit || pickerOpen || webFailed || !browserRequests.Wait(0))
            return false;
        try
        {
            var epoch = pageEpoch;
            string? url = null;
            if (mode == "link")
            {
                url = BrowserRelay.ValidateLink(request.Text("url"));
                if (MessageBox.Show(this, "主浏览器会使用自己的网页登录状态。确认在主浏览器打开以下网址？\n\n" + url,
                    "打开主浏览器", MessageBoxButtons.OKCancel, MessageBoxIcon.Question,
                    MessageBoxDefaultButton.Button2) != DialogResult.OK) return false;
            }
            var connection = request.Text("connection_id");
            var pipe = await browserChannel.Task.WaitAsync(TimeSpan.FromSeconds(6), lifetime.Token);
            await AccountEnvironmentShortcuts.RequireLocalUnlock(connection,
                args => Backend.Json(args, lifetime.Token, TimeSpan.FromSeconds(10), 4 << 20));
            if (epoch != pageEpoch || allowQuit || webFailed || Form.ActiveForm != this) return false;
            using var deadline = CancellationTokenSource.CreateLinkedTokenSource(lifetime.Token);
            deadline.CancelAfter(TimeSpan.FromSeconds(50));
            SingleInstance.AllowSetForegroundWindow(launcherPid);
            try
            {
                await pipe.Send(mode, deadline.Token);
                if (url != null) await pipe.SendLink(url, deadline.Token);
                return await pipe.Read(deadline.Token) == "opened";
            }
            catch
            {
                pipe.Dispose(); // no retry on partial writes or a lost acknowledgment
                return false;
            }
        }
        catch { return false; }
        finally { browserRequests.Release(); }
    }

    // A dying child must not hand an outstanding browser request to its replacement.
    private async void WatchBrowserRelay(AccountPipe pipe, AccountEnvironment account, DesktopWindow window, int pid)
    {
        using (pipe)
        {
            try
            {
                using var process = Process.GetProcessById(pid);
                var token = lifetime.Token;
                using (var start = CancellationTokenSource.CreateLinkedTokenSource(token))
                {
                    start.CancelAfter(TimeSpan.FromMinutes(2));
                    await pipe.Accept(process, start.Token);
                }
                while (!window.Closed && !token.IsCancellationRequested)
                {
                    var mode = await pipe.Read(token);
                    if (!BrowserRelay.Allows(mode)) return;
                    var link = mode == "link" ? await pipe.ReadLink(token) : null;
                    bool Current() => !process.HasExited && !window.Closed && window.Available &&
                        openAccounts.Find(account) == window;
                    var state = "unavailable";
                    if (Current() && await browserDispatch.WaitAsync(TimeSpan.FromSeconds(6), token))
                    {
                        try
                        {
                            if (!Current()) return;
                            RequireLauncher();
                            var epoch = pageEpoch;
                            var core = web.CoreWebView2;
                            if (core == null || !UpdatePolicy.IsWorkbench(core.Source, expectedPort) ||
                                new Uri(core.Source).AbsolutePath != "/") throw new InvalidOperationException();
                            RestoreWindow();
                            var connection = await AccountEnvironmentShortcuts.RequireLocalUnlock(null,
                                args => Backend.Json(args, token, TimeSpan.FromSeconds(8), 4 << 20));
                            RequireLauncher();
                            if (!Current() || core != web.CoreWebView2 || epoch != pageEpoch) throw new InvalidOperationException();
                            var waiting = new TaskCompletionSource<string>(TaskCreationOptions.RunContinuationsAsynchronously);
                            browserKey = Guid.NewGuid().ToString();
                            browserEpoch = epoch;
                            browserConnection = connection;
                            browserAck = waiting;
                            var detail = JsonSerializer.Serialize(new { id = browserKey, connection, mode, url = link });
                            var deadline = DateTimeOffset.UtcNow.AddSeconds(5).ToUnixTimeMilliseconds();
                            var unhandled = await core.ExecuteScriptAsync(
                                "Date.now() > " + deadline.ToString(System.Globalization.CultureInfo.InvariantCulture) +
                                " || window.dispatchEvent(new CustomEvent('haven-main-browser',{cancelable:true,detail:" + detail + "}))")
                                .WaitAsync(TimeSpan.FromSeconds(5), token);
                            if (unhandled == "false") state = await waiting.Task.WaitAsync(TimeSpan.FromSeconds(20), token);
                        }
                        catch { state = "unavailable"; }
                        finally
                        {
                            browserKey = browserConnection = null;
                            browserAck = null;
                            browserDispatch.Release();
                        }
                    }
                    await pipe.Send(state, token);
                }
            }
            catch (Exception) { /* A missing peer or failed frame never opens a replacement browser. */ }
        }
    }

    private bool FinishBrowserRequest(JsonElement request)
    {
        if (workspace != null || browserAck == null || browserKey != request.Text("requestId") ||
            browserConnection != request.Text("connection_id") || browserEpoch != pageEpoch || allowQuit) return false;
        return browserAck.TrySetResult(request.Text("state") == "opened" ? "opened" : "unavailable");
    }
}
