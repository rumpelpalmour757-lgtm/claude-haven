using System.Diagnostics;
using System.Security.Cryptography;
using System.Text.Json;

namespace Cage.Windows;

// Only a local display name and a random directory ID are stored in the
// launcher. Account records, cookies and credentials stay in their own environment.
internal sealed record AccountEnvironment(string Id, string Name, int Version = 1)
{
    public override string ToString() => Name;
}

// WebView receives display names and one-use references, never the directory
// identifiers or configuration paths. Only the window that issued a reference
// can resolve it, against the same local connection and manifest.
internal sealed class AccountEnvironmentShortcuts(AccountEnvironments catalog)
{
    private readonly Dictionary<string, AccountEnvironment> entries = new(StringComparer.Ordinal);
    private string? connection;
    internal long Revision { get; private set; }

    internal void Clear()
    {
        Revision++;
        entries.Clear();
        connection = null;
    }

    internal object List(string generation)
    {
        Clear();
        var items = catalog.List(out var unavailable);
        connection = generation;
        var environments = items.Select(item => {
            var id = Guid.NewGuid().ToString();
            entries.Add(id, item);
            return new { id, name = item.Name };
        }).ToArray();
        return new { environments, unavailable };
    }

    internal object[] OpenWindows(Func<AccountEnvironment, (string Phase, bool KeepRunning)?> inspect)
    {
        var windows = new List<object>();
        foreach (var (id, account) in entries)
            if (inspect(account) is { } state)
                windows.Add(new { id, phase = state.Phase, keepRunning = state.KeepRunning });
        return windows.ToArray();
    }

    // A live window can renew its own one-use reference without re-listing
    // every profile or re-running the controller. This cannot open a new one.
    internal (AccountEnvironment Account, string Next) Renew(string generation, string id)
    {
        var account = Resolve(generation, id);
        catalog.CheckCurrent(account);
        var next = Guid.NewGuid().ToString();
        entries.Add(next, account);
        entries.Remove(id);
        Revision++;
        return (account, next);
    }

    internal bool Matches(string? generation) => connection != null && generation == connection;

    internal ProcessStartInfo Launch(string generation, string id, string executable) =>
        catalog.Launch(Take(generation, id), executable);

    internal AccountEnvironment Resolve(string generation, string id)
    {
        if (generation != connection || !entries.TryGetValue(id, out var item))
            throw new InvalidDataException("环境列表已变化，请重新选择。");
        return item;
    }

    internal AccountEnvironment Take(string generation, string id)
    {
        var item = Resolve(generation, id);
        Clear();
        return item;
    }

    // Use the authenticated, peer-checked CLI transport, not the connection
    // mode or lock state reported by JavaScript. A switch between these reads
    // invalidates the selected generation. Never forward either reply to JS.
    internal static async Task<string> RequireLocalUnlock(string? requested,
        Func<string[], Task<(int Exit, JsonElement Data)>> read)
    {
        async Task<JsonElement> Body(string[] args)
        {
            var (exit, data) = await read(args);
            if (exit == 0 && data.Text("status") == "completed" &&
                data.TryGetProperty("data", out var reply) &&
                reply.GetProperty("http_status").GetInt32() == 200)
                return reply.GetProperty("body");
            throw new InvalidDataException("请先连接并解锁本机工作台。");
        }
        var context = await Body(["agent", "request", "GET", "/api/client/context", "--scope", "desktop"]);
        var id = context.Text("connection_id");
        if (id.Length != 64 || !id.All(char.IsAsciiHexDigitLower) ||
            (requested != null && requested != id) || context.Text("mode") != "local" ||
            context.Text("client_platform") != "windows" || !context.GetProperty("desktop_gateway").GetBoolean() ||
            context.GetProperty("client_only").GetBoolean() || context.GetProperty("connection").Text("state") != "connected")
            throw new InvalidDataException("请先连接本机工作台。");
        var account = await Body(["agent", "request", "GET", "/api/account", "--scope", "selected", "--connection", id]);
        if (!account.GetProperty("exists").GetBoolean() || !account.GetProperty("unlocked").GetBoolean())
            throw new InvalidDataException("请先解锁本机工作台。");
        return id;
    }
}

internal sealed class AccountEnvironments(string profileHome)
{
    private static readonly JsonSerializerOptions Json = new(JsonSerializerDefaults.Web);
    private const string Manifest = "account-environment.json";
    // Lima's longest socket must fit within 107 bytes on Windows. The
    // 12 hex digits identify a local directory only, never an access key.
    private readonly string parent = Path.GetFullPath(Path.Combine(profileHome, ".nativecage", "a"));
    internal static AccountEnvironments Local { get; } = new(Environment.GetFolderPath(Environment.SpecialFolder.UserProfile));

    private static bool ValidId(string value) => value is { Length: 12 } && value.All(char.IsAsciiHexDigitLower);
    private static bool ValidName(string value) => value is { Length: > 0 and <= 32 }
        && value == value.Trim() && !value.Any(c => char.IsControl(c) || char.GetUnicodeCategory(c) == System.Globalization.UnicodeCategory.Format);

    private static void Plain(string path)
    {
        if ((File.GetAttributes(path) & FileAttributes.ReparsePoint) != 0)
            throw new IOException("独立环境目录和配置不能使用链接，请检查原目录。");
    }

    private void CheckParent()
    {
        Plain(Path.GetDirectoryName(parent)!);
        Plain(parent);
    }

    private AccountEnvironment Read(string id)
    {
        if (!ValidId(id)) throw new InvalidDataException("独立环境编号无效。");
        CheckParent();
        var dir = Path.Combine(parent, id);
        Plain(dir);
        string path = Path.Combine(dir, Manifest);
        Plain(path);
        if (new FileInfo(path).Length > 4096) throw new InvalidDataException("环境记录过大。");
        var item = JsonSerializer.Deserialize<AccountEnvironment>(File.ReadAllText(path), Json);
        if (item is not { Version: 1 } || item.Id != id || !ValidName(item.Name))
            throw new InvalidDataException("独立环境身份不符，未打开。");
        foreach (var name in new[] { "config.json", "webview2", "state", "desktop-entry", "account-owner.json" })
        {
            var location = Path.Combine(dir, name);
            if (Path.Exists(location)) Plain(location);
        }
        return item;
    }

    internal AccountEnvironment? Current(string directory)
    {
        var full = Path.TrimEndingDirectorySeparator(Path.GetFullPath(directory));
        return string.Equals(Path.GetDirectoryName(full), parent, StringComparison.OrdinalIgnoreCase)
            ? Read(Path.GetFileName(full)) : null;
    }

    internal List<AccountEnvironment> List(out int unavailable)
    {
        unavailable = 0;
        var items = new List<AccountEnvironment>();
        if (!Directory.Exists(parent)) return items;
        CheckParent();
        foreach (var directory in Directory.EnumerateDirectories(parent))
        {
            var id = Path.GetFileName(directory);
            if (!ValidId(id)) continue;
            try { items.Add(Read(id)); }
            catch (Exception ex) when (ex is IOException or UnauthorizedAccessException or InvalidDataException or JsonException)
            { unavailable++; } // Keep damaged profiles intact. Never silently replace one.
        }
        return items.OrderBy(item => item.Name, StringComparer.OrdinalIgnoreCase).ToList();
    }

    internal AccountEnvironment Create(string raw)
    {
        var name = raw.Trim();
        if (!ValidName(name)) throw new InvalidDataException("请输入 1 至 32 个可见字符作为环境名称。");
        Directory.CreateDirectory(parent);
        CheckParent();
        if (List(out _).Any(item => string.Equals(name, item.Name, StringComparison.OrdinalIgnoreCase)))
            throw new InvalidDataException("名称已使用，请直接打开原环境或换一个名称。");
        var item = new AccountEnvironment(Convert.ToHexStringLower(RandomNumberGenerator.GetBytes(6)), name);
        var dir = Path.Combine(parent, item.Id);
        if (Path.Exists(dir)) throw new IOException("新环境目录已存在，未覆盖原数据。");
        Directory.CreateDirectory(dir);
        Plain(dir);
        using (var stream = new FileStream(Path.Combine(dir, Manifest), FileMode.CreateNew, FileAccess.Write, FileShare.None))
        {
            JsonSerializer.Serialize(stream, item, Json);
            stream.Flush(true);
        }
        return Read(item.Id);
    }

    internal void CheckCurrent(AccountEnvironment selected)
    {
        if (Read(selected.Id) != selected) throw new InvalidDataException("选中的环境已变化，请重新选择。");
    }

    // Do not change the current process environment: outstanding native file
    // actions must finish against their original controller and WebView.
    internal ProcessStartInfo Launch(AccountEnvironment selected, string executable)
    {
        CheckCurrent(selected);
        var start = new ProcessStartInfo(executable) {
            WorkingDirectory = AppContext.BaseDirectory, UseShellExecute = false,
        };
        foreach (var key in new[] { "AGENT_VM_STATE_DIR", "LIMA_HOME", "WEBVIEW2_USER_DATA_FOLDER", "CAGE_DESKTOP_OWNER_PID", "CAGE_DESKTOP_START_ID", "CAGE_UPDATE_CONFIRMATION" })
            start.Environment.Remove(key);
        start.Environment["NATIVECAGE_CONFIG"] = Path.Combine(parent, selected.Id, "config.json");
        return start;
    }
}
