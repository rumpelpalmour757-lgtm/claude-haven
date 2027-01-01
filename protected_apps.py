"""Launch one native client in an already isolated, interactive account.

The controller must verify the separate broker first. Application settings
are hints to route requests to it; the OS account filter enforces isolation.
Never launch on behalf of a user, modify their system settings or attach to
an existing GUI process with unknown switches.
"""
import os
from pathlib import Path
import platform
import re
import subprocess
import sys

import config_snapshot
from haven_guard import DEFAULT_PORT, LOOPBACK
from taipei_time import ZONE


PROXY = f"http://{LOOPBACK}:{DEFAULT_PORT}"
_BUSY = "请先完全退出专用账户中已打开的同类客户端，再从保护入口启动。"


class LaunchError(RuntimeError):
    """Safe to display without disclosing installation paths."""


def _verified(system):
    if system == "Windows":
        import windows_haven as policy
    elif system == "Darwin":
        import macos_haven as policy
    else:
        return False
    return policy.check()


def _program(system, home, kind, roots):
    windows = system == "Windows"
    if kind == "cli":
        candidates = [home / ".local/bin" / ("claude.exe" if windows else "claude")]
    elif not windows:
        bundle = "Claude" if kind == "desktop" else "Google Chrome"
        candidates = [root / f"{bundle}.app" / "Contents/MacOS" / bundle for root in roots]
    elif kind == "browser":
        candidates = [root / "Google/Chrome/Application/chrome.exe" for root in roots]
    elif roots:
        candidates = [roots[0] / "app/Claude.exe", roots[0] / "Claude.exe"]
    else:
        candidates = [home / "AppData/Local" / name / "Claude.exe" for name in ("AnthropicClaude", "Claude")]

    for path in candidates:
        if path.is_file() and os.access(path, os.X_OK):
            actual = path.resolve(strict=True)
            # The native macOS CLI launcher links into its version store.
            if actual != path and not (kind == "cli" and actual.parent == home / ".local/share/claude/versions"):
                raise LaunchError("客户端路径指向其他位置，已停止启动。")
            return actual
    raise LaunchError("未找到可执行的原版客户端，请检查专用账户下的安装位置。")


def _fresh_mac(kind, uid):
    name = "Claude" if kind == "desktop" else "Google Chrome"
    status = subprocess.run(
        ["/usr/bin/pgrep", "-x", "-u", str(uid), name], timeout=5, shell=False,
        env={"PATH": "/usr/bin:/bin"}, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    ).returncode
    if status == 0:
        raise LaunchError(_BUSY)
    if status != 1:
        raise LaunchError("无法核实客户端是否已经运行。")


# Use the current user's known folders. Even an offline CLI should not have
# to initialize PowerShell, load a profile or enumerate installed packages.
def _folder(number):
    import ctypes as c

    path = c.create_unicode_buffer(260)
    if c.WinDLL("shell32").SHGetFolderPathW(None, number, None, 0, path):
        raise LaunchError("无法核实专用账户的本机目录。")
    folder = Path(path.value)
    if not folder.is_absolute() or not folder.drive.endswith(":"):
        raise LaunchError("客户端和用户目录必须位于本机。")
    return folder


def _windows_images(exe):
    """Return matching images in this interactive session; unknown paths count as busy."""
    import ctypes as c

    class Process(c.Structure):  # WTS_PROCESS_INFOW
        _fields_ = [("session", c.c_uint32), ("pid", c.c_uint32),
                    ("name", c.c_wchar_p), ("sid", c.c_void_p)]

    kernel, wts = c.WinDLL("kernel32"), c.WinDLL("wtsapi32")
    session, count, rows = c.c_uint32(), c.c_uint32(), c.POINTER(Process)()
    if not kernel.ProcessIdToSessionId(os.getpid(), c.byref(session)) or not wts.WTSEnumerateProcessesW(
            None, 0, 1, c.byref(rows), c.byref(count)):
        raise LaunchError("无法核实当前会话的客户端。")
    images = []
    try:
        kernel.OpenProcess.restype = c.c_void_p
        for index in range(count.value):
            item = rows[index]
            if item.session != session.value or (item.name or "").casefold() != exe:
                continue
            handle = c.c_void_p(kernel.OpenProcess(0x1000, False, item.pid))  # QUERY_LIMITED_INFORMATION
            if not handle:
                images.append(None)
                continue
            try:
                path = c.create_unicode_buffer(32768)
                ok = kernel.QueryFullProcessImageNameW(handle, 0, path, c.byref(c.c_uint32(len(path))))
                images.append(Path(path.value) if ok else None)
            finally:
                kernel.CloseHandle(handle)
    finally:
        wts.WTSFreeMemory(rows)
    return images


def _fresh_windows(kind, home):
    # Both the GUI and the native CLI can be named Claude.exe.
    exe = "chrome.exe" if kind == "browser" else "claude.exe"
    if any(kind == "browser" or image != home / ".local/bin/claude.exe" for image in _windows_images(exe)):
        raise LaunchError(_BUSY)


def _registered_packages(family):
    """Query the current user via AppModel. Never run an executable found by directory scan."""
    import ctypes as c

    api = c.WinDLL("kernel32")
    count, length = c.c_uint32(), c.c_uint32()
    result = api.GetPackagesByPackageFamily(family, c.byref(count), None, c.byref(length), None)
    if result == 0 and count.value == 0:
        return []
    # ERROR_INSUFFICIENT_BUFFER is the expected sizing reply. If the
    # inventory changes before the second call, fail instead of guessing.
    if result != 122 or not 1 <= count.value <= 512 or not 1 <= length.value <= 131072:
        raise OSError("package query failed")
    names = (c.c_wchar_p * count.value)()
    buffer = c.create_unicode_buffer(length.value)
    if api.GetPackagesByPackageFamily(family, c.byref(count), names, c.byref(length), buffer):
        raise OSError("package inventory changed")
    paths = []
    for full in names[:count.value]:
        # A bundle or resource pack is not a runnable app.
        parts = full.split("_")
        if len(parts) != 5 or (parts[0] + "_" + parts[4]).casefold() != family.casefold():
            raise LaunchError("无法确认已注册应用的归属。")
        if parts[3]:
            continue
        length.value = 32768
        path = c.create_unicode_buffer(length.value)
        if api.GetPackagePathByFullName(full, c.byref(length), path) or not Path(path.value).drive.endswith(":"):
            raise LaunchError("无法核实桌面端安装目录。")
        paths.append(Path(path.value))
    return paths


def _appx(local):
    # Include both known identities before first launch and recognize other
    # registered publishers of the same two products in the dedicated profile.
    families = {"Claude_pzs8sxrjxfjjc", "AnthropicPBC.Claude_fnn82j28hfe8t"}
    try:
        for entry in (local / "Packages").iterdir():
            if re.fullmatch(r"(?:AnthropicPBC\.)?Claude_[a-z0-9]{13}", entry.name, re.ASCII | re.I):
                families.add(entry.name)
    except FileNotFoundError:
        pass
    paths = []
    for family in {name.casefold(): name for name in sorted(families)}.values():
        for path in _registered_packages(family):
            if paths or not path.is_absolute():
                raise LaunchError("无法唯一确认桌面端安装目录。")
            paths.append(path)
    return paths


def _windows(kind):
    import ctypes as c

    root = Path(config_snapshot._trusted_windows_system_root())
    name = c.create_unicode_buffer(512)
    if not root.is_absolute() or not c.WinDLL("advapi32").GetUserNameW(name, c.byref(c.c_uint32(len(name)))):
        raise LaunchError("无法确认系统工具目录或当前用户。")
    system = root / "System32"
    home, programs, local = _folder(0x28), _folder(0x26), _folder(0x1c)
    env = dict(SystemRoot=str(root), WINDIR=str(root), USERPROFILE=str(home), USERNAME=name.value,
               APPDATA=str(_folder(0x1a)), LOCALAPPDATA=str(local), TEMP=str(local / "Temp"), TMP=str(local / "Temp"),
               COMSPEC=str(system / "cmd.exe"), ProgramFiles=str(programs), ProgramData=str(_folder(0x23)),
               PATH=";".join(map(str, (system, root, system / "WindowsPowerShell/v1.0",
                                      programs / "Git/cmd", home / ".local/bin"))))
    roots = []
    if kind != "cli":
        _fresh_windows(kind, home)
        roots = [programs, _folder(0x2a), local] if kind == "browser" else _appx(local)
    return home, _program("Windows", home, kind, roots), env


def _locate(system, kind):
    if system == "Windows":
        return _windows(kind)
    import pwd

    account = pwd.getpwuid(os.getuid())
    home = Path(account.pw_dir).resolve(strict=True)
    if kind != "cli":
        _fresh_mac(kind, account.pw_uid)
    env = {"USER": account.pw_name, "LOGNAME": account.pw_name, "SHELL": account.pw_shell,
           "PATH": f"/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin:/usr/local/bin:{home}/.local/bin"}
    return home, _program(system, home, kind, [Path("/Applications"), home / "Applications"]), env


def launch(kind: str) -> subprocess.Popen:
    """The only input is the fixed client name. Return the child for supervision."""
    if type(kind) is not str or kind not in ("desktop", "cli", "browser"):
        raise LaunchError("请选择桌面端、命令行或专用浏览器。")
    try:
        system = platform.system()
        if _verified(system) is not True:
            raise LaunchError("未确认专用账户和出站保护，未启动应用。")
        home, program, env = _locate(system, kind)
        env.update(HOME=str(home), HTTPS_PROXY=PROXY, HTTP_PROXY=PROXY, TZ=ZONE)
        if system == "Darwin":
            env.update(https_proxy=PROXY, http_proxy=PROXY)
        for key in ("LANG", "LC_CTYPE", "TERM", "COLORTERM"):
            if key in os.environ:
                env[key] = os.environ[key]
        args = [str(program)]
        if kind != "cli":
            args.extend([f"--proxy-server={PROXY}", "--proxy-bypass-list=<-loopback>", "--disable-quic",
                         "--force-webrtc-ip-handling-policy=disable_non_proxied_udp"])
        if kind == "browser":
            # Desktop rejects host-resolver-rules. Chrome accepts it and gets
            # its own profile to avoid falling into the default browser session.
            profile = home / ".claude-haven" / "Chrome"
            for folder in (profile.parent, profile):
                folder.mkdir(mode=0o700, exist_ok=True)
                config_snapshot.check_ancestors(folder)
            args.extend([f"--user-data-dir={profile}", "--no-first-run", "--no-default-browser-check",
                         f"--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE {LOOPBACK}", "https://claude.ai/"])
        options = {}
        if kind == "cli" and getattr(sys, "frozen", False):
            if system == "Windows":
                options["creationflags"] = subprocess.CREATE_NEW_CONSOLE
            elif system == "Darwin" and not os.isatty(0):
                # The windowed build has no terminal. Open a fixed bundle
                # resource that repeats authorization in the new terminal.
                args = ["/usr/bin/open", "-b", "com.apple.Terminal",
                        "/Applications/Claude Haven.app/Contents/Resources/Claude-Code.command"]
        return subprocess.Popen(args, env=env, cwd=home, shell=False, close_fds=True, **options)
    except LaunchError:
        raise
    except Exception:
        raise LaunchError("无法核实或启动专用客户端，未使用备用启动方式。") from None
