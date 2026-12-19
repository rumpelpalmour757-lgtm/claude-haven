namespace Cage.Windows;

// This object lives on the launcher UI thread. No credentials or pending
// requests are written to disk. A new process must start with an empty queue.
internal sealed class AccountQueue
{
    internal AccountEnvironment? Current { get; private set; }
    internal AccountEnvironment? Next { get; private set; }
    internal string Phase { get; private set; } = "idle";
    internal long Revision { get; private set; }
    private string note = "";
    private long? quietSince;
    private long lastSample;
    internal bool Stopping => Phase == "stopping";
    internal bool KeepRunning { get; private set; }
    internal void SetKeepRunning(bool enabled)
    {
        if (Current == null || Stopping || Next != null) throw new InvalidOperationException();
        KeepRunning = enabled;
        // Disabling the pin starts a fresh idle interval, even after hours in the background.
        Change("active");
    }
    internal object Snapshot() => new {
        phase = Phase, active = Current?.Name ?? "", pending = Next?.Name ?? "",
        message = note, canCancel = Next != null && !Stopping,
    };

    internal void Begin(AccountEnvironment item)
    {
        if (Current != null) throw new InvalidOperationException();
        Current = item;
        Change("starting");
    }

    private void Change(string phase, string message = "")
    {
        Revision++;
        quietSince = null;
        Phase = phase;
        note = message;
    }

    internal void Enqueue(AccountEnvironment item)
    {
        if (Current == null || Stopping || KeepRunning || Current.Id == item.Id || Next != null)
            throw new InvalidOperationException("当前切换尚未完成。");
        Next = item;
        Change("waiting");
    }

    internal void Cancel()
    {
        if (Next == null || Stopping) return;
        Next = null;
        Change("active");
    }

    internal void Block(string message)
    {
        Next = null;
        Change("failed", message);
    }

    // A suspended computer, a stalled controller or any non-idle observation
    // invalidates continuity. Visibility alone never counts as proof of idle.
    internal string Observe(string state, bool hidden, long now)
    {
        if (Current == null || Stopping) throw new InvalidOperationException();
        if (KeepRunning) return "wait";
        var queued = Next != null;
        if (state != "idle" || (!queued && !hidden) || now < lastSample || now - lastSample > 15000)
            quietSince = null;
        lastSample = now;
        Phase = queued ? "waiting" : "active";
        note = "";
        if (queued && state == "stopped") return "stop";
        if (state == "review" && queued)
        {
            Phase = "review";
            return "review";
        }
        if (state is "setup" or "unknown")
        {
            note = "请回到当前环境完成初始化、解锁或检查连接。环境会保持原状。";
            return "wait";
        }
        if (state != "idle" || (!queued && !hidden)) return "wait";
        quietSince ??= now;
        if (queued) note = "当前环境已空闲，连续空闲 30 秒后切换。";
        return now - quietSince >= (queued ? 30000 : 120000) ? "stop" : "wait";
    }

    internal void CommitStop()
    {
        if (KeepRunning) throw new InvalidOperationException();
        Change("stopping");
    }

    internal void Deferred()
    {
        Change(Next == null ? "active" : "waiting", "状态发生变化，已暂停切换。");
    }

    internal AccountEnvironment? Finish(bool verifiedStopped, bool cleanExit)
    {
        var success = Stopping && verifiedStopped && cleanExit;
        var next = success ? Next : null;
        Current = Next = null;
        KeepRunning = false;
        if (success) Change("idle");
        else Block("未能确认原环境已安全退出。请检查原窗口和虚拟机后重新选择。");
        return next;
    }
}

// One pending command per child. A navigation may finish a command before its
// await continuation runs. Retire that request before releasing the waiter so
// late messages cannot bind the new page to the old connection.
internal sealed class AccountCommandReplies
{
    private TaskCompletionSource<string>? pending;
    private string? requestId, operation, connection, folder;

    internal Task<string> Begin(string id, string op, string? project = null)
    {
        if (pending != null || (op == "project") != (project != null))
            throw new InvalidOperationException();
        requestId = id;
        operation = op;
        folder = project;
        pending = new(TaskCreationOptions.RunContinuationsAsynchronously);
        return pending.Task;
    }

    internal void End(string id)
    {
        if (requestId == id) Retire();
    }

    internal void Invalidate()
    {
        connection = null;
        Retire();
    }

    private void Retire()
    {
        var previous = pending;
        pending = null;
        requestId = operation = folder = null;
        previous?.TrySetResult("unknown");
    }

    internal object Receive(string id, string source, string state)
    {
        if (pending == null || pending.Task.IsCompleted || requestId != id) return false;
        if (source.Length != 64 || !source.All(char.IsAsciiHexDigitLower) ||
            (connection != null && source != connection)) return pending.TrySetResult("unknown");
        if (operation == "project" && state == "projectGrant")
        {
            if (folder == null) return false;
            var path = folder;
            folder = null;
            connection = source;
            return new { workspace = path };
        }
        bool valid = operation switch {
            "project" => state is "busy" or "unknown" or "setup" || (state == "shared" && folder == null),
            "activate" => state is "active" or "setup" or "unknown",
            "probe" or "stop" => state is "busy" or "idle" or "stopped" or "review" or "unknown",
            _ => false
        };
        if (valid && state is not ("setup" or "unknown")) connection = source;
        return pending.TrySetResult(valid ? state : "unknown");
    }
}
