using Cage.Windows;
using System.Text.Json;

internal static class AccountEnvironmentTests
{
    internal static async Task CheckWindowExit()
    {
        var exiting = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
        var check = AccountWindowExit.ShouldReport(exiting.Task, () => 0, CancellationToken.None);
        if (check.IsCompleted) throw new Exception("Did not wait for the process after pipe close");
        exiting.SetResult();
        if (await check) throw new Exception("Clean window exit reported as a disconnect");
        if (await AccountWindowExit.ShouldReport(Task.CompletedTask, () => 0, CancellationToken.None))
            throw new Exception("Already exited clean window reported as a disconnect");
        if (!await AccountWindowExit.ShouldReport(Task.CompletedTask, () => 1, CancellationToken.None))
            throw new Exception("Abnormal exit suppressed");
        var pending = new TaskCompletionSource();
        if (!await AccountWindowExit.ShouldReport(pending.Task, () => throw new Exception("Process is still running"), CancellationToken.None))
            throw new Exception("Stalled child suppressed");
        if (await AccountWindowExit.ShouldReport(pending.Task, () => 1, new CancellationToken(true)))
            throw new Exception("Application shutdown reported as a disconnect");
        using var shuttingDown = new CancellationTokenSource();
        var waiting = AccountWindowExit.ShouldReport(pending.Task, () => 1, shuttingDown.Token);
        shuttingDown.Cancel();
        if (await waiting) throw new Exception("Shutdown during disconnect reported as a failure");
        Console.WriteLine("Account exit: immediate and delayed clean exits, abnormal exit, timeout and both shutdown cases passed.");
    }

    internal static void Run()
    {
        static void Require(bool condition, string message)
        {
            if (!condition) throw new Exception(message);
        }
        static void Reject(Action action)
        {
            try { action(); }
            catch (Exception ex) when (ex is InvalidDataException or IOException) { return; }
            throw new Exception("unexpected account workspace fallback");
        }
        var home = Directory.CreateTempSubdirectory("nativecage-account-test-").FullName;
        try
        {
            var catalog = new AccountEnvironments(home);
            var legacy = Path.Combine(home, ".nativecage");
            Directory.CreateDirectory(legacy);
            File.WriteAllText(Path.Combine(legacy, "config.json"), "ordinary");
            var current = Environment.GetEnvironmentVariable("NATIVECAGE_CONFIG");
            var a = catalog.Create("工作");
            var first = catalog.Launch(a, Environment.ProcessPath!);
            var pathA = first.Environment["NATIVECAGE_CONFIG"]!;
            Require(!first.Environment.ContainsKey("WEBVIEW2_USER_DATA_FOLDER"), "inherited browser storage override");
            var relative = Path.GetRelativePath(home, Path.GetDirectoryName(pathA)!);
            var socket = Path.Combine(@"C:\Users\12345678901234567890", relative, "state", "lima", "base-building", "ssh.sock.1234567890123456");
            Require(System.Text.Encoding.UTF8.GetByteCount(socket) < 108, "profile leaves too little space for Lima sockets");
            File.WriteAllText(pathA, "A only");
            File.WriteAllText(Path.Combine(Path.GetDirectoryName(pathA)!, "projects.json"), "project A");
            var b = catalog.Create("Personal");
            var pathB = catalog.Launch(b, Environment.ProcessPath!).Environment["NATIVECAGE_CONFIG"]!;
            Require(a.Id != b.Id && pathA != pathB && !File.Exists(pathB), "copied nonempty config");
            Require(!File.Exists(Path.Combine(Path.GetDirectoryName(pathB)!, "projects.json")), "copied A projects");
            File.WriteAllText(pathB, "B only");
            var reopened = new AccountEnvironments(home);
            Require(reopened.List(out var skipped).Count == 2 && skipped == 0, "reopen list");
            Require(reopened.Current(legacy) == null, "legacy profile changed");
            Require(reopened.Current(Path.GetDirectoryName(pathA)!) == a, "A name changed");
            Require(File.ReadAllText(reopened.Launch(a, Environment.ProcessPath!).Environment["NATIVECAGE_CONFIG"]!) == "A only", "changed A");
            Require(Environment.GetEnvironmentVariable("NATIVECAGE_CONFIG") == current, "changed launcher");
            Reject(() => catalog.Create(" personal "));
            Reject(() => catalog.Launch(a with {Id = "../other"}, Environment.ProcessPath!));
            Reject(() => catalog.Launch(b with {Name = a.Name}, Environment.ProcessPath!));
            var connection = new string('a', 64);
            var other = new string('b', 64);
            var menu = new AccountEnvironmentShortcuts(reopened);
            string Show(string label)
            {
                var reply = JsonSerializer.SerializeToElement(menu.List(connection));
                var rows = reply.GetProperty("environments");
                var row = rows.EnumerateArray().Single(item => item.Text("name") == label);
                Require(reply.GetProperty("unavailable").GetInt32() == 0 && rows.GetArrayLength() == 2, "unexpected shortcut list");
                Require(rows.EnumerateArray().All(entry => entry.EnumerateObject().Count() == 2 && Guid.TryParse(entry.Text("id"), out _)),
                    "shortcut includes metadata or profile directory ID");
                return row.Text("id");
            }
            var handle = Show(a.Name);
            Reject(() => menu.Launch(connection, a.Id, Environment.ProcessPath!));
            Reject(() => menu.Launch(connection, pathA, Environment.ProcessPath!));
            Reject(() => menu.Launch(other, handle, Environment.ProcessPath!));
            Reject(() => new AccountEnvironmentShortcuts(reopened).Launch(connection, handle, Environment.ProcessPath!));
            Require(menu.Launch(connection, handle, Environment.ProcessPath!).Environment["NATIVECAGE_CONFIG"] == pathA,
                "shortcut selected a different profile");
            Reject(() => menu.Launch(connection, handle, Environment.ProcessPath!));
            var paired = JsonSerializer.SerializeToElement(menu.List(connection)).GetProperty("environments");
            var names = paired.EnumerateArray().ToDictionary(item => item.Text("name"), item => item.Text("id"));
            var ids = new HashSet<string>(names.Values);
            for (int i = 0; i < 128; ++i)
            {
                var selected = i % 2 == 0 ? b : a;
                var consumed = names[selected.Name];
                var rev = menu.Revision;
                var renewed = menu.Renew(connection, consumed);
                Require(renewed.Account == selected && ids.Add(renewed.Next) && menu.Revision > rev,
                    "warm switch lost the window or reused its reference");
                Reject(() => menu.Renew(connection, consumed));
                Reject(() => menu.Renew(other, renewed.Next));
                names[selected.Name] = renewed.Next;
                Require(menu.Resolve(connection, names[a.Name]) == a && menu.Resolve(connection, names[b.Name]) == b,
                    "one selection invalidated the other window");
            }
            var windows = JsonSerializer.SerializeToElement(menu.OpenWindows(item => ("active", item == a)));
            Require(windows.GetArrayLength() == 2 &&
                windows.EnumerateArray().All(w => w.EnumerateObject().Count() == 3 && w.Text("phase") == "active") &&
                windows.EnumerateArray().Single(w => w.GetProperty("keepRunning").GetBoolean()).Text("id") == names[a.Name],
                "window status leaked a path or changed the pin owner");
            menu.Clear();
            Reject(() => menu.Renew(connection, names[b.Name]));
            Console.WriteLine("PASS 128 alternating warm shortcuts, one-use references, separate lock and pin state");
            var oldHandle = Show(b.Name);
            var newHandle = Show(b.Name);
            Reject(() => menu.Launch(connection, oldHandle, Environment.ProcessPath!));
            menu.Clear();
            Reject(() => menu.Launch(connection, newHandle, Environment.ProcessPath!));
            var damaged = Show(b.Name);
            var marker = Path.Combine(Path.GetDirectoryName(pathA)!, "account-environment.json");
            File.Copy(marker, Path.Combine(Path.GetDirectoryName(pathB)!, "account-environment.json"), true);
            Reject(() => menu.Renew(connection, damaged));
            Reject(() => menu.Launch(connection, damaged, Environment.ProcessPath!));
            Reject(() => reopened.Launch(b, Environment.ProcessPath!));
            Require(reopened.List(out skipped).Single() == a && skipped == 1, "one broken profile must not hide others");
            Require(File.ReadAllText(pathB) == "B only" && File.ReadAllText(Path.Combine(legacy, "config.json")) == "ordinary", "modified data while checking");
            string Authorize(string requested, string mode = "local", bool unlocked = true, bool exists = true, int status = 200)
            {
                Task<(int, JsonElement)> Read(string[] args)
                {
                    object body;
                    if (args is ["agent", "request", "GET", "/api/client/context", "--scope", "desktop"])
                        body = new { mode, connection_id = connection, desktop_gateway = true,
                            client_only = false, client_platform = "windows", connection = new { state = "connected" } };
                    else if (args is ["agent", "request", "GET", "/api/account", "--scope", "selected", "--connection", var selected]
                        && selected == connection && mode == "local" && requested == connection)
                        body = new { exists, unlocked };
                    else throw new Exception("unbound request or queried a remote account");
                    return Task.FromResult((0, JsonSerializer.SerializeToElement(new { status = "completed", data = new { http_status = status, body } })));
                }
                return AccountEnvironmentShortcuts.RequireLocalUnlock(requested, Read).GetAwaiter().GetResult();
            }
            Require(Authorize(connection) == connection, "unlocked local entry refused");
            Reject(() => Authorize(other));
            Reject(() => Authorize(connection, mode: "remote"));
            Reject(() => Authorize(connection, unlocked: false));
            Reject(() => Authorize(connection, exists: false));
            Reject(() => Authorize(connection, status: 423));
            Console.WriteLine("PASS account shortcuts: local unlock, single-use handles, stale selection, changed connection and manifest");
            Console.WriteLine("PASS account environments: independent launches, reopen, labels and damaged metadata");
        }
        finally { Directory.Delete(home, true); }
    }
}
