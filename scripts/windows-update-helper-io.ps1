# Bounded reads of an update helper's redirected output. A synchronous read
# waits for output that may never come, so the exit timeout after it never
# starts. On timeout only the helper this read belongs to, and the processes
# it started, are stopped; nothing else is touched.

function Stop-HelperProcess([Diagnostics.Process]$Process) {
    try { if (!$Process.HasExited) { $Process.Kill($true) } } catch [InvalidOperationException] { }
    [void]$Process.WaitForExit(10000)
}

function Wait-HelperTask([Diagnostics.Process]$Process, [Threading.Tasks.Task]$Read, [int]$TimeoutMilliseconds, [string]$What) {
    if (!$Read.Wait($TimeoutMilliseconds)) {
        Stop-HelperProcess $Process
        throw "The update helper (process $($Process.Id)) timed out after $([int]($TimeoutMilliseconds / 1000)) s waiting for $What; it was stopped."
    }
}

# The helper's first line, such as READY.
function Read-HelperLine([Diagnostics.Process]$Process, [int]$TimeoutMilliseconds, [string]$What) {
    $read = $Process.StandardOutput.ReadLineAsync()
    Wait-HelperTask $Process $read $TimeoutMilliseconds $What
    return $read.Result
}

# Everything the helper still writes, once it has exited.
function Read-HelperOutput([Diagnostics.Process]$Process, [int]$TimeoutMilliseconds, [string]$What) {
    $watch = [Diagnostics.Stopwatch]::StartNew()
    $read = $Process.StandardOutput.ReadToEndAsync()
    Wait-HelperTask $Process $read $TimeoutMilliseconds $What
    $remaining = [Math]::Max(0, $TimeoutMilliseconds - [int]$watch.ElapsedMilliseconds)
    if (!$Process.WaitForExit($remaining)) {
        Stop-HelperProcess $Process
        throw "The update helper (process $($Process.Id)) timed out after $([int]($TimeoutMilliseconds / 1000)) s waiting to exit after $What; it was stopped."
    }
    return $read.Result
}
