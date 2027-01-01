# Run ONLY on a disposable GitHub-hosted Windows runner. No traffic leaves loopback.
$ErrorActionPreference = 'Stop'
if ($env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or $env:RUNNER_OS -ne 'Windows') {
    throw 'Requires an isolated GitHub-hosted Windows runner.'
}
$account = 'HavenProtected'
if (Get-LocalUser -Name $account -ErrorAction SilentlyContinue) { throw 'Account already exists.' }
$cli = Join-Path $PSScriptRoot '..\..\windows_haven.py'
$python = (Get-Command python.exe).Source
$source = Split-Path -Parent (Resolve-Path -LiteralPath $cli).Path
$testId = 'HavenCI-' + [guid]::NewGuid().ToString('N')
$directory = Join-Path $env:ProgramData $testId
$madeAccount = $false
$installed = $false
$task = $false
$listeners = @()
$udp = $null

function Invoke-Policy([string]$Mode) {
    & $python -I -B $cli $Mode
    if ($LASTEXITCODE -ne 0) { throw "Policy step $Mode failed" }
}

function Test-Dedicated([string]$Mode, [int]$Port) {
    $start = [Diagnostics.ProcessStartInfo]::new()
    $start.FileName = $python
    $start.WorkingDirectory = $directory
    $start.Arguments = "-I -B probe.py $Mode $Port"
    $start.UseShellExecute = $false
    $start.RedirectStandardOutput = $true
    $start.RedirectStandardError = $true
    $start.UserName = $account
    $start.Domain = $env:COMPUTERNAME
    $start.Password = $secret
    $start.LoadUserProfile = $true
    $process = [Diagnostics.Process]::Start($start)
    try {
        if (-not $process.WaitForExit(30000)) { $process.Kill(); throw 'Dedicated probe timed out' }
        $process.StandardOutput.ReadToEnd()
        if ($process.ExitCode -ne 0) {
            throw ("Dedicated probe failed " + $process.StandardError.ReadToEnd())
        }
    } finally {
        $process.Dispose()
    }
}

try {
    $bytes = [byte[]]::new(32)
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
    $secret = ConvertTo-SecureString ('a9Z!' + [Convert]::ToBase64String($bytes)) -AsPlainText -Force
    $user = New-LocalUser -Name $account -Password $secret -Description 'Claude Haven dedicated account'
    $madeAccount = $true
    $group = Get-LocalGroup -SID 'S-1-5-32-545'
    if ($user.SID.Value -notin @(Get-LocalGroupMember -Group $group | ForEach-Object { $_.SID.Value })) {
        Add-LocalGroupMember -Group $group -Member $user
    }
    New-Item -Path $directory -ItemType Directory | Out-Null
    & icacls.exe $directory /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' '*S-1-5-19:(OI)(CI)RX' ("*" + $user.SID.Value + ':(OI)(CI)RX') | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not protect the test directory.' }
    foreach ($file in @('windows_haven.py', 'haven_start.py', 'haven_service.py', 'haven_session.py',
                          'haven_guard.py', 'config_snapshot.py', 'build_routing.py', 'taipei_time.py',
                          'wifi_observation.py', 'inspect_unix_network.py')) {
        Copy-Item (Join-Path $source $file) $directory
    }
    @'
import socket, sys, os
sys.path.insert(0, os.path.dirname(__file__))
import windows_haven as policy
blocked = sys.argv[1] in ("blocked", "service")
if policy.current_sid() != policy.account_sid() or policy.check() != blocked or policy.verify():
    raise RuntimeError("dedicated policy readback failed")
if sys.argv[1] == "service":
    import hmac, secrets
    import haven_service, haven_session, haven_start
    root = haven_service.home()
    key = (root / "launch.key").read_bytes()
    if len(key) != 32:
        raise RuntimeError("missing installation key")
    try:
        (root / "broker.json").read_bytes()
    except PermissionError:
        pass
    else:
        raise RuntimeError("dedicated account could read private broker settings")
    nonce = secrets.token_hex(32).encode("ascii")
    expected = haven_session.reply(key, nonce, False)
    with socket.create_connection(("127.0.0.1", policy.PORT), timeout=3) as sock:
        sock.sendall(haven_session.request(key, nonce))
        with sock.makefile("rb") as stream:
            response = stream.read(len(expected) + 1)
    if not hmac.compare_digest(expected, response) or haven_start.renew():
        raise RuntimeError("guard failed to return a signed closed response")
    print("[PASS] Dedicated launcher read key, could not read broker settings, verified signed closed state.")
    sys.exit(0)
for host, port in (("127.0.0.1", 17991), ("127.0.0.1", int(sys.argv[2])),
                   ("127.0.0.2", 17991), ("::1", 17991)):
    denied = blocked and (host, port) != ("127.0.0.1", 17991)
    with socket.socket(socket.AF_INET6 if ":" in host else socket.AF_INET) as sock:
        sock.settimeout(3)
        result = sock.connect_ex((host, port))
        if result != (10013 if denied else 0):
            raise RuntimeError(f"incorrect TCP policy for {host}, result {result}, wanted denied={denied}")
with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
    try:
        sock.sendto(b"loopback", ("127.0.0.1", 17991))
    except OSError as error:
        if not blocked or error.winerror != 10013:
            raise
print("Dedicated account loopback and readback OK", sys.argv[1])
'@ | Set-Content -LiteralPath (Join-Path $directory 'probe.py') -Encoding Ascii
    foreach ($pair in @(@('127.0.0.1',17991), @('127.0.0.1',0), @('127.0.0.2',17991), @('::1',17991))) {
        $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Parse($pair[0]), $pair[1])
        $listener.Start()
        $listeners += $listener
    }
    $udp = [Net.Sockets.UdpClient]::new([Net.IPEndPoint]::new([Net.IPAddress]::Loopback,17991))
    $other = $listeners[1].LocalEndpoint.Port
    Test-Dedicated 'before' $other
    if ($udp.Available -eq 0) { throw 'UDP baseline unavailable.' }
    $sender = [Net.IPEndPoint]::new([Net.IPAddress]::Any,0)
    [void]$udp.Receive([ref]$sender)
    Invoke-Policy '--install'
    $installed = $true
    Invoke-Policy '--install'
    Invoke-Policy '--verify'
    Test-Dedicated 'blocked' $other
    # The same ports stay reachable by the original user.
    foreach ($listener in $listeners) {
        $client = [Net.Sockets.TcpClient]::new($listener.LocalEndpoint.AddressFamily)
        try { $client.Connect($listener.LocalEndpoint) } finally { $client.Dispose() }
    }
    if ($udp.Available -ne 0) { throw 'UDP from the dedicated account reached the listener.' }
    Write-Host '[PASS] Dedicated account blocked, guard reachable, original account unaffected.'
    # The hosted guest may have only a synthetic NIC. Compute a separate
    # expectation using the runner's cmdlets; neither side prints identifiers.
    $defaults = @(Get-NetRoute -PolicyStore ActiveStore | Where-Object {
        $_.DestinationPrefix -in @('0.0.0.0/0','::/0') -and $_.NextHop -notin @('0.0.0.0','::') -and $_.State -ne 'Dead'
    } | ForEach-Object { $_.InterfaceIndex })
    $up = @(Get-NetAdapter -IncludeHidden | Where-Object {
        $_.Status -eq 'Up' -and $_.ifIndex -in $defaults -and ($_.HardwareInterface -or
        ($_.Name -match '^vEthernet(?:\s+\(.+\))?(?:\s+#?\d+)?$' -and
         $_.InterfaceDescription -match '^Hyper-V Virtual Ethernet Adapter(?: #\d+)?$'))
    }).Count -gt 0
    @'
import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).parent))
import windows_haven as policy
if policy.current_sid() != "S-1-5-19" or not policy.verify():
    sys.exit(2)
token = policy.network_token()
if bool(token) != (sys.argv[1] == "True"):
    sys.exit(3)
if token is not None and (type(token) is not bytes or len(token) != 16):
    sys.exit(4)
if token != policy.network_token():
    sys.exit(5)
'@ | Set-Content -LiteralPath (Join-Path $directory 'service_check.py') -Encoding Ascii
    $action = New-ScheduledTaskAction -Execute $python -Argument ('-I -B "' + (Join-Path $directory 'service_check.py') + '" ' + $up.ToString())
    $principal = New-ScheduledTaskPrincipal -UserId 'S-1-5-19' -LogonType ServiceAccount
    Register-ScheduledTask -TaskName $testId -Action $action -Principal $principal | Out-Null
    $task = $true
    Start-ScheduledTask -TaskName $testId
    for ($i = 0; $i -lt 60; $i++) {
        Start-Sleep -Milliseconds 500
        $result = Get-ScheduledTaskInfo -TaskName $testId
        if ($result.LastRunTime.Year -gt 2000 -and (Get-ScheduledTask -TaskName $testId).State -eq 'Ready') { break }
    }
    if ($i -ge 60 -or $result.LastTaskResult -ne 0) { throw "Local Service check failed: $($result.LastTaskResult)" }
    Write-Host '[PASS] Local Service verified live account policy without elevation.'
    Write-Host "[PASS] Native Local Service uplink check agrees with Windows network inventory, online candidate = $up."
    Invoke-Policy '--remove'
    $installed = $false
    Test-Dedicated 'after' $other
    if ($udp.Available -eq 0) { throw 'UDP did not recover after cleanup.' }
    Write-Host '[PASS] Dedicated account connectivity restored on removal.'

    # Replace the synthetic port with the actual broker. Keep a port bound but
    # not listening, so even an already Taipei-configured runner has no upstream.
    foreach ($listener in $listeners) { $listener.Stop() }
    $listeners = @()
    Invoke-Policy '--install'
    $installed = $true
    Invoke-Policy '--verify'
    $serviceTest = @'
import sys
from pathlib import Path
sys.path.insert(0, sys.argv[1])
import haven_service as service
python = Path(sys.executable)
folder = service.home()
if sys.argv[2] == "stage":
    if not service.platform_filter().verify():
        raise RuntimeError("missing account policy before staging")
    # GitHub Python is in hostedtoolcache, outside the production installer
    # allowlist. Exercise the real ACL, files and task on this throwaway VM.
    service._stage(int(sys.argv[3]), "8.8.8.8", python)
elif sys.argv[2] == "clean":
    service._task(python, folder, False)
    service._clean(folder)
    if folder.exists():
        raise RuntimeError("broker directory still present")
else:
    raise ValueError("unexpected action")
'@
    $offline = [Net.Sockets.Socket]::new([Net.Sockets.AddressFamily]::InterNetwork, [Net.Sockets.SocketType]::Stream, [Net.Sockets.ProtocolType]::Tcp)
    $staged = $false
    try {
        $offline.ExclusiveAddressUse = $true
        $offline.Bind([Net.IPEndPoint]::new([Net.IPAddress]::Loopback, 0))
        & $python -I -S -B -c $serviceTest $source stage $offline.LocalEndPoint.Port
        if ($LASTEXITCODE -ne 0) { throw 'Windows broker staging failed.' }
        $staged = $true
        $socket = @(Get-NetTCPConnection -LocalAddress '127.0.0.1' -LocalPort 17991 -State Listen)
        if ($socket.Count -ne 1) { throw 'Missing unique broker listener.' }
        $owner = Get-CimInstance Win32_Process -Filter ("ProcessId = " + $socket[0].OwningProcess) | Invoke-CimMethod -MethodName GetOwnerSid
        if ($owner.ReturnValue -ne 0 -or $owner.Sid -ne 'S-1-5-19') { throw 'Broker not running as Local Service.' }
        Test-Dedicated 'service' $offline.LocalEndPoint.Port
        Write-Host '[PASS] Installed broker listener runs under Local Service.'
    } finally {
        $offline.Dispose()
        if ($staged) {
            & $python -I -S -B -c $serviceTest $source clean
            if ($LASTEXITCODE -ne 0) { throw 'Windows broker cleanup failed.' }
        }
    }
    Invoke-Policy '--verify'
    Write-Host '[PASS] Removing broker left the account filter intact.'
} finally {
    if ($task) { Unregister-ScheduledTask -TaskName $testId -Confirm:$false }
    if ($udp) { $udp.Dispose() }
    foreach ($listener in $listeners) { $listener.Stop() }
    if ($installed) { Invoke-Policy '--remove' }
    if ($madeAccount) { Remove-LocalUser -SID $user.SID }
    if (Test-Path -LiteralPath $directory) { Remove-Item -LiteralPath $directory -Recurse -Force }
}
