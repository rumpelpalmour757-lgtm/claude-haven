"""Read-only Windows desktop inventory and bounded passive TUN observation.

Only the installer needs the verified executable paths for local exclusions.
Never print or serialize inventory objects, or send them to diagnostics.
"""
from __future__ import annotations

import json
from pathlib import Path, PureWindowsPath
import queue
import re
import subprocess
import sys
from threading import Thread
import time

import config_snapshot
import haven_guard
import machine_setup
import taipei_time
import tun_diagnostics as diag


_FLAGS = (
    'routed', 'ipv6_routed', 'legacy', 'ipv6', 'dns_guard', 'core', 'pressure',
    'v2rayn', 'cage', 'guard', 'monitor', 'proxy', 'ambiguous', 'uplink',
)
_EMPTY = dict.fromkeys(_FLAGS, False)
_EMPTY.update(known=False, conflict=True, port=None, clients=0, tun_count=0, zone=False,
              core_path=None, parent_path=None)


class _Inventory(dict):
    def __repr__(self):
        return '<local Windows inventory>'


# No profile scripts, GUI database, subscription, PAC execution or port scan.
# Use a single, fixed query. Only output paths for a verified listener. Do not
# collect command lines for unrelated processes or names of users and networks.
_QUERY = r"""
$ErrorActionPreference = 'Stop'
$env:PSModulePath = "$PSHOME\Modules"
$WarningPreference = $ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$session = [Diagnostics.Process]::GetCurrentProcess().SessionId
$sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$cfg = Get-ItemProperty -LiteralPath 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Internet Settings'
$ambiguous = [bool]$cfg.AutoConfigURL
# A second inventory process carries this same source in its command line.
# Assemble the four legacy names here so neither query matches the other.
$names = @(('LocalProxy'+'Network'), ('Watch-Windows'+'TunnelGuard'),
           ('Manage-Windows'+'KillSwitch'), ('Manage-Windows'+'LanDnsGuard'))
$legacyPattern = 'CPPEK[-_ ]|' + ($names -join '|')
$guard = $monitor = $legacy = $dns = $false
$rules = @(Get-NetFirewallRule -PolicyStore ActiveStore)
if (!$rules.Count) { throw 'Firewall inventory unavailable' }
foreach ($rule in $rules) {
    if ([string]$rule.Enabled -ne 'True') { continue }
    $label = "$($rule.Name) $($rule.Group) $($rule.DisplayName)"
    if ($label -match $legacyPattern) {
        $legacy = $true
        if ([string]$rule.Action -eq 'Block' -and [string]$rule.Direction -eq 'Outbound' -and
                $label -match 'dns') { $dns = $true }
    }
}
$tasks = @(Get-ScheduledTask)
if (!$tasks.Count) { throw 'Task inventory unavailable' }
foreach ($job in $tasks) {
    if ($job.TaskName -eq 'ClaudeHavenAccountGuard') { $guard = $true }
    if ([string]$job.State -eq 'Disabled') { continue }
    if ($job.TaskName -eq 'ClaudeHavenMachineWatch') { $monitor = $true }
    if ($job.TaskName -match $legacyPattern) { $legacy = $true }
    foreach ($action in $job.Actions) {
        if ($action.Execute -match $legacyPattern -or $action.Arguments -match $legacyPattern) { $legacy = $true }
    }
}
$processFilter = ($names | ForEach-Object { "CommandLine LIKE '%$_%'" }) -join ' OR '
$startupFilter = ($names | ForEach-Object { "Name LIKE '%$_%' OR Command LIKE '%$_%'" }) -join ' OR '
$serviceFilter = ($names | ForEach-Object { "Name LIKE '%$_%' OR PathName LIKE '%$_%'" }) -join ' OR '
if ((Get-CimInstance -Query "SELECT ProcessId FROM Win32_Process WHERE (Name='powershell.exe' OR Name='pwsh.exe') AND ProcessId<>$PID AND ($processFilter)") -or
    (Get-CimInstance -Query "SELECT Name FROM Win32_StartupCommand WHERE $startupFilter") -or
    (Get-CimInstance -Query "SELECT Name FROM Win32_Service WHERE ($serviceFilter) AND (State='Running' OR StartMode='Auto')")) {
    $legacy = $true
}
$cards = @(Get-NetAdapter -IncludeHidden | Where-Object { $_.Status -eq 'Up' })
$routes = @(Get-NetRoute -PolicyStore ActiveStore | Where-Object { [string]$_.State -ne 'Dead' })
$tun = @()
$v4 = $v6 = $ipv6 = $uplink = $false
$tunnelName = '(?i)^meta(?:[-_]tun)?[0-9]*$|(?:^|[\s_.-])(?:u?tun|wintun|tap|ppp|wg|ipsec|wireguard|tailscale|sing[-_]?box|mihomo|clash|xray|v2rayn)[0-9]*(?:$|[\s_.-])'
foreach ($nic in $cards) {
    $prefix = @($routes | Where-Object { $_.InterfaceIndex -eq $nic.ifIndex } | ForEach-Object { $_.DestinationPrefix })
    $def4 = '0.0.0.0/0' -in $prefix
    $def6 = '::/0' -in $prefix
    $split4 = '0.0.0.0/1' -in $prefix -and ('128.'+'0.0.0/1') -in $prefix
    $split6 = ('::/1' -in $prefix -and '8000::/1' -in $prefix) -or ('2000'+'::/3') -in $prefix
    if ($def6 -or $split6) { $ipv6 = $true }
    if ($nic.HardwareInterface -eq $true -or
        ($nic.Name -match '^vEthernet\b' -and $nic.InterfaceDescription -match '^Hyper-V Virtual Ethernet Adapter')) {
        if ($def4 -or $def6) { $uplink = $true }
        if ($split4 -or $split6) { $ambiguous = $true }
    } elseif ($nic.Name -match $tunnelName -or $nic.InterfaceDescription -match $tunnelName -or
              $def4 -or $def6 -or $split4 -or $split6) {
        $tun += $nic.ifIndex
        if ($def4 -or $split4) { $v4 = $true }
        if ($def6 -or $split6) { $v6 = $true }
    }
}
$mem = Get-CimInstance -ClassName Win32_OperatingSystem -Property TotalVisibleMemorySize,FreePhysicalMemory,TotalVirtualMemorySize,FreeVirtualMemory
if (!$mem.TotalVisibleMemorySize -or !$mem.TotalVirtualMemorySize) { throw 'Memory information unavailable' }
$pressure = $mem.FreePhysicalMemory -lt $mem.TotalVisibleMemorySize * 0.1 -or $mem.FreeVirtualMemory -lt $mem.TotalVirtualMemorySize * 0.1
$coreNames = @('sing-box','sing_box','singbox','xray','v2ray','mihomo','verge-mihomo','clash','hysteria','hysteria2','tuic-client','naive','naiveproxy','juicity')
$clients = @('v2rayN','clash-verge','tailscaled','nekoray','hiddify','flclash','wireguard','openvpn','clash-nyanpasu')
$visible = @(Get-Process)
$guis = @($visible | Where-Object { $_.ProcessName -in $clients })
$cores = @($visible | Where-Object { $_.ProcessName -in $coreNames })
$cage = [bool]@($visible | Where-Object { $_.ProcessName -match '^claude[\s_-]?cage|^cage$|^haven[\s_-]?cage' }).Count
$v2 = @($guis | Where-Object { $_.ProcessName -eq 'v2rayN' -and $_.SessionId -eq $session })
$corePath = $parentPath = $null
function Read-Owner([int]$Id) {
    $item = Get-CimInstance -Query "SELECT Handle,Name,SessionId,CreationDate,ProcessId,ParentProcessId,ExecutablePath FROM Win32_Process WHERE ProcessId=$Id"
    if (!$item.CreationDate -or !$item.ExecutablePath -or $item.SessionId -ne $session) { throw 'Unverified process' }
    $owner = Invoke-CimMethod -InputObject $item -MethodName GetOwnerSid
    if ($owner.ReturnValue -ne 0 -or $owner.Sid -ne $sid) { throw 'Unverified owner' }
    return $item
}
function Milliseconds([datetime]$Date) {
    # CIM timestamps have less precision than Process.StartTime.
    $ticks = $Date.ToUniversalTime().Ticks
    return $ticks - ($ticks % [TimeSpan]::TicksPerMillisecond)
}
if ($v2.Count -ne $guis.Count -or $v2.Count -gt 1 -or $cores.Count -gt 1) { $ambiguous = $true }
if ($cores.Count -gt 0 -and !$ambiguous -and !$cage) {
    try {
        $rows = @(foreach ($p in $cores) {
            $row = Read-Owner $p.Id
            if ($row.Name -ne ($p.ProcessName + '.exe') -or !$p.StartTime -or
                (Milliseconds $row.CreationDate) -ne (Milliseconds $p.StartTime)) {
                throw 'Process changed'
            }
            if ($v2.Count -eq 1) {
                if ($row.ParentProcessId -ne $v2[0].Id -or !$v2[0].StartTime -or
                    (Milliseconds $row.CreationDate) -lt (Milliseconds $v2[0].StartTime)) {
                    throw 'Unrelated core'
                }
            } elseif ($cores.Count -ne 1 -or $row.Name -notin @('sing-box.exe','xray.exe','v2ray.exe')) {
                throw 'Unrelated core'
            }
            $row
        })
        if ($candidate -gt 0) {
            $listeners = @(Get-NetTCPConnection -State Listen -LocalPort $candidate)
            if (!$listeners.Count -or @($listeners | Where-Object { $_.LocalAddress -notin @('127.0.0.1','::1') }).Count) {
                throw 'Not loopback'
            }
            $local = @($listeners | Where-Object { $_.LocalAddress -eq '127.0.0.1' })
            if ($local.Count -ne 1 -or @($listeners | Where-Object { $_.OwningProcess -ne $local[0].OwningProcess }).Count) {
                throw 'Listener ownership unclear'
            }
            $owner = Read-Owner $local[0].OwningProcess
            $matchesOwner = @($rows | Where-Object { $_.ProcessId -eq $owner.ProcessId -and $_.CreationDate -eq $owner.CreationDate })
            if ($matchesOwner.Count -ne 1) { throw 'Listener changed' }
            $parent = Read-Owner $owner.ParentProcessId
            if ($parent.CreationDate -gt $owner.CreationDate) { throw 'Parent changed' }
            if ($v2.Count -eq 1) {
                if ($parent.Name -ne 'v2rayN.exe' -or $parent.ProcessId -ne $v2[0].Id -or
                    (Milliseconds $parent.CreationDate) -ne (Milliseconds $v2[0].StartTime)) { throw 'Unrelated client' }
                $parentPath = $parent.ExecutablePath
            } elseif ($parent.Name -notin @('explorer.exe','cmd.exe','powershell.exe','pwsh.exe')) {
                throw 'Unsupported parent'
            }
            $corePath = $owner.ExecutablePath
        }
    } catch { $ambiguous = $true }
}
$result = @{
    clients=$guis.Count; tun_count=$tun.Count; core=($cores.Count -gt 0); v2rayn=($v2.Count -gt 0)
    routed=$v4; ipv6_routed=$v6; ipv6=$ipv6; uplink=$uplink; dns_guard=$dns; pressure=$pressure
    guard=$guard; monitor=$monitor; legacy=$legacy; proxy=($cfg.ProxyEnable -eq 1)
    cage=$cage; ambiguous=$ambiguous; core_path=$corePath; parent_path=$parentPath
}
[Console]::Out.WriteLine((ConvertTo-Json -InputObject $result -Compress))
"""


def _valid_port(value):
    return type(value) is int and 0 < value <= 65535 and value != haven_guard.DEFAULT_PORT


def _executable(path, names):
    if not isinstance(path, str) or not re.fullmatch(r'[a-zA-Z]:\\[^:*?"<>|\x00-\x1f]+', path):
        return False
    entry = PureWindowsPath(path)
    return ('..' not in entry.parts and entry.name.lower() in names
            and 'cage' not in path.lower() and str(entry) == path)


def _classify(data, chosen, configured, managed=False):
    out = _Inventory(_EMPTY)
    if not isinstance(data, dict) or any(type(data.get(k)) is not bool for k in _FLAGS):
        return out
    for key in ('clients', 'tun_count'):
        if type(data.get(key)) is not int or not 0 <= data[key] <= 65535:
            return _Inventory(_EMPTY)
        out[key] = data[key]
    out.update((k, data[k]) for k in _FLAGS)
    out.update(known=True)
    conflict = (out['legacy'] or out['ambiguous'] or (out['guard'] and not managed) or out['cage']
                or out['clients'] > 1 or out['tun_count'] > 1 or not out['uplink']
                or (out['tun_count'] == 1 and not out['routed'])
                or (out['clients'] == 1) != out['v2rayn']
                or out['proxy'] != (configured is not None)
                or configured is not None and configured != chosen)
    if chosen is not None:
        core, parent = data.get('core_path'), data.get('parent_path')
        allowed = {'sing-box.exe', 'xray.exe', 'v2ray.exe'}
        if out['v2rayn']:
            allowed.update({'mihomo.exe', 'sing_box.exe', 'singbox.exe'})
        parent_ok = _executable(parent, {'v2rayn.exe'}) if out['v2rayn'] else parent is None
        if not (_valid_port(chosen) and out['core'] and parent_ok and _executable(core, allowed)):
            conflict = True
        if not conflict:
            out.update(port=chosen, core_path=core, parent_path=parent)
    out.update(conflict=conflict)
    return out


def _collect(port):
    root = config_snapshot._trusted_windows_system_root()
    if not root or not re.fullmatch(r'[a-zA-Z]:\\[^:]+', root):
        raise ValueError
    system = Path(root) / 'System32'
    program = Path(config_snapshot.windows_powershell(root))
    # Ignore user module paths and profiles, including under elevation.
    env = {'SystemRoot': root, 'WINDIR': root, 'PATH': str(system),
           'PSModulePath': str(program.parent / 'Modules')}
    cmd = [program, '-NoLogo', '-NoProfile', '-NonInteractive', '-Command',
           f'$candidate={port if _valid_port(port) else 0}\n' + _QUERY]
    completed = subprocess.run(cmd, cwd=system, env=env, check=True, timeout=35,
                               stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                               stderr=subprocess.DEVNULL, creationflags=subprocess.CREATE_NO_WINDOW)
    if len(completed.stdout) > 32768:
        raise ValueError
    return json.loads(completed.stdout.decode('utf-8-sig'))


def inspect_machine(port=None, *, managed=False):
    """No network access. A selected port is a local candidate, not proof of HTTP support."""
    if sys.platform != 'win32' or (port is not None and not _valid_port(port)):
        return _Inventory(_EMPTY)
    try:
        configured = machine_setup.local_port()
        chosen = port if port is not None else configured
        data = _classify(_collect(chosen), chosen, configured, managed)
        if configured != machine_setup.local_port():
            return _Inventory(_EMPTY)
        data['zone'] = taipei_time.check().get('matched') is True
        return data
    except (OSError, ValueError, TypeError, subprocess.SubprocessError, RecursionError):
        return _Inventory(_EMPTY)


def observe(stop_event, callback):
    """Run on a GUI worker thread. Last callback is a bounded redacted text report."""
    if stop_event.is_set():
        callback('观察已取消。')
        return
    if sys.platform != 'win32':
        callback('仅支持 Windows。')
        return
    inbox = diag.Inbox()
    worker = Thread(target=diag.obs._local, args=(inbox, stop_event), daemon=True)
    start = time.monotonic()
    deadline = start + 72 * 3600
    history = diag.History(start)
    reason = '手动停止'
    worker.start()
    try:
        while not stop_event.is_set():
            now = time.monotonic()
            if now >= deadline:
                reason = '观察时间已到'
                break
            try:
                when, reading = inbox.get(timeout=min(.25, deadline - now))
            except queue.Empty:
                if worker.is_alive() or not inbox.empty():
                    continue
                reason = '采样中止'
                break
            if when >= deadline:
                reason = '观察时间已到'
                break
            if reading is None:
                reason = '采样中止'
                break
            history.add(when, reading)
            callback(f'{history.progress(when)}\n{diag.LABELS[history.state]}')
    finally:
        stop_event.set()
        end = min(deadline, time.monotonic())
        worker.join(timeout=3)
    callback(reason + '\n' + history.render(end))
