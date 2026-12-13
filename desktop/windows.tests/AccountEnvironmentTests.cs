using Cage.Windows;

internal static class AccountEnvironmentTests
{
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
            var marker = Path.Combine(Path.GetDirectoryName(pathA)!, "account-environment.json");
            File.Copy(marker, Path.Combine(Path.GetDirectoryName(pathB)!, "account-environment.json"), true);
            Reject(() => reopened.Launch(b, Environment.ProcessPath!));
            Require(reopened.List(out skipped).Single() == a && skipped == 1, "one broken profile must not hide others");
            Require(File.ReadAllText(pathB) == "B only" && File.ReadAllText(Path.Combine(legacy, "config.json")) == "ordinary", "modified data while checking");
            Console.WriteLine("PASS account environments: independent launches, reopen, labels and damaged metadata");
        }
        finally { Directory.Delete(home, true); }
    }
}
