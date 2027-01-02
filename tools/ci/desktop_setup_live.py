"""Install, fail, open and remove the real one-file Windows setup on a disposable GitHub runner."""
import base64
import ctypes as c
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import threading
import time
import winreg

HERE = Path(__file__).resolve().parent
OUTPUT = Path(os.environ['RUNNER_TEMP']) / 'haven-desktop'
SETUP = OUTPUT / 'Claude-Haven-Setup-windows-x64.exe'
PROGRAMS = Path(os.environ['ProgramFiles'])
FOLDER = PROGRAMS / 'Claude Haven'
EXE = FOLDER / 'Claude Haven.exe'
STATUS = FOLDER / 'state/status.json'
LINKS = (Path(os.environ['ProgramData']) / 'Microsoft/Windows/Start Menu/Programs/Claude Haven.lnk',
         Path(os.environ['PUBLIC']) / 'Desktop/Claude Haven.lnk')
APPS = r'SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\Claude Haven'
TITLE = 'Claude Haven  ·  本地工作台'


def powershell(script):
    # The workflow shell is PowerShell 7. Its module path breaks Windows PowerShell.
    env = {k: v for k, v in os.environ.items() if k.upper() != 'PSMODULEPATH'}
    return subprocess.run(['powershell', '-NoProfile', '-NonInteractive', '-Command',
                           "$ErrorActionPreference='Stop'; " + script], check=True, timeout=60, env=env,
                          stdout=subprocess.PIPE).stdout.decode('utf-8', 'replace').strip()


def run(exe, expected):
    result = subprocess.run([exe, '--non-interactive'], capture_output=True, timeout=200)
    assert result.returncode == expected, (exe.name, result.returncode, expected, result.stderr.decode('utf-8', 'replace'))


def listed():
    try:
        with winreg.OpenKey(winreg.HKEY_LOCAL_MACHINE, APPS, 0, winreg.KEY_READ | winreg.KEY_WOW64_64KEY) as key:
            return {name: winreg.QueryValueEx(key, name)[0] for name in ('UninstallString', 'DisplayVersion', 'DisplayName')}
    except FileNotFoundError:
        return None


def absent():
    assert not FOLDER.exists() and not any(link.exists() for link in LINKS) and listed() is None
    assert not powershell("Get-ScheduledTask | Where-Object { $_.TaskName -like 'ClaudeHaven*' } | ForEach-Object TaskName")
    leftovers = [p.name for p in PROGRAMS.iterdir() if p.name.startswith('Haven-')]
    for name in leftovers:  # Only the uninstaller that was running, queued for the next restart.
        assert name.endswith('.exe'), name
        pending = powershell(r"(Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager')"
                             ".PendingFileRenameOperations -join '|'")
        assert name in pending, name
        (PROGRAMS / name).unlink()


def failed_install_undoes_itself():
    # Stop the new background check as soon as it starts, so setup cannot confirm it.
    stop = threading.Event()

    def interfere():
        while not stop.wait(.2):
            subprocess.run(['taskkill', '/F', '/IM', EXE.name], capture_output=True)
    thread = threading.Thread(target=interfere)
    thread.start()
    try:
        run(SETUP, 25)
    finally:
        stop.set()
        thread.join()
    absent()
    print('PASS a failed installation removes everything it added', flush=True)


def fresh_status():
    data = json.loads(STATUS.read_bytes())
    assert data.keys() == {'network', 'tick', 'time', 'timezone'}
    return data['tick']


def screen(name):
    from PIL import ImageGrab
    folder = OUTPUT / 'screens'
    folder.mkdir(exist_ok=True)
    image = ImageGrab.grab()
    image.save(folder / (name + '.png'))
    # Also in the log, for reviewers who cannot open artifacts. A fresh runner shows no personal data.
    small = io.BytesIO()
    image.convert('P', palette=1, colors=64).save(small, 'PNG', optimize=True)
    print(f'::group::screenshot {name}\n' + base64.encodebytes(small.getvalue()).decode() + '::endgroup::', flush=True)


def window():
    # Open it the way a person does: through the desktop shortcut.
    user = c.WinDLL('user32.dll')
    user.FindWindowW.restype = c.c_void_p
    os.startfile(LINKS[1])
    deadline = time.monotonic() + 60
    while not (hwnd := user.FindWindowW(None, TITLE)):
        assert time.monotonic() < deadline, 'The workbench did not open'
        time.sleep(.5)
    user.SetForegroundWindow(c.c_void_p(hwnd))
    time.sleep(20)  # Let the first local reading finish.
    screen('workbench')
    user.ShowWindow(c.c_void_p(hwnd), 6)  # Minimized: the desktop and taskbar icons stay in view.
    time.sleep(2)
    screen('desktop')
    run(FOLDER / '卸载.exe', 42)  # Never removes files while the window is open.
    user.PostMessageW(c.c_void_p(hwnd), 0x10, 0, 0)
    while user.FindWindowW(None, TITLE):
        assert time.monotonic() < deadline + 60, 'The workbench did not close'
        time.sleep(.5)
    print('PASS desktop shortcut opens the workbench', flush=True)


def network():
    """Production profile code against the installed copy, without touching runner traffic."""
    from unittest.mock import patch
    import machine_runtime as runtime
    import workbench_deploy
    import workbench_live
    with patch.object(sys, 'frozen', True, create=True), patch.object(sys, 'executable', str(EXE)):
        assert workbench_deploy.runtime_paths() == (EXE, EXE)
        workbench_live.network(EXE)
        runtime.provision(EXE, None, True, None, lambda _: None)
        try:
            run(FOLDER / '卸载.exe', 45)
            assert EXE.exists() and runtime.home().exists()
        finally:
            runtime.remove(EXE)
    print('PASS the uninstaller keeps the program while its network profile is active', flush=True)


def account():
    powershell(r"""
$bytes = [byte[]]::new(32)
$rng = [Security.Cryptography.RandomNumberGenerator]::Create()
$rng.GetBytes($bytes)
$secret = ConvertTo-SecureString ('a9Z!' + [Convert]::ToBase64String($bytes)) -AsPlainText -Force
$user = New-LocalUser -Name HavenProtected -Password $secret -Description 'Claude Haven dedicated account'
$group = Get-LocalGroup -SID 'S-1-5-32-545'
if ($user.SID.Value -notin @(Get-LocalGroupMember -Group $group | ForEach-Object { $_.SID.Value })) {
    Add-LocalGroupMember -Group $group -Member $user
}
""")
    try:
        subprocess.run([sys.executable, '-I', '-B', HERE / 'desktop_guard_live.py'], check=True, timeout=300)
    finally:
        powershell('Remove-LocalUser -Name HavenProtected')


def main():
    sys.path[:0] = [str(HERE.parents[1]), str(HERE)]
    absent()
    failed_install_undoes_itself()
    started = time.monotonic()
    run(SETUP, 0)
    print(f'PASS installed in {time.monotonic() - started:.0f} s from one {SETUP.stat().st_size / 2**20:.0f} MiB file', flush=True)
    try:
        assert all(link.exists() for link in LINKS)
        entry = listed()
        assert entry['UninstallString'] == f'"{FOLDER / "卸载.exe"}"' and entry['DisplayName'] == 'Claude Haven', entry
        run(SETUP, 21)
        run(FOLDER / '专用保护.exe', 30)
        before = fresh_status()
        time.sleep(28)
        assert fresh_status() > before
        print('PASS Settings entry, duplicate refusal and background check', flush=True)
        window()
        network()
        account()
    finally:
        run(FOLDER / '卸载.exe', 0)
    absent()
    print('PASS one-step removal leaves nothing behind', flush=True)
    LINKS[1].write_bytes(b'another icon')
    run(SETUP, 0)
    run(FOLDER / '卸载.exe', 0)
    assert LINKS[1].read_bytes() == b'another icon'
    LINKS[1].unlink()
    absent()
    print("PASS reinstall, and someone else's desktop icon of the same name is kept", flush=True)


if __name__ == '__main__':
    if (sys.platform != 'win32' or not sys.flags.isolated or not __debug__ or
            os.getenv('GITHUB_ACTIONS') != 'true' or os.getenv('RUNNER_ENVIRONMENT') != 'github-hosted'):
        raise SystemExit('Disposable hosted Windows runner required')
    main()
