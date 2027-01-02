"""Exercise the deployed source tree and real Tk controls on disposable GitHub Windows only."""
import os
from pathlib import Path
import shutil
import subprocess
import sys
import time


def hosted():
    if (sys.platform != 'win32' or not sys.flags.isolated or not sys.flags.no_site or not __debug__ or
            os.getenv('GITHUB_ACTIONS') != 'true' or os.getenv('RUNNER_ENVIRONMENT') != 'github-hosted'):
        raise SystemExit('Hosted Windows runner required')


def prepare():
    # setup-python is in the writable tool cache. Use a fresh, protected
    # stdlib-only copy on this disposable runner, never weaken the product checks.
    source = Path(sys.base_prefix)
    target = Path(os.environ['ProgramFiles']) / 'Haven CI CPython'
    target.mkdir()
    for p in source.iterdir():
        if p.name in ('Lib', 'DLLs', 'tcl'):
            shutil.copytree(p, target / p.name, ignore=shutil.ignore_patterns('site-packages', '__pycache__'))
        elif p.suffix.lower() in ('.dll', '.exe'):
            shutil.copyfile(p, target / p.name)
    subprocess.run([target / 'python.exe', '-I', '-S', '-B', '-X', 'utf8', __file__, 'exercise'],
                   cwd=Path(__file__).resolve().parents[2], check=True, timeout=630)


def exercise():
    import tkinter as tk
    driver = Path.cwd() / 'workbench_deploy.py'
    def deploy(*args, expected=0):
        result = subprocess.run([sys.executable, '-I', '-S', '-B', '-X', 'utf8', driver, *args], timeout=75)
        assert result.returncode == expected, ('Deployment status', result.returncode, expected)
    deploy()
    deploy('--apply')
    deploy('--apply', expected=1)
    deploy()
    folder = Path(sys.executable).parent.parent / 'Claude Haven Workbench'
    sys.path.insert(0, str(folder))
    sys.argv[:] = [str(folder / 'workbench.py')]
    import workbench_deploy
    import desktop_home
    import machine_inventory
    import machine_runtime
    import workbench_events
    import workbench_guard
    import review_window
    import guard_window
    import haven_start
    python, entry = workbench_deploy.runtime_paths()
    assert not machine_runtime.home().exists()
    assert not haven_start.dedicated_login()
    print('PASS deployment, protected manifest, shortcut and duplicate refusal', flush=True)
    # Exercise the exact GUI invocation. Close only the window we created.
    with subprocess.Popen([python, '-I', '-S', '-B', entry], cwd=folder) as process:
        workbench_deploy._powershell(r"""
$p = Get-Process -Id ([int]$env:CHILD)
for ($i=0; $i -lt 60; $i++) {
    $p.Refresh()
    if ($p.MainWindowTitle -like 'Claude Haven*') { break }
    Start-Sleep -Milliseconds 250
}
if ($p.MainWindowTitle -notlike 'Claude Haven*') { throw 'Workbench window missing' }
for ($i=0; $i -lt 20; $i++) {
    if ($p.HasExited) { break }
    $null = $p.CloseMainWindow()
    Start-Sleep -Milliseconds 700
}
""", CHILD=str(process.pid))
        assert process.wait(timeout=40) == 0
    print('PASS actual pythonw desktop startup and normal close', flush=True)
    root = tk.Tk()
    errors = []
    root.report_callback_exception = lambda *args: errors.append(args[0].__name__)
    app = desktop_home.Home(root)
    def until(test, seconds=60):
        deadline = time.monotonic() + seconds
        while not test():
            root.update()
            if errors or time.monotonic() > deadline:
                raise AssertionError(('Tk callback or timeout', errors))
            time.sleep(.08)
    try:
        until(lambda: not app.busy)
        assert app.updated['text'].strip() and app.tables['home'].get_children()
        for key in app.PAGES:
            app.nav[key].invoke()
            root.update()
            assert app.active == key and app.pages[key].winfo_ismapped()
        app.select('events')
        app.events()
        until(lambda: not app.busy)
        assert '48' in app.timeline.get('1.0', 'end')
        app.select('observe')
        app.toggle.invoke()
        until(lambda: app.recording is not None and len(app.recording.changes) > 0, 30)
        app.toggle.invoke()
        until(lambda: app.recording is None)
        assert app.report and '自动恢复' in app.report
        app.unsaved = False
        assert not errors
    finally:
        if app.recording is not None:
            app.recording.stop.set()
        root.destroy()
    print('PASS interactive tabs, local event timeline and passive observation', flush=True)
    assert not machine_runtime.home().exists()
    network(entry)
    deploy('--remove')
    assert not folder.exists()
    print('PASS protected workbench removal', flush=True)


def network(exe):
    import machine_inventory as inventory
    import machine_runtime as runtime
    import machine_tunnel as tunnel
    assert exe.is_file() and not runtime.home().exists()
    data = inventory.inspect_machine()
    if not data['known']:
        raise AssertionError(('Inventory failed', [k for k in inventory._FLAGS if data.get(k) is None]))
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
        runtime.remove(exe)
    assert runtime._zone_state() == before and not runtime.home().exists()
    print('PASS Workbench profile rollback and login task ownership')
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
    hosted()
    if sys.argv[1:] == ['exercise']:
        exercise()
    else:
        prepare()
