"""Launch one native client in an already isolated, interactive account.

The controller must verify the separate broker first. Application settings
are hints to route requests to it; the OS account filter enforces isolation.
Never launch on behalf of a user, modify their system settings or attach to
an existing GUI process with unknown switches.
"""
import json
import os
from pathlib import Path
import platform
import subprocess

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


# Discover the current profile and same-session GUI from Windows, not PATH,
# the caller's HOME, a shortcut, or a system-wide list of package versions.
_WINDOWS_INFO = r"""
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$homePath = [Environment]::GetFolderPath('UserProfile')
$pf = [Environment]::GetFolderPath('ProgramFiles')
$roots = @()
if ($env:HAVEN_KIND -ne 'cli') {
    $session = (Get-Process -Id $PID).SessionId
    $exe = if ($env:HAVEN_KIND -eq 'browser') { 'chrome' } else { 'Claude' }
    $cli = Join-Path $homePath '.local\bin\claude.exe'
    $running = @(Get-Process | Where-Object {
        $_.ProcessName -eq $exe -and $_.SessionId -eq $session -and $_.Path -ne $cli
    })
    if ($running.Count) { exit 31 }
    if ($env:HAVEN_KIND -eq 'browser') {
        $roots = @($pf, [Environment]::GetFolderPath('ProgramFilesX86'), [Environment]::GetFolderPath('LocalApplicationData'))
    } else {
        $packages = @(Get-AppxPackage | Where-Object { $_.Name -in 'Claude','AnthropicPBC.Claude' })
        if ($packages.Count -gt 1) { exit 32 }
        if ($packages.Count) { $roots = @($packages[0].InstallLocation) }
    }
}
@{home=$homePath; roots=$roots; programs=$pf; user=[Environment]::UserName} | ConvertTo-Json -Compress
"""


def _windows(kind):
    root = Path(config_snapshot._trusted_windows_system_root())
    if not root.is_absolute():
        raise LaunchError("无法确认系统工具目录。")
    system = root / "System32"
    env = {"SystemRoot": str(root), "WINDIR": str(root), "PATH": str(system)}
    result = subprocess.run(
        [config_snapshot.windows_powershell(root), "-NoLogo", "-NoProfile", "-NonInteractive",
         "-Command", _WINDOWS_INFO],
        env={**env, "HAVEN_KIND": kind}, shell=False, cwd=system, timeout=12, stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0),
    )
    if result.returncode == 31:
        raise LaunchError(_BUSY)
    result.check_returncode()
    data = json.loads(result.stdout)
    home, programs = Path(data["home"]), Path(data["programs"])
    roots = [Path(p) for p in data["roots"]]
    if any(not p.is_absolute() or not p.drive.endswith(":") for p in [home, programs, *roots]):
        raise LaunchError("客户端和用户目录必须位于本机。")
    local = home / "AppData/Local"
    env.update(USERPROFILE=str(home), USERNAME=data["user"], APPDATA=str(home / "AppData/Roaming"),
               LOCALAPPDATA=str(local), TEMP=str(local / "Temp"), TMP=str(local / "Temp"),
               COMSPEC=str(system / "cmd.exe"), ProgramFiles=str(programs),
               PATH=";".join(map(str, (system, root, system / "WindowsPowerShell/v1.0",
                                      programs / "Git/cmd", home / ".local/bin"))))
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
        return subprocess.Popen(args, env=env, cwd=home, shell=False, close_fds=True)
    except LaunchError:
        raise
    except Exception:
        raise LaunchError("无法核实或启动专用客户端，未使用备用启动方式。") from None
