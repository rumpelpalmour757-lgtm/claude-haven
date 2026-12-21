using Cage.Windows;
using System.Text.Json;

internal static class ClipboardPrivacyTests
{
    // Exercises the production policy with synthetic content only. Never read,
    // clear or replace the developer's clipboard, even on Windows.
    private sealed class Fake : IPrivateClipboard
    {
        public nint Foreground { get; set; } = 101;
        public nint Owner { get; set; }
        public uint Revision { get; set; } = 1;
        public bool Busy, FailFlags;
        public Action? OnOpen;
        public int Published, Cleared;
        public readonly HashSet<string> Zeros = new();
        private nint open;
        public bool Open(nint window)
        {
            if (open != 0) throw new Exception("Clipboard still open.");
            if (Busy) return false;
            open = window;
            OnOpen?.Invoke();
            return true;
        }
        public void Close() { open = 0; Revision++; }
        public void Clear()
        {
            if (open == 0) throw new Exception("Unlocked clear.");
            Cleared++; Owner = open; Zeros.Clear();
        }
        public bool Has(string format) => Zeros.Contains(format);
        public bool OptedOut(string format) => Has(format);
        public void SetZero(string format)
        {
            if (FailFlags) throw new IOException("Synthetic opt-out failure.");
            Zeros.Add(format);
        }
        public void SetText(string text)
        {
            if (open == 0 || !Zeros.SetEquals(new[] { "ExcludeClipboardContentFromMonitorProcessing",
                "CanIncludeInClipboardHistory", "CanUploadToCloudClipboard", "ClaudeHaven.PrivateClipboard.v1" }))
                throw new Exception("Published text before all privacy metadata.");
            Published++;
        }
    }

    public static void Run()
    {
        var fake = new Fake();
        var policy = new ClipboardPrivacy(fake);
        var paste = JsonSerializer.SerializeToElement(new { @explicit = true });
        var auto = JsonSerializer.SerializeToElement(new { initial = true });
        var request = JsonSerializer.SerializeToElement(new { sensitive = true });
        var count = 0;
        void Check(bool ok, string label) { count++; if (!ok) throw new Exception(label); }
        bool Read() => policy.CanRead(paste, 101, fake.Revision);
        Check(ClipboardPrivacy.IsSensitive(request) && !ClipboardPrivacy.IsSensitive(auto), "Secret request flag");
        Check(Read(), "Foreground explicit paste refused");
        Check(!policy.CanRead(auto, 101, fake.Revision), "Initial/background read");
        Check(!policy.CanRead(paste, 202, fake.Revision), "Unfocused paste");
        Check(!policy.CanRead(paste, 101, fake.Revision + 1), "Stale revision");
        Check(!policy.CanRead(JsonSerializer.SerializeToElement(new { @explicit = "true" }), 101, fake.Revision), "String flag");
        foreach (var marker in new[] { ClipboardPrivacy.Private, ClipboardPrivacy.Exclude, ClipboardPrivacy.History, ClipboardPrivacy.Cloud })
        {
            fake.Zeros.Add(marker);
            Check(!Read(), "Excluded external copy was readable");
            fake.Zeros.Clear();
        }
        policy.Copy(101, "synthetic", true, 0);
        Check(fake.Published == 1 && !Read(), "Secret content readable");
        var secondWindow = new ClipboardPrivacy(fake);
        Check(!secondWindow.CanRead(paste, 101, fake.Revision), "New reader lacked the cross-process marker");
        var response = JsonSerializer.SerializeToElement(ClipboardPrivacy.Redacted(fake.Revision));
        Check(response.EnumerateObject().Count() == 2 && response.GetProperty("sensitive").GetBoolean()
              && response.GetProperty("revision").GetUInt32() == fake.Revision, "Redaction contains a payload");
        Check(!policy.Expire(29999) && fake.Cleared == 1, "Expired early");
        fake.Busy = true;
        Check(!policy.Expire(30000) && fake.Cleared == 1, "Did not defer busy clipboard");
        fake.Busy = false;
        Check(policy.Expire(31000) && fake.Cleared == 2, "Did not expire unchanged secret");
        Check(policy.Expire(32000) && fake.Cleared == 2, "Repeated clear");
        policy.Copy(101, "synthetic", true, 0);
        fake.Revision++;
        Check(policy.Expire(30000) && fake.Cleared == 3, "Cleared a newer copy");
        policy.Copy(101, "synthetic", true, 0);
        fake.Owner = 202;
        Check(policy.Expire(30000) && fake.Cleared == 4, "Cleared another owner's copy");
        policy.Copy(101, "synthetic", true, 0);
        fake.Zeros.Clear();
        Check(policy.Expire(30000) && fake.Cleared == 5, "Cleared an unmarked copy");
        policy.Copy(101, "synthetic", true, 0);
        Check(policy.Expire(1, exiting: true) && fake.Cleared == 7, "Close left sensitive data");
        policy.Copy(202, "other workspace", false, 0);
        Check(!Read() && policy.Expire(30000) && fake.Cleared == 8, "Isolated copy was shared or expired");
        fake.FailFlags = true;
        var published = fake.Published;
        try { policy.Copy(101, "must not be published", true, 0); throw new Exception("Ignored failed metadata"); }
        catch (IOException) { Check(fake.Published == published, "Exclusion failure exposed text"); }

        var isolated = new Fake();
        var selection = new ClipboardPrivacy(isolated);
        bool Send(object message) => selection.CopySelection(JsonSerializer.SerializeToElement(message), 101);
        bool CopyCurrent() => Send(new { @explicit = true, revision = isolated.Revision, text = "selected" });
        Check(!Send(new { revision = 1, text = "auto" }), "Automatic transfer accepted");
        Check(!Send(new { @explicit = "true", revision = 1, text = "auto" }), "Invalid explicit flag");
        Check(!Send(new { @explicit = true, text = "missing" }), "Missing revision");
        Check(!Send(new { @explicit = true, revision = 0, text = "unknown" }), "Unknown revision");
        Check(!Send(new { @explicit = true, revision = 1, text = "", png = "image" }), "Image accepted");
        Check(!Send(new { @explicit = true, revision = 1, text = "caption", files = "id" }), "File accepted");
        Check(!Send(new { @explicit = true, revision = 1, text = "caption", png = "image" }), "Mixed content accepted");
        Check(!Send(new { @explicit = true, revision = 1, text = "" }), "Empty selection accepted");
        Check(!Send(new { @explicit = true, revision = 1, text = new string('界', 700000) }), "Oversized UTF-8 copy");
        isolated.Foreground = 202;
        Check(!CopyCurrent(), "Unfocused copy accepted");
        isolated.Foreground = 101;
        isolated.OnOpen = () => isolated.Revision++;
        Check(!CopyCurrent(), "Clipboard changed while opening");
        isolated.OnOpen = () => isolated.Foreground = 202;
        Check(!CopyCurrent(), "Lost foreground while opening");
        Check(isolated.Cleared == 0 && isolated.Published == 0, "Refusal disturbed clipboard");
        isolated.OnOpen = null;
        isolated.Foreground = 101;
        Check(CopyCurrent() && isolated.Cleared == 1 && isolated.Published == 1, "Explicit selection not copied privately");
        Check(!selection.CanRead(paste, 101, isolated.Revision), "Private selection was readable");

        Console.WriteLine($"Clipboard privacy: {count} synthetic assertions passed.");
        FileSelections();
    }

    private static void FileSelections()
    {
        var grants = new UploadSelections();
        var a = grants.Capture(new string('a', 64));
        var b = grants.Capture(new string('b', 64));
        string Issue(UploadSelections.Owner owner, long now = 0) =>
            grants.Remember(owner, ["synthetic.txt"], now) ?? throw new Exception("Missing file selection");
        static void Reject(object? result)
        {
            if (result != null) throw new Exception("Stale file selection accepted");
        }

        var first = Issue(a);
        Reject(grants.Take(first, b.Connection, 1));
        Reject(grants.Take(first, a.Connection, 2));
        var independent = Issue(b);
        var original = new[] { "first.txt" };
        var ticket = grants.Remember(a, original, 0)!;
        original[0] = "second.txt";
        if (grants.Take(ticket, a.Connection, 599_999) is not ["first.txt"])
            throw new Exception("Selection changed or expired early");
        Reject(grants.Take(ticket, a.Connection, 599_999));
        Reject(grants.Take(independent, b.Connection, 600_000));

        var pending = Issue(a);
        grants.Invalidate();
        Reject(grants.Take(pending, a.Connection, 1));
        Reject(grants.Remember(a, ["returned-after-lock.txt"], 2));
        Reject(grants.Remember(grants.Capture(""), ["no-owner.txt"], 3));
        Reject(grants.Remember(grants.Capture("disconnected"), ["offline.txt"], 4));
        var fresh = grants.Capture(a.Connection);
        var reissued = Issue(fresh, 5);
        if (grants.Take(reissued, a.Connection, 6) is not ["synthetic.txt"])
            throw new Exception("New page cannot use its own file selection");
        var oldest = Issue(fresh, 10);
        for (var i = 0; i < 16; i++) Issue(fresh, 11 + i);
        Reject(grants.Take(oldest, a.Connection, 30));
        var local = Issue(grants.Capture("local"), 31);
        Reject(grants.Take(local, "", 32));
        Console.WriteLine("PASS file grants: connection binding, lock during picker, expiry, eviction and one-use handles");
    }
}
