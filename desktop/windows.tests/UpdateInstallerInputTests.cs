using System.Diagnostics;
using System.IO.Pipes;
using System.Text.Json;
using Cage.Windows;

// The update helper reads its plan and COMMIT from the App through standard
// input. An App that stops answering while keeping that pipe open must not
// keep the helper, its backup and the folder's update lock forever.
internal static class UpdateInstallerInputTests
{
    private static readonly TimeSpan Limit = TimeSpan.FromSeconds(2);
    // The defect blocks without end; this only absorbs a slow CI runner.
    private static readonly TimeSpan Slack = TimeSpan.FromSeconds(20);

    // Entry point for the child process: the same Run the shipped helper uses,
    // reading the real Console.In, with a short input limit.
    public static int Helper(string limitMilliseconds) =>
        UpdateInstaller.Run(null, Console.In, TimeSpan.FromMilliseconds(int.Parse(limitMilliseconds))).GetAwaiter().GetResult();

    public static async Task Run()
    {
        var assertions = 0;
        void Check(bool condition, string message) { assertions++; if (!condition) throw new Exception(message); }
        var savedProfile = Environment.GetEnvironmentVariable("NATIVECAGE_CONFIG");
        var root = Path.Combine(Path.GetTempPath(), "cage-helper-input-" + Guid.NewGuid().ToString("N"));
        Directory.CreateDirectory(root);
        try
        {
            // S5 in process: a reader built like Console.In (a synchronized
            // StreamReader over an anonymous pipe) whose writer stays open and silent.
            Environment.SetEnvironmentVariable("NATIVECAGE_CONFIG", Path.Combine(root, "in-process", "config.json"));
            Directory.CreateDirectory(Path.Combine(root, "in-process"));
            using (var pipe = new AppPipe())
            {
                var watch = Stopwatch.StartNew();
                var run = Task.Run(() => UpdateInstaller.Run(null, pipe.Reader, Limit));
                int? exit = null;
                try { exit = await run.WaitAsync(Limit + Slack); }
                catch (TimeoutException) { }
                watch.Stop();
                if (exit == null)
                {
                    // Unblock the stuck read so this test process can continue.
                    pipe.Close();
                    try { await run.WaitAsync(TimeSpan.FromSeconds(10)); } catch (Exception) { }
                }
                Check(exit != null, $"helper input wait outlasted its {Limit.TotalSeconds:0} s limit while the App kept the pipe open ({watch.Elapsed.TotalSeconds:0.0} s)");
                Check(exit == 1, $"a helper that timed out waiting for its plan returned {exit}");
                Check(watch.Elapsed >= Limit - TimeSpan.FromMilliseconds(200), $"helper gave up before its input limit ({watch.Elapsed.TotalMilliseconds:0} ms)");
                Check(LastResultFailed(Path.Combine(root, "in-process")), "a timed-out helper did not record a failed update");
            }

            // S5 with the real process boundary: the helper's standard input
            // is a pipe that stays open and silent.
            var silent = Path.Combine(root, "silent");
            using (var helper = StartHelper(silent))
            {
                var watch = Stopwatch.StartNew();
                var exited = await Exited(helper, Limit + Slack);
                watch.Stop();
                if (!exited) { helper.Kill(true); await helper.WaitForExitAsync(); }
                Check(exited, $"helper process with a silent open input pipe was still running after {watch.Elapsed.TotalSeconds:0} s (limit {Limit.TotalSeconds:0} s)");
                Check(helper.ExitCode == 1, $"a silent App left the helper with exit code {helper.ExitCode}");
                Check(LastResultFailed(silent), "the abandoned helper did not record a failed update");
                GC.KeepAlive(helper.StandardInput);
            }

            // The reader the helper uses, over a real pipe whose writer stays open.
            async Task<Exception?> Fails(Task task)
            {
                try { await task.WaitAsync(Limit + Slack); return null; }
                catch (Exception error) { return error; }
            }
            using (var pipe = new AppPipe())
            {
                var input = new HelperInput(pipe.Reader, Limit);
                var watch = Stopwatch.StartNew();
                var first = input.ReadLine();
                await Task.Delay(300);
                pipe.Writer.WriteLine("{\"plan\":1}");
                Check(await first.WaitAsync(Slack) == "{\"plan\":1}", "a plan sent before the deadline was not read");
                // Normal success: COMMIT arrives in time.
                pipe.Writer.WriteLine("COMMIT");
                Check(await input.ReadLine().WaitAsync(Slack) == "COMMIT", "COMMIT sent before the deadline was not read");
                // S6: READY was answered by silence. The deadline counts from the
                // start of the conversation, not from the last line.
                var error = await Fails(input.ReadLine());
                watch.Stop();
                Check(error is TimeoutException, $"a silent App did not time out the helper input ({error?.GetType().Name ?? "line returned"})");
                Check(watch.Elapsed >= Limit - TimeSpan.FromMilliseconds(200) && watch.Elapsed < Limit + Slack,
                    $"helper input deadline was not one bound for the whole conversation ({watch.Elapsed.TotalMilliseconds:0} ms)");
                // A later read after the deadline fails at once rather than waiting again.
                var again = Stopwatch.StartNew();
                Check(await Fails(input.ReadLine()) is TimeoutException && again.Elapsed < TimeSpan.FromSeconds(5), "a read after the deadline waited again");
            }
            using (var pipe = new AppPipe())
            {
                // Explicit cancellation ends the wait at once, well before the limit.
                var input = new HelperInput(pipe.Reader, TimeSpan.FromMinutes(5));
                using var cancel = new CancellationTokenSource(TimeSpan.FromMilliseconds(300));
                var watch = Stopwatch.StartNew();
                var error = await Fails(input.ReadLine(cancel.Token));
                Check(error is OperationCanceledException && watch.Elapsed < TimeSpan.FromSeconds(10),
                    $"cancelling the helper input did not end the wait ({error?.GetType().Name ?? "line returned"}, {watch.Elapsed.TotalMilliseconds:0} ms)");
                // The App closing its end is a cancel, read as end of input.
                pipe.Close();
                Check(await input.ReadLine().WaitAsync(Slack) == null, "a closed input pipe was not read as end of input");
            }

            // Explicit cancellation: the App closes the pipe before sending a plan.
            var cancelled = Path.Combine(root, "cancelled");
            using (var helper = StartHelper(cancelled))
            {
                helper.StandardInput.Close();
                var exited = await Exited(helper, Slack);
                if (!exited) { helper.Kill(true); await helper.WaitForExitAsync(); }
                Check(exited, "helper kept running after the App closed its input");
                Check(helper.ExitCode == 1, $"a cancelled helper returned {helper.ExitCode}");
            }
        }
        finally
        {
            Environment.SetEnvironmentVariable("NATIVECAGE_CONFIG", savedProfile);
            try { Directory.Delete(root, true); } catch (IOException) { } catch (UnauthorizedAccessException) { }
        }
        Console.WriteLine($"Windows update helper input: {assertions} assertions passed.");
    }

    private static Process StartHelper(string profile)
    {
        Directory.CreateDirectory(profile);
        var start = new ProcessStartInfo(Environment.ProcessPath!) { UseShellExecute = false, RedirectStandardInput = true, RedirectStandardOutput = true };
        start.ArgumentList.Add("install-update-helper");
        start.ArgumentList.Add(((int)Limit.TotalMilliseconds).ToString());
        start.Environment["NATIVECAGE_CONFIG"] = Path.Combine(profile, "config.json");
        return Process.Start(start) ?? throw new IOException("could not start the helper fixture");
    }

    private static async Task<bool> Exited(Process process, TimeSpan limit)
    {
        try { await process.WaitForExitAsync().WaitAsync(limit); return true; }
        catch (TimeoutException) { return false; }
    }

    private static bool LastResultFailed(string profile)
    {
        var path = Path.Combine(profile, "updates", "last-result.json");
        if (!File.Exists(path)) return false;
        using var document = JsonDocument.Parse(File.ReadAllText(path));
        return document.RootElement.GetProperty("success").GetBoolean() == false;
    }

    // The App's end of the helper's standard input, and a reader built like
    // Console.In: a synchronized StreamReader over an anonymous pipe.
    private sealed class AppPipe : IDisposable
    {
        private readonly AnonymousPipeServerStream server = new(PipeDirection.Out, HandleInheritability.None);
        private readonly AnonymousPipeClientStream client;
        public AppPipe()
        {
            client = new AnonymousPipeClientStream(PipeDirection.In, server.ClientSafePipeHandle);
            Reader = TextReader.Synchronized(new StreamReader(client));
            Writer = new StreamWriter(server) { AutoFlush = true };
        }
        public TextReader Reader { get; }
        public StreamWriter Writer { get; }
        // Closing the App's end first lets a read left behind finish with end
        // of input; disposing the synchronized reader first would wait for it.
        public void Close() => server.Dispose();
        public void Dispose()
        {
            Close();
            client.Dispose();
        }
    }
}
