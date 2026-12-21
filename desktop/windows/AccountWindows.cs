namespace Cage.Windows;

// Each child has its own idle clock and transport. Closing A must never remove
// a replacement process or cancel an operation in B. UI thread only.
internal sealed class AccountWindows<T> where T : class
{
    private readonly Dictionary<string, (AccountEnvironment Account, T Session)> entries = new(StringComparer.Ordinal);
    internal IEnumerable<(AccountEnvironment Account, T Session)> Windows => entries.Values;

    internal T? Find(AccountEnvironment account)
    {
        if (!entries.TryGetValue(account.Id, out var current)) return null;
        if (account != current.Account) throw new InvalidDataException("账号记录已变化，请先退出对应窗口。");
        return current.Session;
    }

    internal void Attach(AccountEnvironment account, T session)
    {
        if (!entries.TryAdd(account.Id, (account, session))) throw new InvalidOperationException("此账号已经打开。");
    }

    internal bool Detach(AccountEnvironment account, T session)
    {
        return entries.TryGetValue(account.Id, out var old) && ReferenceEquals(session, old.Session) &&
            entries.Remove(account.Id);
    }
}

// Closing a child window disposes its pipe before its process signals exit.
internal static class AccountWindowExit
{
    internal static async Task<bool> ShouldReport(Task exited, Func<int> exitCode, CancellationToken token)
    {
        if (token.IsCancellationRequested) return false;
        try
        {
            await exited.WaitAsync(TimeSpan.FromSeconds(1), token);
            return !token.IsCancellationRequested && exitCode() != 0;
        }
        catch (OperationCanceledException) when (token.IsCancellationRequested) { return false; }
        catch (TimeoutException) { return !token.IsCancellationRequested; }
    }
}
