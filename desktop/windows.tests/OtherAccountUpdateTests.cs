using System.ComponentModel;
using System.Diagnostics;
using System.Runtime.InteropServices;
using System.Runtime.Versioning;
using System.Security.AccessControl;
using System.Security.Cryptography;
using System.Security.Principal;
using Cage.Windows;

// A failed, cancelled or rolled-back update must leave other Windows accounts
// alone. Two throwaway standard accounts, alice-test and bob-test, run the
// same shared program folder the update is rolling back, and keep their own
// files, an earlier update backup and a scheduled task. The accounts exist
// only for this test, on an elevated disposable machine, and are removed at
// the end; everything else lives in one isolated folder on the system drive.
[SupportedOSPlatform("windows")]
internal static class OtherAccountUpdateTests
{
    // ci-windows-build.ps1 sets this so the GitHub job cannot quietly skip.
    private const string Required = "CAGE_REQUIRE_ACCOUNT_ISOLATION_TEST";

    // Runs as a test account: report who this is, then stay until released.
    public static async Task Wait(string home)
    {
        using (var identity = WindowsIdentity.GetCurrent())
        {
            var administrator = new WindowsPrincipal(identity).IsInRole(new SecurityIdentifier(WellKnownSidType.BuiltinAdministratorsSid, null));
            File.WriteAllText(Path.Combine(home, "started"), identity.User!.Value + "|" + (administrator ? "administrator" : "standard"));
        }
        using var deadline = new CancellationTokenSource(TimeSpan.FromMinutes(3));
        while (!File.Exists(Path.Combine(home, "release"))) await Task.Delay(50, deadline.Token);
    }

    public static async Task Run()
    {
        var actions = Environment.GetEnvironmentVariable("GITHUB_ACTIONS") == "true";
        string? skip = null;
        using (var self = WindowsIdentity.GetCurrent())
            if (!new WindowsPrincipal(self).IsInRole(new SecurityIdentifier(WellKnownSidType.BuiltinAdministratorsSid, null)))
                skip = "creating the two local test accounts needs an elevated session";
        if (skip == null && !actions && Environment.GetEnvironmentVariable("CAGE_DISPOSABLE_MACHINE") != "1")
            skip = "local test accounts are only created on a disposable machine (GitHub Actions or CAGE_DISPOSABLE_MACHINE=1)";
        if (skip != null)
        {
            if (Environment.GetEnvironmentVariable(Required) == "1") throw new Exception("Other-account update isolation test could not run: " + skip);
            if (actions) Console.WriteLine("::warning title=Other-account update isolation skipped::" + skip);
            Console.WriteLine("SKIP other-account update isolation: " + skip + ".");
            return;
        }

        var checks = 0;
        void Check(bool condition, string message) { checks++; if (!condition) throw new Exception(message); }
        var root = Path.Combine(Path.GetPathRoot(Environment.SystemDirectory)!, "cage-account-test-" + Guid.NewGuid().ToString("N"));
        var accounts = new List<TestAccount>();
        var started = new List<(Process process, string home)>();
        string? task = null;
        try
        {
            // Never reuse or remove an account this run did not create.
            foreach (var name in new[] { "alice-test", "bob-test" }) accounts.Add(TestAccount.Create(name));
            var (alice, bob) = (accounts[0], accounts[1]);
            using var me = WindowsIdentity.GetCurrent();
            PrivateDirectory(root, me.User!);
            // The shared program folder the update installed and now rolls back.
            var program = Path.Combine(root, "program");
            PrivateDirectory(program, me.User!, (alice.Sid, FileSystemRights.ReadAndExecute), (bob.Sid, FileSystemRights.ReadAndExecute));
            InstallProgram(program);
            // This account's existing backup, from which rollback restores.
            var backup = Path.Combine(root, "backup");
            PrivateDirectory(backup, me.User!);
            InstallProgram(backup);
            var aliceHome = Path.Combine(root, alice.Name);
            PrivateDirectory(aliceHome, me.User!, (alice.Sid, FileSystemRights.Modify));
            File.WriteAllText(Path.Combine(aliceHome, "work.txt"), "alice-test fictional project notes");
            var bobHome = Path.Combine(root, bob.Name);
            PrivateDirectory(bobHome, me.User!, (bob.Sid, FileSystemRights.Modify));
            File.WriteAllText(Path.Combine(bobHome, "work.txt"), "bob-test fictional project notes");
            var bobBackup = Path.Combine(bobHome, "updates", "previous-" + Guid.NewGuid());
            Directory.CreateDirectory(bobBackup);
            File.WriteAllBytes(Path.Combine(bobBackup, "NativeCage.exe"), RandomNumberGenerator.GetBytes(4096));
            var selfHome = Path.Combine(root, "this account");
            PrivateDirectory(selfHome, me.User!);

            task = @"\CageAccountTest-" + Guid.NewGuid().ToString("N");
            RegisterTask(task, bob, root);
            var bobTask = QueryTask(task);
            var principals = TaskPrincipals(bobTask);
            Check(principals.Count > 0 && principals.All(principal => principal == bob.Sid),
                $"bob-test's scheduled task was not registered for bob-test ({bob.Sid.Value}); principals [{string.Join(", ", principals.Select(principal => principal?.Value ?? "unresolved"))}]; schtasks reported:\n{bobTask.Trim()}");

            // alice-test runs the shared launcher itself; bob-test runs another
            // program image from inside the installation.
            var aliceApp = StartAs(alice, Path.Combine(program, "NativeCage.exe"), aliceHome, started);
            var bobChild = StartAs(bob, Path.Combine(program, "resources", "ncage.exe"), bobHome, started);
            foreach (var (account, process, home) in new[] { (alice, aliceApp, aliceHome), (bob, bobChild, bobHome) })
            {
                var report = await Started(process, home);
                Check(report == account.Sid.Value + "|standard", account.Name + " did not run as its own standard account: " + report);
            }
            // This account's own candidate App, which rollback must stop.
            var ownApp = Process.Start(Account(Path.Combine(program, "NativeCage.exe"), selfHome))!;
            started.Add((ownApp, selfHome));
            Check((await Started(ownApp, selfHome)).StartsWith(me.User!.Value + "|"), "fixture App did not run as this account");

            var before = Snapshot(root, program, backup, aliceHome, bobHome);
            Check(UpdateRecovery.OwnedByCurrentUser(ownApp), "rollback did not recognise this account's own App");
            Check(!UpdateRecovery.OwnedByCurrentUser(aliceApp), "rollback treated alice-test's App as this account's");
            Check(!UpdateRecovery.OwnedByCurrentUser(bobChild), "rollback treated bob-test's process as this account's");

            // Rollback: stop this account's candidate App, and only that.
            Check(await UpdateRecovery.StopInstalledApps(program), "rollback left this account's candidate App running");
            Check(ownApp.WaitForExit(10000), "this account's candidate App kept running");
            Check(!aliceApp.HasExited, "rollback stopped alice-test's App from the shared program folder");
            Check(!bobChild.HasExited, "rollback stopped bob-test's process from the shared program folder");

            // Failure: other accounts still run from the folder, so rollback
            // must stop before it moves any program file.
            string? refused = null;
            try { await UpdateRecovery.WaitForInstalledProcesses(program, TimeSpan.FromSeconds(1)); }
            catch (IOException error) { refused = error.Message; }
            Check(refused != null, "rollback continued while other accounts still ran from the installation");
            Check(!aliceApp.HasExited && !bobChild.HasExited, "a refused rollback stopped another account's process");

            // A candidate left running in the failed folder: stop this
            // account's processes and the old controller, never another account's.
            await UpdateRecovery.StopDetachedCandidate(backup, program, TimeSpan.FromSeconds(1));
            Check(!aliceApp.HasExited && !bobChild.HasExited, "detached-candidate cleanup stopped another account's process");

            // Cancel: this run removes only its own staged folder.
            var stage = Path.Combine(root, "cancelled stage");
            PrivateDirectory(stage, me.User!);
            File.WriteAllText(Path.Combine(stage, "NativeCage-setup.exe"), "fictional cancelled download");
            UpdateRecovery.CleanupDirectory(stage);
            Check(!Directory.Exists(stage), "a cancelled update left its own staged folder");

            var after = Snapshot(root, program, backup, aliceHome, bobHome);
            foreach (var (path, hash) in before)
                Check(after.TryGetValue(path, out var now) && now == hash, "an update failure, cancel or rollback changed or removed " + path);
            foreach (var path in after.Keys)
                Check(before.ContainsKey(path), "an update failure, cancel or rollback added " + path);
            Check(QueryTask(task) == bobTask, "an update failure, cancel or rollback changed bob-test's scheduled task");
            Check(!aliceApp.HasExited && !bobChild.HasExited, "another account's process exited during the update");

            foreach (var (process, home) in started) File.WriteAllText(Path.Combine(home, "release"), "release");
            Check(aliceApp.WaitForExit(30000) && aliceApp.ExitCode == 0, "alice-test's App did not finish normally");
            Check(bobChild.WaitForExit(30000) && bobChild.ExitCode == 0, "bob-test's process did not finish normally");
            Console.WriteLine($"Windows update across accounts: {checks} checks passed with two standard test accounts.");
        }
        finally
        {
            foreach (var (process, home) in started)
            {
                try { if (Directory.Exists(home)) File.WriteAllText(Path.Combine(home, "release"), "release"); } catch (IOException) { }
                try { if (!process.WaitForExit(5000)) { process.Kill(); process.WaitForExit(10000); } }
                catch (Exception error) when (error is InvalidOperationException or Win32Exception) { }
                process.Dispose();
            }
            if (task != null) Tool("schtasks.exe", ["/Delete", "/TN", task, "/F"], allowFailure: true);
            foreach (var account in accounts) account.Delete();
            try { if (Directory.Exists(root)) Directory.Delete(root, true); }
            catch (Exception error) when (error is IOException or UnauthorizedAccessException) { Console.WriteLine("::warning title=Test folder cleanup::" + root + " was kept: " + error.Message); }
        }
    }

    private static void InstallProgram(string app)
    {
        var resources = Path.Combine(app, "resources");
        Directory.CreateDirectory(resources);
        foreach (var file in Directory.EnumerateFiles(AppContext.BaseDirectory))
        {
            File.Copy(file, Path.Combine(app, Path.GetFileName(file)));
            File.Copy(file, Path.Combine(resources, Path.GetFileName(file)));
        }
        File.Copy(Environment.ProcessPath!, Path.Combine(app, "NativeCage.exe"), true);
        File.Copy(Environment.ProcessPath!, Path.Combine(resources, "ncage.exe"), true);
        File.WriteAllText(Path.Combine(app, "NativeCage.install-id"), "io.github.rumpelpalmour757.nativecage");
    }

    // The current user, SYSTEM and Administrators, plus the given accounts;
    // nothing inherited from the system drive.
    private static void PrivateDirectory(string path, SecurityIdentifier owner, params (SecurityIdentifier sid, FileSystemRights rights)[] grants)
    {
        var security = new DirectorySecurity();
        security.SetAccessRuleProtection(true, false);
        const InheritanceFlags inherit = InheritanceFlags.ContainerInherit | InheritanceFlags.ObjectInherit;
        foreach (var sid in new[] { owner, new SecurityIdentifier(WellKnownSidType.LocalSystemSid, null), new SecurityIdentifier(WellKnownSidType.BuiltinAdministratorsSid, null) })
            security.AddAccessRule(new FileSystemAccessRule(sid, FileSystemRights.FullControl, inherit, PropagationFlags.None, AccessControlType.Allow));
        foreach (var (sid, rights) in grants)
            security.AddAccessRule(new FileSystemAccessRule(sid, rights, inherit, PropagationFlags.None, AccessControlType.Allow));
        var directory = new DirectoryInfo(path);
        if (directory.Exists) throw new IOException("refusing to reuse an existing test folder: " + path);
        directory.Create(security);
    }

    private static ProcessStartInfo Account(string executable, string home)
    {
        var start = new ProcessStartInfo(executable) { UseShellExecute = false, CreateNoWindow = true, WorkingDirectory = home };
        start.ArgumentList.Add("account-wait");
        start.ArgumentList.Add(home);
        start.Environment["TEMP"] = start.Environment["TMP"] = home;
        // The test accounts find the same .NET runtime this test runs on.
        start.Environment["DOTNET_ROOT"] = Path.GetFullPath(Path.Combine(RuntimeEnvironment.GetRuntimeDirectory(), "..", "..", ".."));
        return start;
    }

    private static Process StartAs(TestAccount account, string executable, string home, List<(Process, string)> started)
    {
        var start = Account(executable, home);
        start.UserName = account.Name;
        start.Domain = ".";
        start.PasswordInClearText = account.Password;
        start.LoadUserProfile = false;
        var process = Process.Start(start)!;
        started.Add((process, home));
        return process;
    }

    private static async Task<string> Started(Process process, string home)
    {
        var report = Path.Combine(home, "started");
        var deadline = DateTime.UtcNow.AddSeconds(60);
        while (!File.Exists(report))
        {
            if (process.HasExited) throw new Exception($"test account process {Path.GetFileName(home)} exited with 0x{process.ExitCode:X8} before it started");
            if (DateTime.UtcNow >= deadline) throw new TimeoutException("test account process did not start: " + Path.GetFileName(home));
            await Task.Delay(50);
        }
        await Task.Delay(100);
        return File.ReadAllText(report);
    }

    // Every file under the isolated root by relative path and content hash.
    private static Dictionary<string, string> Snapshot(string root, params string[] directories)
    {
        var result = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
        foreach (var directory in directories)
            foreach (var file in Directory.EnumerateFiles(directory, "*", SearchOption.AllDirectories))
            {
                var name = Path.GetFileName(file);
                // The old controller reports that it was asked to stop; that is
                // rollback talking to this account's backup, not a change to it.
                if (name is "controller-invoked" or "profile-invoked") continue;
                using var stream = File.OpenRead(file);
                result[Path.GetRelativePath(root, file)] = Convert.ToHexString(SHA256.HashData(stream));
            }
        return result;
    }

    private static void RegisterTask(string name, TestAccount account, string root)
    {
        // An interactive-token task needs no stored password and never runs
        // here: its only trigger is in 2099.
        var xml = Path.Combine(root, "bob-test-task.xml");
        File.WriteAllText(xml, $"""
            <?xml version="1.0" encoding="UTF-16"?>
            <Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
              <RegistrationInfo><Description>Fictional task of a temporary test account</Description></RegistrationInfo>
              <Triggers><TimeTrigger><StartBoundary>2099-01-01T00:00:00</StartBoundary><Enabled>true</Enabled></TimeTrigger></Triggers>
              <Principals><Principal id="Author"><UserId>{account.Sid.Value}</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>
              <Settings><Enabled>true</Enabled></Settings>
              <Actions Context="Author"><Exec><Command>%SystemRoot%\System32\cmd.exe</Command><Arguments>/c exit 0</Arguments></Exec></Actions>
            </Task>
            """, System.Text.Encoding.Unicode);
        Tool("schtasks.exe", ["/Create", "/TN", name, "/XML", xml]);
        File.Delete(xml);
    }

    private static string QueryTask(string name) => Tool("schtasks.exe", ["/Query", "/TN", name, "/XML"]);

    // The account of every <Principal><UserId> in the task XML, as a SID:
    // Task Scheduler may report the SID it was given or a translated
    // COMPUTER\name. A principal without a UserId, one that does not resolve,
    // or output that is not task XML gives null, which never equals a test
    // account, so the caller fails and shows what schtasks reported.
    private static List<SecurityIdentifier?> TaskPrincipals(string xml)
    {
        System.Xml.Linq.XDocument task;
        try { task = System.Xml.Linq.XDocument.Parse(xml.Trim()); }
        catch (System.Xml.XmlException) { return [null]; }
        return task.Descendants().Where(element => element.Name.LocalName == "Principal")
            .Select(principal => principal.Elements().FirstOrDefault(element => element.Name.LocalName == "UserId")?.Value.Trim())
            .Select(ResolveAccount).ToList();
    }

    private static SecurityIdentifier? ResolveAccount(string? value)
    {
        if (string.IsNullOrEmpty(value)) return null;
        try
        {
            if (value.StartsWith("S-1-", StringComparison.OrdinalIgnoreCase)) return new SecurityIdentifier(value);
            return (SecurityIdentifier)new NTAccount(value).Translate(typeof(SecurityIdentifier));
        }
        catch (SystemException) { return null; }
    }

    // Every tool call is bounded; schtasks must never wait for a password prompt.
    private static string Tool(string file, string[] arguments, bool allowFailure = false)
    {
        var start = new ProcessStartInfo(Path.Combine(Environment.SystemDirectory, file)) {
            UseShellExecute = false, CreateNoWindow = true, RedirectStandardInput = true, RedirectStandardOutput = true, RedirectStandardError = true,
        };
        foreach (var argument in arguments) start.ArgumentList.Add(argument);
        using var process = Process.Start(start)!;
        process.StandardInput.Close();
        var output = process.StandardOutput.ReadToEndAsync();
        var error = process.StandardError.ReadToEndAsync();
        if (!process.WaitForExit(60000))
        {
            process.Kill(true);
            throw new TimeoutException(file + " did not finish within 60 seconds");
        }
        process.WaitForExit();
        if (process.ExitCode != 0 && !allowFailure)
            throw new Exception($"{file} {string.Join(' ', arguments)} exited {process.ExitCode}: {error.Result.Trim()}");
        return output.Result;
    }

    private sealed class TestAccount
    {
        public required string Name { get; init; }
        public required string Password { get; init; }
        public required SecurityIdentifier Sid { get; init; }

        public static TestAccount Create(string name)
        {
            const string alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789";
            var password = "Aa1!" + string.Concat(RandomNumberGenerator.GetBytes(24).Select(value => alphabet[value % alphabet.Length]));
            var info = new UserInfo1 {
                Name = name, Password = password, Privilege = 1 /* USER_PRIV_USER */,
                Comment = "Temporary Cage update isolation test account",
                Flags = 0x1 | 0x40 | 0x10000, // UF_SCRIPT, UF_PASSWD_CANT_CHANGE, UF_DONT_EXPIRE_PASSWD
            };
            var status = NetUserAdd(null, 1, ref info, out _);
            if (status == 2224 /* NERR_UserExists */)
                throw new Exception($"local account {name} already exists; this test neither reuses nor removes an account it did not create");
            if (status != 0) throw new Win32Exception(status, "could not create test account " + name);
            var account = new TestAccount { Name = name, Password = password, Sid = (SecurityIdentifier)new NTAccount(Environment.MachineName, name).Translate(typeof(SecurityIdentifier)) };
            try
            {
                var users = new SecurityIdentifier(WellKnownSidType.BuiltinUsersSid, null);
                var group = users.Translate(typeof(NTAccount)).Value.Split('\\')[^1];
                var sid = new byte[account.Sid.BinaryLength];
                account.Sid.GetBinaryForm(sid, 0);
                var pinned = GCHandle.Alloc(sid, GCHandleType.Pinned);
                try
                {
                    var member = new LocalGroupMember { Sid = pinned.AddrOfPinnedObject() };
                    status = NetLocalGroupAddMembers(null, group, 0, ref member, 1);
                }
                finally { pinned.Free(); }
                if (status != 0 && status != 1378 /* ERROR_MEMBER_IN_ALIAS */) throw new Win32Exception(status, "could not add test account to Users");
            }
            catch { account.Delete(); throw; }
            return account;
        }

        public void Delete()
        {
            var status = NetUserDel(null, Name);
            if (status != 0 && status != 2221 /* NERR_UserNotFound */) Console.WriteLine($"::warning title=Test account cleanup::could not remove {Name} ({status})");
        }
    }

    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    private struct UserInfo1
    {
        public string Name;
        public string Password;
        public uint PasswordAge;
        public uint Privilege;
        public string? HomeDirectory;
        public string? Comment;
        public uint Flags;
        public string? ScriptPath;
    }

    [StructLayout(LayoutKind.Sequential)]
    private struct LocalGroupMember { public IntPtr Sid; }

    [DllImport("netapi32.dll", CharSet = CharSet.Unicode)]
    private static extern int NetUserAdd(string? server, int level, ref UserInfo1 info, out int error);
    [DllImport("netapi32.dll", CharSet = CharSet.Unicode)]
    private static extern int NetUserDel(string? server, string name);
    [DllImport("netapi32.dll", CharSet = CharSet.Unicode)]
    private static extern int NetLocalGroupAddMembers(string? server, string group, int level, ref LocalGroupMember member, int count);
}
