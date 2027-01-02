"""Install an opt-in local account guard, separately from its OS socket rules.

No client runs as an administrator. On macOS the root supervisor only reads
policy and writes a private pipe. The network process has no root privileges.
"""
import argparse
import asyncio
import getpass
import json
import os
from pathlib import Path
import plistlib
import queue
import secrets
import stat
import subprocess
import sys
import threading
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
MARKER = b"desktop-v1"


def _frozen():
    return getattr(sys, "frozen", False) is True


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


class NetworkApproval:
    """One reader per boot. Never store network identifiers or change routes."""
    def __init__(self):
        self.previous = None
        self._lock = threading.Lock()
        self._newest = 0

    def __call__(self):
        with self._lock:
            self._newest = number = self._newest + 1
        try:
            token = platform_filter().network_token()
        except Exception:
            token = None
        token = token if isinstance(token, bytes) and token else None
        with self._lock:
            if number != self._newest:
                return False  # Given up as stuck and answering late. A newer query counts.
            previous, self.previous = self.previous, token
        # A handover without an offline interval must revoke the old result.
        # The next matching observation wakes the new check automatically.
        return token is not None and previous in (None, token) and approved()


def read_approval(pipe):
    fields = pipe.readline(64).split()
    try:
        return len(fields) == 2 and fields[0] == b"1" and 0 <= time.monotonic() - float(fields[1]) < 8
    except ValueError:
        return False


def _answer(check, seconds=90):
    # macOS has stopped answering. Leave, and launchd (KeepAlive) starts a fresh pair.
    answers = queue.Queue()

    def ask():
        try:
            answers.put((check(), None))
        except Exception as exc:
            answers.put((None, exc))

    threading.Thread(target=ask, daemon=True).start()
    try:
        answer, error = answers.get(timeout=seconds)
    except queue.Empty:
        raise OSError("the system query does not return") from None
    if error is not None:
        raise error
    return answer


def _mac_parent():
    import pwd
    if os.geteuid() != 0:
        raise PermissionError
    user = pwd.getpwnam("nobody")
    if not user.pw_uid or not user.pw_gid:
        raise PermissionError
    cmd = ([sys.executable, "--guard-listen"] if _frozen() else
           [sys.executable, *OPTIONS, str(SOURCE / "haven_service.py"), "--listen"])
    process = subprocess.Popen(cmd, user=user.pw_uid, group=user.pw_gid, extra_groups=[],
                               cwd="/", env={"PATH": "/usr/bin:/bin:/usr/sbin:/sbin", "HOME": "/var/empty"},
                               stdin=subprocess.PIPE, close_fds=True)
    with process.stdin as pipe:
        folder = home() if _frozen() else SOURCE
        pipe.write((folder / "launch.key").read_bytes() + (folder / "broker.json").read_bytes() + b"\n")
        pipe.flush()
        check = NetworkApproval()
        while process.poll() is None:
            started = time.monotonic()
            pipe.write(f"{int(_answer(check))} {started}\n".encode("ascii"))
            pipe.flush()
            time.sleep(4)
    raise OSError("listener exited")


async def _scheduled(folder, guard, check):
    # A windowless task can still be serving while the scheduler processes
    # EndTask. Only the installer can create this file in the guarded folder.
    job = asyncio.create_task(supervise(guard, check))
    try:
        while not job.done():
            if os.path.lexists(folder / "remove.pending"):
                return
            await asyncio.wait((job,), timeout=1)
        await job
    finally:
        job.cancel()
        await asyncio.gather(job, return_exceptions=True)


def _listen():
    if sys.platform == "darwin":
        import pwd
        if os.geteuid() != pwd.getpwnam("nobody").pw_uid or os.geteuid() == 0:
            raise PermissionError
        pipe = os.fdopen(0, "rb", closefd=False) if _frozen() else sys.stdin.buffer
        key, config = pipe.read(32), pipe.readline(200)
        def check():
            if pipe.peek(1) == b"":
                # Parent exited. launchd starts a new pair.
                raise SystemExit(1)
            return read_approval(pipe)
    else:
        if platform_filter().current_sid() != "S-1-5-19":
            raise PermissionError
        folder = home() if _frozen() else SOURCE
        key = (folder / "launch.key").read_bytes()
        config = (folder / "broker.json").read_bytes()
        check = NetworkApproval()
    port, ip = json.loads(config)
    # macOS waits on the pipe. A second timer would accumulate stale readings.
    guard = SessionGuard(key, proxy_port=port, expected_ip=ip, automatic=True)
    if sys.platform == "win32" and _frozen():
        return asyncio.run(_scheduled(folder, guard, check))
    mac = sys.platform == "darwin"  # Its parent asks the system. Here there is only one pipe to read.
    asyncio.run(supervise(guard, check, delay=0 if mac else 4, spare=0 if mac else 5))


def mac_job(python, folder):
    command = ([str(python), "--guard-supervise"] if _frozen() else
               [str(python), *OPTIONS, str(folder / "haven_service.py"), "--supervise"])
    return plistlib.dumps({"Label": LABEL, "ProgramArguments": command,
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
    if _frozen():
        try:
            _wait_listener(folder)
        except BaseException:
            _run("/bin/launchctl", "bootout", "system/" + LABEL)
            PLIST.unlink()
            raise


def _system():
    import ctypes
    path = ctypes.create_unicode_buffer(32768)
    if not 0 < ctypes.WinDLL("kernel32").GetSystemDirectoryW(path, len(path)) < len(path):
        raise PermissionError
    return Path(path.value)


def _task_action(python, folder):
    args = "--guard-listen" if _frozen() else f'-I -S -B "{folder / "haven_service.py"}" --listen'
    return {"Command": str(python), "Arguments": args,
            "WorkingDirectory": str(folder)}


def task_xml(python, folder):
    from xml.etree import ElementTree as ET
    root = ET.Element("Task", version="1.2", xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task")
    triggers = ET.SubElement(root, "Triggers")
    ET.SubElement(ET.SubElement(triggers, "BootTrigger"), "Enabled").text = "true"
    # Windows does not count an exit code as a failure, so RestartOnFailure never brings back a
    # service that ended by itself. Try every minute instead. A running one is left alone.
    again = ET.SubElement(triggers, "TimeTrigger")
    repeat = ET.SubElement(again, "Repetition")
    ET.SubElement(repeat, "Interval").text = "PT1M"
    ET.SubElement(repeat, "StopAtDurationEnd").text = "false"
    ET.SubElement(again, "StartBoundary").text = "2020-01-01T00:00:00"
    ET.SubElement(again, "Enabled").text = "true"
    principal = ET.SubElement(ET.SubElement(root, "Principals"), "Principal", id="Guard")
    ET.SubElement(principal, "UserId").text = "S-1-5-19"
    ET.SubElement(principal, "RunLevel").text = "LeastPrivilege"
    settings = ET.SubElement(root, "Settings")
    for tag, value in (("MultipleInstancesPolicy", "IgnoreNew"), ("DisallowStartIfOnBatteries", "false"),
                       ("StopIfGoingOnBatteries", "false"), ("StartWhenAvailable", "true"),
                       ("ExecutionTimeLimit", "PT0S")):
        ET.SubElement(settings, tag).text = value
    restart = ET.SubElement(settings, "RestartOnFailure")
    ET.SubElement(restart, "Interval").text = "PT1M"
    ET.SubElement(restart, "Count").text = "999"
    action = ET.SubElement(ET.SubElement(root, "Actions", Context="Guard"), "Exec")
    for tag, value in _task_action(python, folder).items():
        ET.SubElement(action, tag).text = value
    return ET.tostring(root, encoding="utf-16", xml_declaration=True)


def task_matches(xml, python, folder):
    from xml.etree import ElementTree as ET
    # Redirected schtasks output can be in the console code page even if
    # its XML prolog says UTF-16. Never accept an ambiguous command path.
    if b"\x00" not in xml:
        xml = xml.decode("oem", errors="strict")
    root = ET.fromstring(xml)
    actions = root.find("{*}Actions")
    return (actions is not None and len(actions) == 1 and actions.find("{*}Exec") is not None
            and all(actions[0].findtext("{*}" + k) == v for k, v in _task_action(python, folder).items()))


def _scheduler(operation, *args):
    system = _system()
    env = {"SystemRoot": str(system.parent), "WINDIR": str(system.parent), "PATH": str(system)}
    return subprocess.run([system / "schtasks.exe", operation, "/TN", NAME, *args], cwd=system,
                          env=env, check=True, timeout=30, stdin=subprocess.DEVNULL,
                          stdout=subprocess.PIPE, stderr=subprocess.DEVNULL).stdout


def _wait_listener(folder):
    import socket
    import hmac
    import haven_session
    from haven_guard import LOOPBACK, DEFAULT_PORT
    # Prove this is our listener without renewing a client lease or
    # triggering an external check. An unsigned request can only get closed.
    key = (folder / "launch.key").read_bytes()
    deadline = time.monotonic() + 20
    while time.monotonic() < deadline:
        nonce = secrets.token_hex(32).encode("ascii")
        try:
            with socket.create_connection((LOOPBACK, DEFAULT_PORT), timeout=1) as peer:
                peer.sendall(haven_session.request(bytes(32), nonce))
                expected = haven_session.reply(key, nonce, False)
                data = bytearray()
                while len(data) <= len(expected) and time.monotonic() < deadline:
                    chunk = peer.recv(128)
                    if not chunk:
                        break
                    data.extend(chunk)
                if hmac.compare_digest(data, expected):
                    return
        except OSError:
            pass
        time.sleep(.3)
    raise OSError("listener not confirmed")


def _stop_task():
    # Disable first. Otherwise the trigger that fires every minute can start the service again
    # between /End and /Delete, and nothing would be left to stop that process.
    _scheduler("/Change", "/DISABLE")
    _scheduler("/End")


def _task(python, folder, create):
    if create:
        # No /F. An existing task must never be replaced, even during rollback.
        path = folder / "install.xml"
        with path.open("xb") as f:
            f.write(task_xml(python, folder))
        try:
            _scheduler("/Create", "/XML", str(path))
        finally:
            path.unlink()
    if not task_matches(_scheduler("/Query", "/XML"), python, folder):
        raise PermissionError
    if create:
        try:
            _scheduler("/Run")
            _wait_listener(folder)
            return
        except BaseException:
            try:
                _stop_task()
            finally:
                _scheduler("/Delete", "/F")
            raise
    _stop_task()
    _scheduler("/Delete", "/F")


def _names():
    if _frozen():
        return ("desktop.install",)
    if sys.platform == "win32":
        return (*FILES, "windows_haven.py", "wifi_observation.py", "inspect_unix_network.py")
    return (*FILES, "macos_haven.py")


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
            data = MARKER if name == "desktop.install" else (SOURCE / name).read_bytes()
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
    # Windows can briefly retain a working-directory handle after the
    # listener has closed. Retry only this exact, now empty directory.
    for attempt in range(21):
        try:
            folder.rmdir()
            return
        except OSError as error:
            if getattr(error, "winerror", None) not in (5, 32) or attempt == 20:
                raise
            time.sleep(.25)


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


def _stop(python, folder):
    expected = {*_names(), "launch.key", "broker.json"}
    layouts = [expected]
    if sys.platform == "win32" and not _frozen():
        # Earlier installations predate network detection. Keep removal safe.
        layouts.append(expected - {"wifi_observation.py", "inspect_unix_network.py"})
    if folder.resolve(strict=True) != folder or set(p.name for p in folder.iterdir()) not in layouts:
        raise PermissionError
    if sys.platform == "win32":
        _task(python, folder, False)
    else:
        if PLIST.read_bytes() != mac_job(python, folder):
            raise PermissionError
        _run("/bin/launchctl", "bootout", "system/" + LABEL)
        PLIST.unlink()


def remove():
    python, folder = _python(), home()
    _stop(python, folder)
    _clean(folder)


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    actions = parser.add_mutually_exclusive_group(required=True)
    for option in ("install", "remove", "listen", "supervise"):
        actions.add_argument("--" + option, action="store_true")
    args = parser.parse_args()
    try:
        if args.install:
            print("Start the guard at boot and check the exit through the local proxy when online.")
            print("Checks run even before login. No system timezone or proxy changes.")
            port = int(input("Local HTTP upstream port: "))
            ip = getpass.getpass("Expected public IPv4 (not displayed): ").strip()
            install(port, ip)
            print("Guard installed. No login required for network checks. Start-Haven opens clients.")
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
