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
        public int Published, Cleared;
        public readonly HashSet<string> Zeros = new();
        private nint open;
        public bool Open(nint window)
        {
            if (open != 0) throw new Exception("Clipboard still open.");
            if (Busy) return false;
            open = window;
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

        Console.WriteLine($"Clipboard privacy: {count} synthetic assertions passed.");
    }
}
