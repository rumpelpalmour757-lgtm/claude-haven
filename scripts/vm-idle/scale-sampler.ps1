# Measure only the QEMU processes launched by the current test group.
param([Parameter(Mandatory)][string]$ProcessList)
$ErrorActionPreference = 'Stop'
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
