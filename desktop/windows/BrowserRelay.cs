using System.Diagnostics;
using System.Net;

namespace Cage.Windows;

// A dedicated duplex pipe runs independently of the idle/stop monitor.
// Only explicit ordinary browsing requests are allowed. Login, clipboard,
// account names, profile paths and any response page content stay local.
internal sealed class BrowserRelay : IDisposable
{
    private AccountPipe? channel;
    private BrowserRelay(ProcessStartInfo start) => channel = AccountPipe.Create(start, browser: true);
    internal static BrowserRelay Prepare(ProcessStartInfo start) => new(start);
    internal AccountPipe Take() => Interlocked.Exchange(ref channel, null) ?? throw new InvalidOperationException();
    public void Dispose() => Interlocked.Exchange(ref channel, null)?.Dispose();

    internal static bool Allows(string mode) => mode is "focus" or "new" or "private" or "claude" or "link";

    // Redirect only plain public web addresses. In particular, never forward
    // a signed link or authentication callback to another environment.
    internal static string ValidateLink(string value)
    {
        if (value.Length is < 9 or > 2048 || value.Any(ch => ch is < '!' or > '~' or '\\' or '?' or '#' or '%' or '@') ||
            !Uri.TryCreate(value, UriKind.Absolute, out var uri) || uri.Scheme != Uri.UriSchemeHttps ||
            !uri.IsDefaultPort || uri.UserInfo.Length != 0 || uri.IsLoopback ||
            uri.HostNameType != UriHostNameType.Dns || IPAddress.TryParse(uri.Host, out _) ||
            !uri.Host.Contains('.') || uri.Host.EndsWith('.') ||
            uri.Host.Equals("login.tailscale.com", StringComparison.OrdinalIgnoreCase) ||
            new[] { ".local", ".localhost", ".internal", ".lan", ".home", ".arpa" }.Any(tld => uri.Host.EndsWith(tld, StringComparison.OrdinalIgnoreCase)) ||
            new[] { "auth", "callback", "login", "signin", "token", "session", "activate", "verify", "secret", "password", "magic-link", "/sso" }
                .Any(word => uri.AbsolutePath.Contains(word, StringComparison.OrdinalIgnoreCase)) ||
            uri.AbsoluteUri.Length > 2048 || uri.AbsoluteUri.Contains('%'))
            throw new InvalidDataException("授权链接和私有地址不能转给主浏览器。");
        return uri.AbsoluteUri;
    }
}
