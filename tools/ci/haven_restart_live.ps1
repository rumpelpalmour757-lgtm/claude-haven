# A service that ended by itself must come back. This registers the account guard's own task, with
# its triggers and settings unchanged, but lets it run a command that writes a line and ends with
# exit code 1. Windows has to start it again and again. Disposable task, hosted runner only.
$ErrorActionPreference = 'Stop'
if ($env:GITHUB_ACTIONS -ne 'true') { throw 'Hosted runner required' }
$log = Join-Path $env:RUNNER_TEMP 'restart-runs.txt'
$file = Join-Path $env:RUNNER_TEMP 'restart-task.xml'
python -B -c "import sys, pathlib, haven_service as s; f = pathlib.Path(sys.argv[2]); pathlib.Path(sys.argv[1]).write_bytes(s.task_xml(f, f))" $file $env:RUNNER_TEMP
if ($LASTEXITCODE) { throw 'No task definition' }
$xml = [xml]::new()
$xml.Load($file)
$xml.Task.Principals.Principal.UserId = 'S-1-5-18'
$xml.Task.Actions.Exec.Command = "$env:SystemRoot\System32\cmd.exe"
$xml.Task.Actions.Exec.Arguments = "/c echo run>>`"$log`" & exit 1"
$name = 'HavenRestartProbe'
$null = Register-ScheduledTask -TaskName $name -Xml $xml.OuterXml
try {
    $deadline = (Get-Date).AddSeconds(200)
    do {
        Start-Sleep -Seconds 5
        $runs = @(Get-Content $log -ErrorAction SilentlyContinue).Count
    } while ($runs -lt 2 -and (Get-Date) -lt $deadline)
    $result = (Get-ScheduledTaskInfo -TaskName $name).LastTaskResult
    "NOTE the guard's task, ended with exit code 1, was started $runs time(s), last result $result"
    if ($runs -lt 2) { throw 'Windows did not start the ended task again' }
} finally {
    Unregister-ScheduledTask -TaskName $name -Confirm:$false
}
