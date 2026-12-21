using System.Text.Json;

namespace Cage.Windows;

// Native ownership and the sequence number are enough to identify our copy.
// No password, recovery key or digest is kept for comparison at expiry.
internal sealed class ClipboardPrivacy(IPrivateClipboard clipboard)
{
    internal const int LifetimeSeconds = 30;
    internal const string Private = "ClaudeHaven.PrivateClipboard.v1";
    internal const string Exclude = "ExcludeClipboardContentFromMonitorProcessing";
    internal const string History = "CanIncludeInClipboardHistory";
    internal const string Cloud = "CanUploadToCloudClipboard";

    private (nint Owner, uint Revision, long Deadline)? lease;

    internal static bool IsSensitive(JsonElement request) =>
        request.TryGetProperty("sensitive", out var flag) && flag.ValueKind == JsonValueKind.True;

    internal bool CanRead(JsonElement request, nint window, uint revision) =>
        request.TryGetProperty("explicit", out var paste) && paste.ValueKind == JsonValueKind.True &&
        window != 0 && window == clipboard.Foreground && revision != 0 &&
        !clipboard.Has(Private) && !clipboard.Has(Exclude) &&
        !clipboard.OptedOut(History) && !clipboard.OptedOut(Cloud) &&
        revision == clipboard.Revision;

    internal static object Redacted(uint revision) => new { revision, sensitive = true };

    // Independent workspaces can export an explicit text selection, never
    // accept a background clipboard update or import a file or image here.
    internal bool CopySelection(JsonElement request, nint window)
    {
        if (window == 0 || window != clipboard.Foreground || request.ValueKind != JsonValueKind.Object ||
            request.EnumerateObject().Any(p => p.Name is not ("action" or "connection_id" or "explicit" or "revision" or "text")) ||
            !request.TryGetProperty("explicit", out var manual) || manual.ValueKind != JsonValueKind.True ||
            !request.TryGetProperty("revision", out var version) || version.ValueKind != JsonValueKind.Number ||
            !version.TryGetUInt32(out var expected) || expected == 0 || expected != clipboard.Revision ||
            !request.TryGetProperty("text", out var value) || value.ValueKind != JsonValueKind.String ||
            value.GetString() is not { Length: > 0 } text || text.Contains('\0') ||
            System.Text.Encoding.UTF8.GetByteCount(text) > 2 * 1024 * 1024) return false;
        return Publish(window, text, false, 0, expected);
    }

    internal void Copy(nint window, string text, bool secret, long now) =>
        Publish(window, text, secret, now, null);

    // Publish all formats while the clipboard is locked. The marker is visible
    // to other processes, including a separately launched account window.
    private bool Publish(nint window, string text, bool secret, long now, uint? expected)
    {
        if (window == 0 || text.Length == 0 || text.Contains('\0') || text.Length > 2 * 1024 * 1024)
            throw new InvalidDataException("无法复制此内容");
        if (!clipboard.Open(window)) throw new System.Runtime.InteropServices.ExternalException("剪贴板正在使用，请重试");
        try
        {
            // A newer copy may win the race while OpenClipboard waits.
            if (expected is uint revision && (clipboard.Foreground != window || clipboard.Revision != revision))
                return false;
            clipboard.Clear();
            lease = null;
            clipboard.SetZero(Private);
            clipboard.SetZero(Exclude);
            clipboard.SetZero(History);
            clipboard.SetZero(Cloud);
            clipboard.SetText(text);
        }
        finally { clipboard.Close(); }
        // Observe the published revision. A competing copy in the meantime
        // cannot be cleared because it does not belong to our top-level HWND.
        if (secret && clipboard.Owner == window && clipboard.Has(Private))
            lease = (window, clipboard.Revision, now + LifetimeSeconds * 1000L);
        return true;
    }

    // Run on the UI thread. Check and clear under the same Win32 lock so a
    // competing copy, even of identical text, can never be cleared by mistake.
    internal bool Expire(long now, bool exiting = false)
    {
        if (lease is not { } entry) return true;
        if (!exiting && now < entry.Deadline || !clipboard.Open(entry.Owner)) return false;
        try
        {
            if (entry.Revision != 0 && entry.Revision == clipboard.Revision &&
                entry.Owner == clipboard.Owner && clipboard.Has(Private))
                clipboard.Clear();
            lease = null;
            return true;
        }
        finally { clipboard.Close(); }
    }
}

internal interface IPrivateClipboard
{
    nint Foreground { get; }
    nint Owner { get; }
    uint Revision { get; }
    bool Open(nint window);
    void Close();
    void Clear();
    bool Has(string format);
    bool OptedOut(string format);
    void SetZero(string format);
    void SetText(string text);
}

// UI thread only. A file picker can pump a lock, reload or connection change
// while its modal dialog is still open. Snapshot the owner before opening it.
internal sealed class UploadSelections
{
    internal readonly record struct Owner(long Page, string Connection);
    private readonly Dictionary<string, (string Connection, string[] Paths, long Expires)> selections = new();
    private long page;

    internal Owner Capture(string connection) => new(page, connection);

    internal void Invalidate()
    {
        page++;
        selections.Clear();
    }

    internal string? Remember(Owner owner, string[] paths, long now)
    {
        if (owner.Page != page || string.IsNullOrWhiteSpace(owner.Connection) ||
            owner.Connection == "disconnected") return null;
        foreach (var id in selections.Where(item => item.Value.Expires <= now).Select(item => item.Key).ToArray())
            selections.Remove(id);
        if (selections.Count >= 16) selections.Remove(selections.MinBy(item => item.Value.Expires).Key);
        var selection = Guid.NewGuid().ToString();
        selections[selection] = (owner.Connection, [.. paths], now + 600_000);
        return selection;
    }

    internal string[]? Take(string selection, string connection, long now)
    {
        if (!selections.Remove(selection, out var entry) || entry.Connection != connection || entry.Expires <= now)
            return null;
        return entry.Paths;
    }
}
