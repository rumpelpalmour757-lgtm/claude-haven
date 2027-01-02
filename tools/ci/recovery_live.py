"""The real v2rayN with its real TUN on a disposable GitHub Windows runner, broken on purpose.

The "node" is a local SOCKS server that leaves through the runner's own adapter, so this
proves the detection and the restart, not a real line. Never run this on your own computer.
"""
import ctypes
import hashlib
import json
import os
from pathlib import Path
import shutil
import sqlite3
import subprocess
import sys
import tempfile
from threading import Event, Thread
import time
import zipfile

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
import net_probe  # noqa: E402
import network_recovery as nr  # noqa: E402
import v2rayn_recovery as v2rayn  # noqa: E402

URL = 'https://github.com/2dust/v2rayN/releases/download/7.25.6/v2rayN-windows-64.zip'
SHA256 = '9b94718c2a214a246b04dec84b9a27f1f0ced8489c2dd25eb80a0fbb806bd13f'
UIA = r"""
Add-Type -AssemblyName UIAutomationClient; Add-Type -AssemblyName UIAutomationTypes
$app = Get-Process v2rayN
$window = [Windows.Automation.AutomationElement]::FromHandle($app.MainWindowHandle)
function Item($id) {
    $window.FindFirst('Descendants', [Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::AutomationIdProperty, $id))
}
"""


def ps(script, check=True):
    return subprocess.run(['powershell.exe', '-NoProfile', '-NonInteractive', '-STA', '-Command', script], check=check,
                          stdin=subprocess.DEVNULL, capture_output=True, timeout=60).stdout.decode('utf-8', 'replace').strip()


def until(test, seconds, what):
    begin = time.monotonic()
    while time.monotonic() - begin < seconds:
        if test():
            return time.monotonic() - begin
        time.sleep(1)
    raise AssertionError(('Timeout', what, nr.status(FILES), nr.history(FILES)))


def suspend(pid):
    kernel = ctypes.WinDLL('kernel32')
    kernel.OpenProcess.restype = ctypes.c_void_p
    handle = ctypes.c_void_p(kernel.OpenProcess(0x1FFFFF, False, pid))
    assert handle.value and ctypes.WinDLL('ntdll').NtSuspendProcess(handle) == 0
    kernel.CloseHandle(handle)


def cores(folder):
    rows = ps("Get-CimInstance Win32_Process | Where-Object { $_.ExecutablePath -like '%s*' } | "
              "ForEach-Object { '{0} {1}' -f $_.ProcessId, $_.Name }" % (str(folder / 'bin') + os.sep)).splitlines()
    return {name.lower(): int(pid) for pid, name in (row.split() for row in rows)}


def last(result=None):
    rows = nr.history(FILES)
    return rows and (result is None or rows[0]['result'] == result) and rows[0]


def ordinary_use(seconds):
    """Real pages must load, and the watcher must really have been reading, or quiet proves nothing."""
    begin, loaded, seen = time.monotonic(), [], [time.time()]
    while time.monotonic() - begin < seconds:
        loaded.append(subprocess.run(['curl.exe', '--noproxy', '*', '-sf', '-m', '15', '-o', 'NUL',
                                      'https://www.iana.org/'], timeout=20).returncode == 0)
        seen.append(nr.status(FILES)['seen'] or 0)
        time.sleep(4)
    now = time.time()
    seen = sorted({*(s for s in seen if s >= seen[0] - 30), now})
    hole = max(b - a for a, b in zip(seen, seen[1:]))
    # One page may fail on a shared runner. More than a tenth is not ordinary use.
    assert len(loaded) >= seconds / 25 and sum(loaded) >= .9 * len(loaded), ('pages', loaded)
    assert hole < 45, ('no readings for', hole)
    return f'{sum(loaded)} of {len(loaded)} pages loaded, readings at most {hole:.0f} s apart'


class Client:
    """The real v2rayN, a local node, and the TUN switched on."""


def start(node_rules=()):
    if os.getenv('GITHUB_ACTIONS') != 'true' or os.getenv('RUNNER_ENVIRONMENT') != 'github-hosted':
        raise SystemExit('Hosted Windows runner required')
    temp = Path(os.environ['RUNNER_TEMP'])
    archive = temp / 'v2rayn.zip'
    subprocess.run(['curl.exe', '-sSL', '-o', archive, URL], check=True, timeout=300)
    assert hashlib.sha256(archive.read_bytes()).hexdigest() == SHA256
    with zipfile.ZipFile(archive) as data:
        data.extractall(temp / 'client')
    folder = temp / 'client' / 'v2rayN-windows-64'
    adapter = ps("(Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Sort-Object RouteMetric | Select-Object -First 1).InterfaceAlias")

    # The node. Another name, so nothing mistakes it for a core of the client.
    shutil.copyfile(folder / 'bin/sing_box/sing-box.exe', temp / 'node.exe')
    (temp / 'node.json').write_text(json.dumps({
        'log': {'disabled': True}, 'dns': {'servers': [{'type': 'https', 'tag': 'd', 'server': '1.1.1.1'}]},
        'inbounds': [{'type': 'socks', 'listen': '127.0.0.1', 'listen_port': 31080}],
        'outbounds': [{'type': 'direct', 'tag': 'direct'}],
        'route': {'default_interface': adapter, 'default_domain_resolver': 'd', 'rules': list(node_rules)}}),
        encoding='utf-8')

    def node():
        return subprocess.Popen([temp / 'node.exe', 'run', '-c', temp / 'node.json'],
                                stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

    server = node()
    client = folder / 'v2rayN.exe'
    first = subprocess.Popen([client], cwd=folder)
    time.sleep(20)  # Creates its own database.
    first.kill()
    first.wait(timeout=10)
    with sqlite3.connect(folder / 'guiConfigs/guiNDB.db') as database:
        database.execute('insert into ProfileItem (IndexId, ConfigType, ConfigVersion, Subid, IsSub, Remarks, Address, '
                         'Port, Password, Username, Network, StreamSecurity) values (?,?,?,?,?,?,?,?,?,?,?,?)',
                         ('5000000000000000001', 4, 4, '', 0, 'ci', '127.0.0.1', 31080, '', '', 'raw', ''))
    database.close()
    subprocess.Popen([client], cwd=folder)
    time.sleep(15)
    print('v2rayN shows:', ps(UIA + "(Item 'txtRunningServerDisplay').Current.Name"), flush=True)
    ps(UIA + "(Item 'togEnableTun').GetCurrentPattern([Windows.Automation.TogglePattern]::Pattern).Toggle()")
    for _ in range(12):
        reading = v2rayn.read_fast()
        state = v2rayn.classify(reading)
        if state == 'ready':
            break
        time.sleep(5)
    else:
        print('reading', {k: reading.get(k) for k in ('apps', 'ownedCores', 'sessionCores', 'proxy', 'cards', 'routes')})
        print('cores', cores(folder))
        raise AssertionError(('v2rayN TUN did not come up', state))
    print('cores', sorted(cores(folder)), 'families', sorted(v2rayn.routed_families(reading)), flush=True)
    until(lambda: net_probe.probe() == 'ok', 60, 'traffic through v2rayN')
    print('PASS real v2rayN and its real TUN carry traffic', flush=True)
    world = Client()
    world.folder, world.adapter, world.node, world.server, world.exe = folder, adapter, node, server, client
    return world


def stop_all():
    ps('Get-Process v2rayN, sing-box, xray, node -ErrorAction SilentlyContinue | Stop-Process -Force', check=False)


def main():
    world = start()
    folder, node, server = world.folder, world.node, world.server
    ps(UIA + "$window.GetCurrentPattern([Windows.Automation.WindowPattern]::Pattern).Close()")
    time.sleep(3)
    assert ps('(Get-Process v2rayN).MainWindowHandle') == '0'

    FILES.write('settings.json', {'mode': 'recover', 'protect': 'off'})
    stop = Event()
    service = Thread(target=nr.run, args=(FILES, stop))
    service.start()
    try:
        until(lambda: nr.status(FILES)['state'] == 'ok', 90, 'first healthy state')
        begin = time.monotonic()
        used = "(Get-Process powershell | Measure-Object CPU -Sum).Sum"
        cpu = float(ps(used) or 0)
        print('ordinary use:', ordinary_use(120), flush=True)
        print(f'reader used {float(ps(used) or 0) - cpu:.1f} s of processor time in {time.monotonic() - begin:.0f} s', flush=True)
        assert not nr.history(FILES) and nr.status(FILES)['state'] == 'ok'
        print('PASS two minutes of ordinary traffic, no false alarm', flush=True)

        # Frozen core: the adapter and the routes stay, nothing comes back.
        before = cores(folder)
        suspend(before['sing-box.exe'])
        begin = time.monotonic()
        assert v2rayn.classify(v2rayn.read_fast()) == 'ready', 'The old check should still call this healthy'
        row = until(lambda: last('recovered'), 180, 'recovery from a frozen core') and last()
        assert row['action'] == 'reload' and net_probe.probe() == 'ok'
        assert cores(folder)['sing-box.exe'] != before['sing-box.exe']
        print(f'PASS frozen core with v2rayN in the tray: back after {time.monotonic() - begin:.0f} s', row, flush=True)

        # Dead line: the node stops answering and returns. No restart may happen meanwhile.
        before = cores(folder)
        server.kill()
        until(lambda: nr.status(FILES)['state'] == 'down', 120, 'dead line noticed')
        time.sleep(30)
        server = node()
        until(lambda: last('self'), 90, 'line back')
        assert cores(folder) == before, 'The client was restarted although the line was dead'
        print('PASS dead line named and left alone', last(), flush=True)
    finally:
        stop.set()
        service.join(timeout=40)
        stop_all()
    text = (FILES.folder / 'history.json').read_text()
    assert '127.0.0.1' not in text and '.exe' not in text and os.environ['USERNAME'] not in text
    print('PASS history holds only times and fixed words', flush=True)


FILES = nr.Files(Path(tempfile.mkdtemp()))

if __name__ == '__main__':
    main()
