# Does Windows start a task again after exit code 1 when only RestartOnFailure asks for it?
# A disposable task on a hosted runner, with the same restart settings as the account guard.
$ErrorActionPreference = 'Stop'
if ($env:GITHUB_ACTIONS -ne 'true') { throw 'Hosted runner required' }
$log = Join-Path $env:RUNNER_TEMP 'restart-runs.txt'
$name = 'HavenRestartProbe'
$action = New-ScheduledTaskAction -Execute "$env:SystemRoot\System32\cmd.exe" -Argument "/c echo run>>`"$log`" & exit 1"
$settings = New-ScheduledTaskSettingsSet -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) -MultipleInstances IgnoreNew
$trigger = New-ScheduledTaskTrigger -Once -At (Get-Date).AddSeconds(5)
$null = Register-ScheduledTask -TaskName $name -Action $action -Settings $settings -Trigger $trigger -User 'SYSTEM' -RunLevel Highest
try {
    Start-Sleep -Seconds 150
    $runs = @(Get-Content $log -ErrorAction SilentlyContinue).Count
    $result = (Get-ScheduledTaskInfo -TaskName $name).LastTaskResult
    "NOTE a task that ends with exit code 1 ran $runs time(s) in 150 seconds, last result $result"
    if (-not $runs) { throw 'The probe task never ran' }
} finally {
    Unregister-ScheduledTask -TaskName $name -Confirm:$false
}
