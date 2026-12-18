using System.Diagnostics;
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

    internal static async Task Child()
    {
        var address = AccountPipe.TakeAddress() ?? throw new Exception("Missing account channel");
        Check(AccountPipe.TakeAddress() == null, "Channel leaked to child processes");
        using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(30));
        var token = timeout.Token;
        using var client = await AccountPipe.Connect(address, token);
        Check(await client.Read(token) == "hide", "Missing hide request");
        await client.Send("hidden:idle", token);
        await client.Send(new string('x', 32), token);
        Check(await client.Read(token) == "stop", "Missing stop request");
    }

    internal static async Task Run()
    {
        using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(30));
        var token = timeout.Token;
        var start = new ProcessStartInfo(Environment.ProcessPath!) { UseShellExecute = false };
        if (Path.GetFileNameWithoutExtension(start.FileName).Equals("dotnet", StringComparison.OrdinalIgnoreCase))
            start.ArgumentList.Add(typeof(AccountPipeTests).Assembly.Location);
        start.ArgumentList.Add("--account-pipe-child");
        using var server = AccountPipe.Create(start);
        using var child = Process.Start(start) ?? throw new Exception("Account window fixture did not start");
        await server.Accept(child, token);
        foreach (var invalid in new[] { "", "idle\n", "任务", new string('x', 33) })
            await Reject<InvalidDataException>(server.Send(invalid, token));
        await server.Send("hide", token);
        Check(await server.Read(token) == "hidden:idle", "Bad reply");
        Check(await server.Read(token) == new string('x', 32), "Lost frame boundary");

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
    }
}
