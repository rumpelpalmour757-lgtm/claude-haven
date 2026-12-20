using System.Diagnostics;
using System.Drawing;
using System.IO.Pipes;
using System.Security.AccessControl;
using System.Security.Principal;
using Cage.Windows;

internal static class AccountPipeTests
{
    private static void Check(bool value, string message)
    {
        if (!value) throw new Exception(message);
    }

    private static async Task Reject<T>(Task action) where T : Exception
    {
        try { await action; } catch (T) { return; }
        throw new Exception("Expected " + typeof(T).Name);
    }

    // Two prestarted processes, each listening on its actual single-instance
    // channel. This measures dispatch and acknowledgment, not WebView paint.
    private static ProcessStartInfo ChildStart(string argument)
    {
        var start = new ProcessStartInfo(Environment.ProcessPath!) { UseShellExecute = false };
        if (Path.GetFileNameWithoutExtension(start.FileName).Equals("dotnet", StringComparison.OrdinalIgnoreCase))
            start.ArgumentList.Add(typeof(AccountPipeTests).Assembly.Location);
        start.ArgumentList.Add(argument);
        return start;
    }

    internal static async Task WakeChild()
    {
        var address = AccountPipe.TakeAddress() ?? throw new Exception("Missing channel");
        using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(45));
        var token = timeout.Token;
        using var pipe = await AccountPipe.Connect(address, token);
        var key = await pipe.Read(token);
        int count = int.Parse(await pipe.Read(token), System.Globalization.CultureInfo.InvariantCulture);
        Check(count is 50 or 51 or 500 or 501, "Unexpected wake count");
        using var signals = new SemaphoreSlim(0);
        var serving = SingleInstance.Serve(key, () => signals.Release(), () => timeout.Cancel(), token);
        await pipe.Send("ready", token);
        for (int i = 0; i < count; ++i)
        {
            await signals.WaitAsync(token);
            await pipe.Send(FormattableString.Invariant($"{key}:{i + 1}"), token);
        }
        timeout.Cancel();
        await serving;
    }

    private static async Task CheckWarmSwitch()
    {
        using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(45));
        var token = timeout.Token;
        var first = ChildStart("--wake-window-child");
        var second = ChildStart("--wake-window-child");
        using var a = AccountPipe.Create(first);
        using var b = AccountPipe.Create(second);
        using var pa = Process.Start(first) ?? throw new IOException();
        using var pb = Process.Start(second) ?? throw new IOException();
        await Task.WhenAll(a.Accept(pa, token), b.Accept(pb, token));
        var keys = new[] { Guid.NewGuid().ToString("N")[..24], Guid.NewGuid().ToString("N")[..24] };
        await Task.WhenAll(a.Send(keys[0], token), b.Send(keys[1], token));
        int rounds = Environment.GetEnvironmentVariable("HAVEN_SWITCH_1000") == "1" ? 1000 : 100;
        await Task.WhenAll(a.Send(FormattableString.Invariant($"{rounds / 2}"), token),
            b.Send(FormattableString.Invariant($"{rounds / 2 + 1}"), token));
        Check(await a.Read(token) == "ready" && await b.Read(token) == "ready", "Missing window");
        await Reject<IOException>(Task.Run(() => SingleInstance.Signal(keys[0], SingleInstance.Wake, pb.Id), token));
        var windows = new AccountWindows<Process>();
        var accounts = new[] { new AccountEnvironment(keys[0], "same"), new AccountEnvironment(keys[1], "same") };
        windows.Attach(accounts[0], pa);
        windows.Attach(accounts[1], pb);
        var probes = ClipboardPrivacyTests.SwitchProbes(keys);
        // Confirm B before the first measured B -> A switch. A first open
        // must not silently count as a switch. Each ACK identifies its peer.
        await Task.Run(() => SingleInstance.Signal(keys[1], SingleInstance.Wake, pb.Id), token);
        Check(await b.Read(token) == keys[1] + ":1", "Missing initial window");
        int[] acks = [0, 1];
        var latencies = new List<double>();
        for (int i = 0; i < rounds; ++i)
        {
            int index = i % 2;
            var expected = windows.Find(accounts[index]);
            Check(ReferenceEquals(expected, index == 0 ? pa : pb), $"Window binding changed at {i + 1}");
            var pipe = index == 0 ? a : b;
            var expectedAck = FormattableString.Invariant($"{keys[index]}:{++acks[index]}");
            var watch = Stopwatch.StartNew();
            await Task.Run(() => SingleInstance.Signal(keys[index], SingleInstance.Wake, expected!.Id), token);
            Check(await pipe.Read(token) == expectedAck, $"Unexpected process or wake sequence at {i + 1}");
            latencies.Add(watch.Elapsed.TotalMilliseconds);
            probes(i);
        }
        await Task.WhenAll(pa.WaitForExitAsync(token), pb.WaitForExitAsync(token));
        Check(pa.ExitCode == 0 && pb.ExitCode == 0, "Wake child failed");
        latencies.Sort();
        double Percentile(int p) => latencies[(rounds * p / 100) - 1];
        Console.WriteLine(FormattableString.Invariant($"PASS Windows warm dispatch only: {rounds} alternating process signals. p50={Percentile(50):F2} ms p95={Percentile(95):F2} ms"));
        Console.WriteLine("HAVEN_SWITCH " + System.Text.Json.JsonSerializer.Serialize(new {
            scope = "two real processes, synthetic file picks and clipboard, no guest or paint",
            rounds, toA = acks[0], toB = acks[1] - 1, p50Ms = Percentile(50), p95Ms = Percentile(95),
            p99Ms = Percentile(99), maxMs = latencies[^1]
        }));
    }

    internal static async Task Child()
    {
        var address = AccountPipe.TakeAddress() ?? throw new Exception("Missing account channel");
        Check(AccountPipe.TakeAddress() == null, "Channel leaked to child processes");
        using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(30));
        var token = timeout.Token;
        using var client = await AccountPipe.Connect(address, token);
        var browserAddress = AccountPipe.TakeAddress(browser: true);
        Check(browserAddress != null && browserAddress != address && AccountPipe.TakeAddress(browser: true) == null, "Browser route reused");
        using var browser = await AccountPipe.Connect(browserAddress!, token);
        await browser.Send("focus", token);
        Check(await browser.Read(token) == "opened", "Missing browser response");
        await browser.Send("link", token);
        await browser.SendLink("https://example.org/guide", token);
        Check(await browser.Read(token) == "opened", "Link was not acknowledged");
        Check(await client.Read(token) == "hide", "Missing hide request");
        await client.Send("hidden:idle", token);
        await client.Send(new string('x', 32), token);
        Check(await client.Read(token) == "project", "Missing project request");
        await client.SendWorkspace(await client.ReadWorkspace(token), token);
        Check(await client.Read(token) == "tile", "Missing tile request");
        await client.SendBounds(await client.ReadBounds(token), token);
        Check(await client.Read(token) == "stop", "Missing stop request");
    }

    internal static async Task Run()
    {
        using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(30));
        var token = timeout.Token;
        var start = ChildStart("--account-pipe-child");
        using var server = AccountPipe.Create(start);
        using var route = BrowserRelay.Prepare(start);
        using var browser = route.Take();
        using var child = Process.Start(start) ?? throw new Exception("Account window fixture did not start");
        await Task.WhenAll(server.Accept(child, token), browser.Accept(child, token));
        foreach (var invalid in new[] { "file:///C:/data", "https://user:pass@example.org", "https://localhost/",
            "https://login.tailscale.com/a/test", "https://login.tailscale.com/c/test", "https://claude.ai/magic-link/test",
            "https://api.workos.com/sso/test", "https://claude.com/cai/sso/test", "https://127.0.0.1/", "https://[::1]/", "https://test.local/", "https://example.org:8443/",
            "https://example.org/authorize", "https://example.org/code?token=1", "https://example.org/#token",
            "https://example.org/%6cogin", "https://example.org/" + new string('x', 2048) })
            await Reject<InvalidDataException>(browser.SendLink(invalid, token));
        Check(!BrowserRelay.Allows("login") && !BrowserRelay.Allows("paste") && BrowserRelay.Allows("focus"),
            "Unexpected request mode");
        Check(await browser.Read(token) == "focus", "Ordinary request crossed another command");
        await browser.Send("opened", token);
        Check(await browser.Read(token) == "link" && await browser.ReadLink(token) == "https://example.org/guide", "Unexpected link");
        await browser.Send("opened", token);
        Console.WriteLine("PASS separate browser relay: PID, peer, single-use address, frame and link restrictions");
        foreach (var invalid in new[] { "", "idle\n", "任务", new string('x', 33) })
            await Reject<InvalidDataException>(server.Send(invalid, token));
        await server.Send("hide", token);
        Check(await server.Read(token) == "hidden:idle", "Bad reply");
        Check(await server.Read(token) == new string('x', 32), "Lost frame boundary");

        var temp = Directory.CreateTempSubdirectory("haven-pipe-");
        try
        {
            var project = temp.CreateSubdirectory(Path.Combine("real", "共享 项目🌿")).FullName;
            foreach (var invalid in new[] { @"\\server\share", @"relative\project", Path.GetPathRoot(project)! })
                await Reject<InvalidDataException>(server.SendWorkspace(invalid, token));
            var link = new ProcessStartInfo(Path.Combine(Environment.SystemDirectory, "cmd.exe"))
            {
                WorkingDirectory = temp.FullName, UseShellExecute = false,
                ArgumentList = { "/d", "/c", "mklink", "/J", "alias", "real" },
            };
            using var junction = Process.Start(link) ?? throw new Exception("Could not start junction fixture");
            await junction.WaitForExitAsync(token);
            Check(junction.ExitCode == 0, "Failed to create test junction");
            var alias = Path.Combine(temp.FullName, "alias");
            try
            {
                await Reject<InvalidDataException>(server.SendWorkspace(alias, token));
                await Reject<InvalidDataException>(server.SendWorkspace(Path.Combine(alias, Path.GetFileName(project)), token));
            }
            finally
            {
                // Unlink the junction itself before recursively removing its parent.
                Directory.Delete(alias);
            }
            await server.Send("project", token);
            await server.SendWorkspace(project, token);
            Check(await server.ReadWorkspace(token) == project, "Lost Unicode project path");
        }
        finally { temp.Delete(recursive: true); }

        var area = new Rectangle(-1921, -80, 1921, 1080);
        var left = AccountPipe.Half(area, true);
        var right = AccountPipe.Half(area, false);
        Check(left == new Rectangle(-1921, -80, 960, 1080) && right == new Rectangle(-961, -80, 961, 1080),
            "Odd monitor width lost pixels or overlapped");
        await server.Send("tile", token);
        await server.SendBounds(right, token);
        Check(await server.ReadBounds(token) == right, "Lost negative window coordinates");

        // Even another process running the same executable under the same user
        // cannot speak for the child whose handle the launcher retained.
        var other = new ProcessStartInfo();
        using (var pending = AccountPipe.Create(other))
        {
            var address = other.Environment["NATIVECAGE_ACCOUNT_PIPE"]!;
            Check(address != start.Environment["NATIVECAGE_ACCOUNT_PIPE"], "Reused channel name");
            var accept = pending.Accept(child, token);
            using var impostor = new NamedPipeClientStream(".", address.Split(':')[1], PipeDirection.InOut, PipeOptions.Asynchronous);
            await impostor.ConnectAsync(5000, token);
            await Reject<IOException>(accept);
        }
        await server.Send("stop", token);
        await child.WaitForExitAsync(token);
        Check(child.ExitCode == 0, "Account window fixture failed");
        await Reject<IOException>(server.Read(token));

        await Reject<InvalidDataException>(AccountPipe.Connect("1:arbitrary", token));
        var name = "NativeCage-Account-" + Guid.NewGuid().ToString("N");
        using (var wrongParent = new NamedPipeServerStream(name, PipeDirection.InOut, 1,
            PipeTransmissionMode.Byte, PipeOptions.Asynchronous | PipeOptions.CurrentUserOnly))
        {
            var accept = wrongParent.WaitForConnectionAsync(token);
            await Reject<IOException>(AccountPipe.Connect($"2147483647:{name}", token));
            await accept;
        }

        using var self = Process.GetCurrentProcess();
        foreach (byte[] bad in new byte[][] { [0], [33], [1, 255], [1, 10] })
        {
            using var pending = AccountPipe.Create(other);
            var accept = pending.Accept(self, token);
            var address = other.Environment["NATIVECAGE_ACCOUNT_PIPE"]!;
            using var raw = new NamedPipeClientStream(".", address.Split(':')[1], PipeDirection.InOut, PipeOptions.Asynchronous);
            await raw.ConnectAsync(5000, token);
            await accept;
            using var current = WindowsIdentity.GetCurrent();
            var security = raw.GetAccessControl();
            Check(current.Owner != null && current.Owner.Equals(security.GetOwner(typeof(SecurityIdentifier))),
                "Pipe owner differs from the client's default token owner");
            var rules = security.GetAccessRules(true, false, typeof(SecurityIdentifier));
            var allow = rules.OfType<PipeAccessRule>().Where(rule => rule.AccessControlType == AccessControlType.Allow).ToArray();
            Check(allow.Length == 1 && allow[0].IdentityReference.Equals(current.User),
                "Only the launching user's SID should be granted access");
            Check(rules.OfType<PipeAccessRule>().Any(rule => rule.AccessControlType == AccessControlType.Deny &&
                ((SecurityIdentifier)rule.IdentityReference).IsWellKnown(WellKnownSidType.NetworkSid)),
                "Remote network logons were not excluded");
            // Exercise the streaming contract even with no kernel buffering.
            // Never make the test wait for a write before it starts reading.
            var rejected = Reject<InvalidDataException>(pending.Read(token));
            await raw.WriteAsync(bad, token);
            await rejected;
        }
        using var waiting = AccountPipe.Create(other);
        await Reject<OperationCanceledException>(waiting.Accept(self, new CancellationToken(canceled: true)));
        Console.WriteLine("PASS account pipe: child exchange, EOF, cancellation, peer PIDs and frame bounds");
        await CheckWarmSwitch();
    }
}
