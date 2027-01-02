"""Actual install, TUN and rollback on an isolated hosted Windows machine only."""
import os
from pathlib import Path
import subprocess
import sys
import time


def main():
    if (sys.platform != 'win32' or not sys.flags.isolated or not __debug__ or
            os.getenv('GITHUB_ACTIONS') != 'true' or os.getenv('RUNNER_ENVIRONMENT') != 'github-hosted'):
        raise SystemExit('Hosted Windows runner required')
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
    import haven_service
    import machine_inventory as inventory
    import machine_runtime as runtime
    import machine_tunnel as tunnel
    exe = haven_service._known(0x26) / 'Claude Haven' / 'Claude Haven.exe'
    assert exe.is_file() and not runtime.home().exists()
    assert inventory.inspect_machine()['known'], 'Inventory must be readable'
    assert runtime._protect(runtime._protect(b'test'), True) == b'test'
    before = runtime._zone_state()
    def broken_progress(_):
        raise RuntimeError('simulated UI failure')
    try:
        runtime.provision(exe, None, True, None, broken_progress)
    except RuntimeError as err:
        assert str(err) == 'simulated UI failure'
    else:
        raise AssertionError('Missing UI failure')
    assert not runtime.home().exists() and runtime._zone_state() == before
    try:
        runtime.provision(exe, None, True, None, lambda _: None)
        assert runtime.zone.check()['matched']
        r = runtime.receipt(exe)
        runtime.task(exe, r, 'register')
        try:
            assert runtime.task(exe, r, 'active') != b'yes'
        finally:
            runtime.task(exe, r, 'remove')
    finally:
        subprocess.run([exe, '--network-remove'], check=True, timeout=100)
    assert runtime._zone_state() == before and not runtime.home().exists()
    print('PASS Installed profile rollback and login task ownership')
    folder = Path(os.environ['RUNNER_TEMP']) / 'haven-network-check'
    folder.mkdir()
    for name in tunnel.FILES:
        (folder / name).write_bytes(tunnel.fetch(name))
    proxy = tunnel.upstream('127.0.0.1', 3128)
    config = tunnel.configuration(proxy, str(exe))
    runtime.check(folder, tunnel.encode(config))
    runtime.check(folder, tunnel.encode(tunnel.configuration(tunnel.upstream('1.1.1.1', 443, 'proxy.example'))))
    print('PASS Both production configurations accepted by pinned Windows engine')
    # Exercise the real driver and both address families without redirecting
    # runner control traffic, credentials or DNS through a test interface.
    config['inbounds'][0].update(auto_route=False, strict_route=False, dns_mode='disabled')
    config['log'] = {'level': 'error', 'timestamp': False}
    options = runtime._options()
    options['stderr'] = subprocess.PIPE
    with subprocess.Popen(runtime.command(folder, 'run'), stdin=subprocess.PIPE,
                          cwd=folder, stdout=subprocess.DEVNULL, **options) as child:
        try:
            child.stdin.write(tunnel.encode(config))
            child.stdin.close()
            for _ in range(15):
                time.sleep(1)
                if child.poll() is not None:
                    # This process has only static CI input, no user profiles.
                    raise AssertionError('TUN engine exited: ' + ascii(child.stderr.read(1024)))
                if runtime.ps(r"""
$nic = Get-NetAdapter | Where-Object { $_.Name -eq 'Haven-TUN' -and $_.Status -eq 'Up' }
if ($nic) {
    $addresses = @(Get-NetIPAddress -InterfaceIndex $nic.ifIndex | ForEach-Object { $_.IPAddress })
    if ('172.29.249.1' -in $addresses -and 'fd92:35e1:72df::1' -in $addresses) { Write-Output 'ready' }
}
""") == b'ready':
                    print('PASS Live dual-stack Wintun adapter')
                    break
            else:
                raise TimeoutError('Missing TUN addresses')
        finally:
            if child.poll() is None:
                child.terminate()
                child.wait(timeout=10)
    runtime.check_paths()


if __name__ == '__main__':
    main()
