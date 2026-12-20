# Measure only the QEMU processes launched by the current test group.
param(
    [Parameter(Mandatory, ParameterSetName='Sample')][string]$ProcessList,
    [Parameter(Mandatory, ParameterSetName='Memory')][switch]$Memory
)
$ErrorActionPreference = 'Stop'
if ($Memory) {
    $stats = Get-CimInstance -ClassName Win32_PerfRawData_PerfOS_Memory
    if ($stats.CommitLimit -le 0 -or $stats.CommittedBytes -le 0) { throw 'Missing memory counters' }
    [ordered]@{
        availableMiB = [long]$stats.AvailableMBytes
        commitMiB = [math]::Round($stats.CommittedBytes / 1MB, 1)
        commitLimitMiB = [math]::Round($stats.CommitLimit / 1MB, 1)
    } | ConvertTo-Json -Compress
    return
}
if ($ProcessList -notmatch '^[1-9][0-9]*(,[1-9][0-9]*){0,4}$') { throw 'Invalid QEMU process list' }
$ids = [int[]]($ProcessList.Split(','))
if (($ids | Sort-Object -Unique | Measure-Object).Count -ne $ids.Length) { throw 'Duplicate process ID' }
$workers = @($ids | ForEach-Object { [Diagnostics.Process]::GetProcessById($_) })
$clock = [Diagnostics.Stopwatch]::StartNew()
try {
    for ($i = 0; $i -le 30; $i++) {
        if ($i -gt 0) { Start-Sleep -Milliseconds 1000 }
        $cpu = 0.0
        $working = 0L
        $privateBytes = 0L
        foreach ($worker in $workers) {
            $worker.Refresh()
            if ($worker.HasExited -or $worker.ProcessName -ne 'qemu-system-x86_64') {
                throw 'A QEMU worker exited or changed identity'
            }
            $cpu += $worker.TotalProcessorTime.TotalMilliseconds
            $working += $worker.WorkingSet64
            $privateBytes += $worker.PrivateMemorySize64
        }
        [ordered]@{
            ms = $clock.ElapsedMilliseconds
            guests = $workers.Count
            cpuMs = $cpu
            workingBytes = $working
            privateBytes = $privateBytes
        } | ConvertTo-Json -Compress
    }
} finally {
    foreach ($worker in $workers) { $worker.Dispose() }
}
