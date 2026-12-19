using Cage.Windows;

internal static class AccountQueueTests
{
    internal static void Run()
    {
        static void Check(bool value)
        {
            if (!value) throw new Exception("unsafe account queue transition");
        }
        static void Reject(Action action)
        {
            try { action(); }
            catch (InvalidOperationException) { return; }
            throw new Exception("second selection displaced an account");
        }
        var a = new AccountEnvironment("1234567890ab", "work");
        var b = new AccountEnvironment("abcdef012345", "personal");
        var sessions = new AccountWindows<AccountQueue>();
        var left = new AccountQueue();
        var right = new AccountQueue();
        left.Begin(a);
        right.Begin(b);
        sessions.Attach(a, left);
        sessions.Attach(b, right);
        Reject(() => sessions.Attach(a, new AccountQueue()));
        for (int t = 0; t <= 120000; t += 4000)
        {
            Check(sessions.Find(a) == left && sessions.Find(b) == right);
            Check(left.Observe("busy", true, t) == "wait");
            Check(right.Observe("idle", true, t) == (t == 120000 ? "stop" : "wait"));
        }
        right.CommitStop();
        Check(right.Finish(true, true) == null);
        Check(sessions.Detach(b, right) && sessions.Find(a) == left && sessions.Find(b) == null);
        var reopened = new AccountQueue();
        sessions.Attach(b, reopened);
        Check(!sessions.Detach(b, right) && sessions.Find(b) == reopened);
        try { sessions.Find(b with { Name = "work" }); throw new Exception("renamed environment accepted"); }
        catch (InvalidDataException) { }
        Console.WriteLine("PASS parallel account windows: A/B/A, independent clocks, reopen, stale exit, same-account denial");
        var q = new AccountQueue();
        q.Begin(a);
        Reject(() => q.Begin(b));
        Reject(() => q.Enqueue(a));
        for (int t = 0; t < 180000; t += 5000)
            Check(q.Observe("idle", false, t) == "wait");
        Check(q.Observe("review", true, 180000) == "wait");
        for (int t = 185000; t < 305000; t += 5000)
            Check(q.Observe("idle", true, t) == "wait");
        Check(q.Observe("idle", true, 305000) == "stop");
        q.Enqueue(b);
        Reject(() => q.Enqueue(new("fedcba654321", "third")));
        Check(q.Next == b && q.Observe("review", false, 310000) == "review");
        long rev = q.Revision;
        q.Cancel();
        Check(q.Revision != rev && q.Current == a && q.Next == null);
        q.Enqueue(b);
        for (int t = 0; t < 180000; t += 5000)
            Check(q.Observe(t % 20000 == 0 ? "busy" : "idle", true, t) == "wait");
        Check(q.Observe("unknown", true, 180000) == "wait");
        Check(q.Observe("idle", true, 185000) == "wait");
        for (int t = 300000; t < 330000; t += 5000)
            Check(q.Observe("idle", true, t) == "wait");
        Check(q.Observe("idle", true, 330000) == "stop");
        q.CommitStop();
        q.Cancel();
        Check(q.Next == b);
        q.Deferred();
        Check(q.Observe("idle", true, 335000) == "wait");
        Check(q.Observe("stopped", false, 340000) == "stop");
        q.CommitStop();
        Check(q.Finish(true, true) == b && q.Current == null && q.Next == null);
        foreach (bool ack in new[] { false, true })
        foreach (bool clean in new[] { false, true })
        foreach (bool committed in new[] { false, true })
        {
            q.Begin(b);
            q.Enqueue(a);
            if (committed) q.CommitStop();
            Check((q.Finish(ack, clean) == a) == (ack && clean && committed));
        }
        Console.WriteLine("Account queue lifecycle checks passed");
    }
}
