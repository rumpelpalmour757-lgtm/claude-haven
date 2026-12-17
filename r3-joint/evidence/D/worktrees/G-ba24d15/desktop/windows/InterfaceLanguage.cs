using System.Text.Json;

namespace Cage.Windows;

internal static class InterfaceLanguage
{
    private static Dictionary<string, string> messages = new();

    public static async Task Refresh()
    {
        try
        {
            var (exit, data) = await Backend.Json(["interface-language", "--json"], deadline: TimeSpan.FromSeconds(3)).ConfigureAwait(false);
            if (exit == 0 && data.TryGetProperty("messages", out var value))
                messages = value.Deserialize<Dictionary<string, string>>() ?? new();
        }
        catch (Exception error) when (error is IOException or UnauthorizedAccessException or OperationCanceledException or JsonException or System.ComponentModel.Win32Exception)
        {
            // An incomplete installation can still display the recovery UI.
        }
    }

    public const string DisplayName = "Claude Haven";
    public const string WorkbenchName = "Haven";

    // The shared translation keys keep their original spelling. Only rebrand
    // static UI text, before any user names, paths or error details are added.
    public static string Text(string source) => Text(source, DisplayName);

    public static string Text(string source, string name) => messages.GetValueOrDefault(source, source)
        .Replace("NativeCage", name).Replace("Cage", name);

    // Translations are whole sentences; only the {0} detail is inserted, so word order, spacing and punctuation stay per-language.
    public static string Format(string source, string detail) => Text(source).Replace("{0}", detail);
}
