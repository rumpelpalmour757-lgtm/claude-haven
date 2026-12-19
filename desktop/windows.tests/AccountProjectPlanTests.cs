using Cage.Windows;

internal static class AccountProjectPlanTests
{
    internal static void Run()
    {
        static void Check(bool ok)
        {
            if (!ok) throw new Exception("Project recipient check failed");
        }
        static void Reject(Action action)
        {
            try { action(); } catch (InvalidDataException) { return; }
            throw new Exception("Unsafe project selection accepted");
        }

        var a = new AccountEnvironment("1234567890ab", "开发 A");
        var b = new AccountEnvironment("abcdef012345", "开发 B");
        var c = new AccountEnvironment("d123456789ab", "资料");
        var plan = new AccountProjectPlan([a, b, c]);
        Check(!plan.Allows([], false));
        Check(!plan.Allows([a, a], false));
        Check(!plan.Allows([a with { Name = "other" }], false));
        Check(!plan.Allows([b with { Id = "fedcba123456" }], false));
        Reject(() => new AccountProjectPlan([a, b with { Name = "开发 ａ" }]));
        Reject(() => new AccountProjectPlan([a, b with { Id = a.Id }]));
        Check(plan.Allows([a], false));
        Check(!plan.Allows([a, b], false));
        Check(plan.Allows([a, b], true));
        Check(!plan.Allows([a], true) && !plan.Allows([a, b, c], true));
        var pair = new[] { a, b };
        plan.Acknowledge(pair);
        pair[1] = c;
        Check(plan.Allows([a, b], false));
        Check(!plan.Allows(pair, false));
        plan.Acknowledge([]);
        Check(!plan.Allows([a, b], false));
        if (OperatingSystem.IsWindows())
        {
            var temp = Directory.CreateTempSubdirectory("haven-shared-project-");
            try
            {
                var first = temp.CreateSubdirectory("项目").FullName;
                var second = temp.CreateSubdirectory("其他").FullName;
                using var selected = Backend.OpenProjectFolder(first);
                Reject(() => Backend.OpenProjectFolder(second, selected).Dispose());
                using var pin = Backend.OpenProjectFolder(first, selected);
                var file = Path.Combine(first, "note.txt");
                File.WriteAllText(file, "edited");
                Check(File.ReadAllText(file) == "edited");
                Reject(() => Backend.OpenProjectFolder(file).Dispose());
            }
            finally { temp.Delete(true); }
        }
        Console.WriteLine("PASS project grants: exact recipients, changed selection, multi-writer consent and directory identity");
    }
}
