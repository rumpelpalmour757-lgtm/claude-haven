"""Install an opt-in local account guard, separately from its OS socket rules.

No GUI runs as an administrator. On macOS the root supervisor only reads
policy and writes a private pipe. The network process has no root privileges.
"""
import argparse
import asyncio
import getpass
import json
import os
from pathlib import Path
import plistlib
import secrets
import stat
import subprocess
import sys
import time

SOURCE = Path(__file__).resolve().parent
if __name__ == "__main__" and sys.flags.isolated:
    sys.path.insert(0, str(SOURCE))

from haven_session import SessionGuard, platform_filter, fixed_taipei, supervise

NAME = "ClaudeHavenAccountGuard"
LABEL = "org.claudehaven.account-guard"
PLIST = Path("/Library/LaunchDaemons") / (LABEL + ".plist")
FILES = ("haven_service.py", "haven_session.py", "haven_guard.py", "taipei_time.py",
         "build_routing.py", "config_snapshot.py")
OPTIONS = ("-I", "-S", "-B")


def _known(code):
    import ctypes
    path = ctypes.create_unicode_buffer(260)
    if ctypes.WinDLL("shell32").SHGetFolderPathW(None, code, None, 0, path) or not Path(path.value).is_absolute():
        raise PermissionError
    return Path(path.value)


def home():
    if sys.platform == "darwin":
        return Path("/Library") / NAME
    if sys.platform == "win32":
        return _known(0x26) / NAME
    raise OSError("unsupported system")


def approved():
    try:
        return platform_filter().verify() is True and fixed_taipei() is True
    except Exception:
        return False


def read_approval(pipe):
    fields = pipe.readline(64).split()
    try:
        return len(fields) == 2 and fields[0] == b"1" and 0 <= time.monotonic() - float(fields[1]) < 8
    except ValueError:
        return False


def _mac_parent():
    import pwd
    if os.geteuid() != 0:
        raise PermissionError
    user = pwd.getpwnam("nobody")
    if not user.pw_uid or not user.pw_gid:
        raise PermissionError
    cmd = [sys.executable, *OPTIONS, str(SOURCE / "haven_service.py"), "--listen"]
    process = subprocess.Popen(cmd, user=user.pw_uid, group=user.pw_gid, extra_groups=[],
                               cwd="/", env={"PATH": "/usr/bin:/bin:/usr/sbin:/sbin", "HOME": "/var/empty"},
                               stdin=subprocess.PIPE, close_fds=True)
    with process.stdin as pipe:
        pipe.write((SOURCE / "launch.key").read_bytes() + (SOURCE / "broker.json").read_bytes() + b"\n")
        pipe.flush()
        while process.poll() is None:
            started = time.monotonic()
            pipe.write(f"{int(approved())} {started}\n".encode("ascii"))
            pipe.flush()
            time.sleep(4)
    raise OSError("listener exited")


def _listen():
    if sys.platform == "darwin":
        import pwd
        if os.geteuid() != pwd.getpwnam("nobody").pw_uid or os.geteuid() == 0:
            raise PermissionError
        pipe = sys.stdin.buffer
        key, config = pipe.read(32), pipe.readline(200)
        def check():
            if pipe.peek(1) == b"":
                # Parent exited. launchd starts a new pair.
                raise SystemExit(1)
            return read_approval(pipe)
    else:
        if platform_filter().current_sid() != "S-1-5-19":
            raise PermissionError
        key = (SOURCE / "launch.key").read_bytes()
        config = (SOURCE / "broker.json").read_bytes()
        check = approved
    port, ip = json.loads(config)
    # macOS waits on the pipe. A second timer would accumulate stale readings.
    guard = SessionGuard(key, proxy_port=port, expected_ip=ip)
    asyncio.run(supervise(guard, check, delay=0 if sys.platform == "darwin" else 4))


def mac_job(python, folder):
    return plistlib.dumps({"Label": LABEL, "ProgramArguments": [str(python), *OPTIONS,
                           str(folder / "haven_service.py"), "--supervise"],
                           "KeepAlive": True, "ThrottleInterval": 10, "WorkingDirectory": "/"})


def _run(*args, env=None):
    subprocess.run(args, check=True, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                   stderr=subprocess.DEVNULL, timeout=30, env=env, cwd=Path(args[0]).parent)


def _mac_start(folder, python):
    with PLIST.open("xb") as f:
        f.write(mac_job(python, folder))
        os.fchmod(f.fileno(), 0o644)
    try:
        _run("/bin/launchctl", "bootstrap", "system", PLIST)
    except BaseException:
        PLIST.unlink()
        raise


def _system():
    import ctypes
    path = ctypes.create_unicode_buffer(32768)
    if not 0 < ctypes.WinDLL("kernel32").GetSystemDirectoryW(path, len(path)) < len(path):
        raise PermissionError
    return Path(path.value)


def _task(python, folder, create):
    system = _system()
    # PowerShell and Task Scheduler need real local profile and temp
    # directories, even when no profile script or user module is loaded.
    local = _known(0x1c)
    env = {"SystemRoot": str(system.parent), "WINDIR": str(system.parent), "SystemDrive": system.drive,
           "USERPROFILE": str(_known(0x28)), "ProgramFiles": str(_known(0x26)), "ProgramData": str(_known(0x23)),
           "APPDATA": str(_known(0x1a)), "LOCALAPPDATA": str(local), "TEMP": str(local / "Temp"),
           "TMP": str(local / "Temp"), "COMSPEC": str(system / "cmd.exe"), "PATH": str(system), "PSModulePath": str(system / "WindowsPowerShell/v1.0/Modules"),
           "HAVEN_EXE": str(python), "HAVEN_HOME": str(folder), "HAVEN_TASK": NAME}
    script = r"""
$ErrorActionPreference = 'Stop'
$name = $env:HAVEN_TASK
$arguments = '-I -S -B ' + [char]34 + (Join-Path $env:HAVEN_HOME 'haven_service.py') + [char]34 + ' --listen'
"""
    if create:
        script += r"""
$action = New-ScheduledTaskAction -Execute $env:HAVEN_EXE -Argument $arguments -WorkingDirectory $env:HAVEN_HOME
$principal = New-ScheduledTaskPrincipal -UserId 'S-1-5-19' -LogonType ServiceAccount
$settings = New-ScheduledTaskSettingsSet -StartWhenAvailable -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartInterval (New-TimeSpan -Minutes 1) -RestartCount 999 -MultipleInstances IgnoreNew
Register-ScheduledTask -TaskName $name -TaskPath '\' -Action $action -Principal $principal -Trigger (New-ScheduledTaskTrigger -AtStartup) -Settings $settings | Out-Null
try {
    Start-ScheduledTask -TaskName $name -TaskPath '\'
    Start-Sleep -Seconds 3
    if ((Get-ScheduledTask -TaskName $name -TaskPath '\').State -ne 'Running') { throw 'Listener did not start' }
} catch {
    Unregister-ScheduledTask -TaskName $name -TaskPath '\' -Confirm:$false
    throw
}
"""
    else:
        script += r"""
$task = Get-ScheduledTask -TaskName $name -TaskPath '\'
if ($task.Actions.Count -ne 1 -or $task.Actions[0].Execute -ne $env:HAVEN_EXE -or $task.Actions[0].Arguments -ne $arguments) { throw 'Different task' }
Stop-ScheduledTask -InputObject $task
Unregister-ScheduledTask -InputObject $task -Confirm:$false
"""
    _run(system / "WindowsPowerShell/v1.0/powershell.exe", "-NoProfile", "-NonInteractive",
         "-Command", script, env=env)


def _names():
    return (*FILES, "windows_haven.py" if sys.platform == "win32" else "macos_haven.py")


def _stage(port, ip, python):
    folder = home()
    folder.mkdir(mode=0o755)  # no replacement, not even a dangling link
    key = folder / "launch.key"
    config = folder / "broker.json"
    try:
        if sys.platform == "win32":
            sid = platform_filter().account_sid()
            _run(_system() / "icacls.exe", folder, "/inheritance:r", "/grant:r",
                 "*S-1-5-18:(OI)(CI)F", "*S-1-5-32-544:(OI)(CI)F", "*S-1-5-19:(OI)(CI)RX", f"*{sid}:RX")
        else:
            folder.chmod(0o755)
        for name in _names():
            data = (SOURCE / name).read_bytes()
            with (folder / name).open("xb") as target:
                target.write(data)
                if sys.platform == "darwin":
                    os.fchmod(target.fileno(), 0o644)
        for path, data in ((config, json.dumps([port, ip]).encode("ascii")), (key, secrets.token_bytes(32))):
            with path.open("xb") as target:
                if sys.platform == "darwin":
                    os.fchmod(target.fileno(), 0o600)
                target.write(data)
        if sys.platform == "win32":
            _run(_system() / "icacls.exe", key, "/grant:r", f"*{sid}:R")
            _task(python, folder, True)
        else:
            _run("/bin/chmod", "+a", "user:havenprotected allow read,readattr", key)
            _mac_start(folder, python)
    except BaseException:
        _clean(folder)
        raise


def _clean(folder):
    for name in (*_names(), "launch.key", "broker.json"):
        (folder / name).unlink(missing_ok=True)
    folder.rmdir()


def _python():
    if not (sys.flags.isolated and sys.flags.no_site and sys.dont_write_bytecode):
        raise PermissionError
    python = Path(sys.executable).resolve(strict=True)
    if sys.platform == "win32":
        import ctypes
        if not ctypes.WinDLL("shell32").IsUserAnAdmin() or not python.is_relative_to(_known(0x26)):
            raise PermissionError
    elif sys.platform == "darwin":
        if os.geteuid() != 0 or not python.is_relative_to("/Library/Frameworks/Python.framework"):
            raise PermissionError
        for path in (python, *python.parents, PLIST.parent):
            info = path.lstat()
            if info.st_uid or info.st_mode & 0o022 or stat.S_ISLNK(info.st_mode):
                raise PermissionError
    else:
        raise PermissionError
    return python


def install(port, ip):
    SessionGuard(bytes(32), proxy_port=port, expected_ip=ip)  # validate without connecting
    python = _python()
    if not platform_filter().verify():
        raise PermissionError
    _stage(port, ip, python)


def remove():
    python, folder = _python(), home()
    if folder.resolve(strict=True) != folder or set(p.name for p in folder.iterdir()) != set((*_names(), "launch.key", "broker.json")):
        raise PermissionError
    if sys.platform == "win32":
        _task(python, folder, False)
    else:
        if PLIST.read_bytes() != mac_job(python, folder):
            raise PermissionError
        _run("/bin/launchctl", "bootout", "system/" + LABEL)
        PLIST.unlink()
    _clean(folder)


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    actions = parser.add_mutually_exclusive_group(required=True)
    for option in ("install", "remove", "listen", "supervise"):
        actions.add_argument("--" + option, action="store_true")
    args = parser.parse_args()
    try:
        if args.install:
            print("Install the dedicated guard at startup. No system timezone or proxy changes.")
            port = int(input("Local HTTP upstream port: "))
            ip = getpass.getpass("Expected public IPv4 (not displayed): ").strip()
            install(port, ip)
            print("Guard installed. Use Start-Haven in the protected account.")
        elif args.remove:
            remove()
            print("Guard removed. Account socket rules were not removed.")
        elif not sys.flags.isolated or not sys.flags.no_site or SOURCE != home():
            raise PermissionError
        elif args.listen:
            _listen()
        elif sys.platform == "darwin":
            _mac_parent()
        else:
            raise PermissionError
    except Exception:
        print("Guard operation failed. Verify installation, interpreter, permissions and account policy.", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
