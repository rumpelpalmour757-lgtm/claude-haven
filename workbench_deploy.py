"""Deploy the Windows source workbench. No network, package installation or service changes.

Run an audited copy with an all-users CPython and -I -S -B. The deployment
driver imports only the standard library, never a module from the source tree.
"""
from __future__ import annotations

import ctypes as c
from functools import lru_cache
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import stat
import subprocess
import sys


APP = 'Claude Haven Workbench'
ENTRY = 'workbench.py'
MARKER = '.haven-install'
MANIFEST = '.haven-files.json'
ICON = 'workbench.ico'  # Generated locally from the reviewed logo, never copied from a working tree.
DIRECTORIES = ('docs', 'docs/images')
# Fixed reviewed inputs. Never glob a working copy or carry reports, secrets,
# logs, cache files, local configs, or old binaries into the protected tree.
FILES = (
    ENTRY, 'workbench_actions.py', 'workbench_events.py', 'workbench_guard.py', 'workbench_deploy.py',
    'desktop_home.py', 'desktop_check.py', 'review_window.py', 'guard_window.py',
    'machine_inventory.py', 'machine_network.py', 'machine_runtime.py',
    'machine_setup.py', 'machine_tunnel.py', 'machine_watch.py',
    'haven_guard.py', 'haven_service.py', 'haven_session.py', 'haven_start.py',
    'windows_haven.py', 'protected_apps.py', 'taipei_time.py', 'exit_check.py',
    'tun_diagnostics.py', 'tun_tcp.py', 'tun_observe.py', 'v2rayn_watch.py',
    'v2rayn_recovery.py', 'wifi_observation.py', 'network_monitor.py',
    'live_network.py', 'inspect_unix_network.py', 'config_snapshot.py',
    'build_routing.py', 'routing_review.py', 'routing_validation.py',
    'audit_account_export.py', 'audit_client_boundary.py', 'client_review.py',
    'claude_local_data.py', 'environment_report.py', 'risk_model.py', 'share_report.py',
    'Collect-WindowsEvidence.ps1', 'LICENSE', 'THIRD-PARTY-NOTICES.md',
    'docs/index.html', 'docs/app.js', 'docs/styles.css', 'docs/images/logo.png',
    'docs/images/desktop-preview.svg', 'docs/images/hajimi-mascot.svg',
    'docs/CLIENT-BOUNDARY-AND-LEAK-REPORT.md', 'docs/CLAUDE-PRIVACY-REVIEW.md',
)
_TRUSTED = {
    'S-1-5-18', 'S-1-5-32-544',
    'S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464',  # TrustedInstaller
}
# Generic write/all, write owner/DACL, delete, write attributes/EA/data,
# append, add files/subdirectories and delete child.
_WRITE = 0x500D0156


class Refused(Exception):
    """Only fixed nonpersonal messages are sent to the console."""


def _require(ok, message='无法核实文件、目录或权限，已停止。'):
    if not ok:
        raise Refused(message)


@lru_cache(maxsize=None)
def _dll(name):
    return c.WinDLL(name + '.dll', winmode=0x800, use_last_error=True)


def _known(code):
    buffer = c.create_unicode_buffer(260)
    _require(not _dll('shell32').SHGetFolderPathW(None, code, None, 0, buffer))
    return Path(buffer.value)


def _system():
    buffer = c.create_unicode_buffer(32768)
    _require(0 < _dll('kernel32').GetSystemDirectoryW(buffer, len(buffer)) < len(buffer))
    return Path(buffer.value)


def _sid(pointer):
    out = c.c_wchar_p()
    _require(_dll('advapi32').ConvertSidToStringSidW(pointer, c.byref(out)))
    try:
        return out.value
    finally:
        _dll('kernel32').LocalFree(out)


def _protected(path):
    """Require trusted ownership and reject effective write grants to others.

    Do not use os.access or check only the location. The requesting process
    can itself be elevated. Reject unfamiliar ACE types instead of guessing.
    """
    adv = _dll('advapi32')
    owner, acl, sd = c.c_void_p(), c.c_void_p(), c.c_void_p()
    _require(adv.GetNamedSecurityInfoW(str(path), 1, 5, c.byref(owner), None,
                                       c.byref(acl), None, c.byref(sd)) == 0)
    try:
        _require(owner.value and acl.value and _sid(owner) in _TRUSTED,
                 '需要系统或管理员组拥有的受保护目录和文件。')
        # ACL.AceCount, then the standard ACE header, mask and in-line SID.
        for i in range(c.c_uint16.from_address(acl.value + 4).value):
            ace = c.c_void_p()
            _require(adv.GetAce(acl, i, c.byref(ace)))
            kind, flags = c.string_at(ace, 2)
            if flags & 8 or kind == 1:  # INHERIT_ONLY or ACCESS_DENIED_ACE
                continue
            _require(kind == 0)
            if c.c_uint32.from_address(ace.value + 4).value & _WRITE:
                _require(_sid(c.c_void_p(ace.value + 8)) in _TRUSTED,
                         '普通用户可改写程序或其所在目录，不能用于工作台。')
    finally:
        _dll('kernel32').LocalFree(sd)


def _stat(path, directory=False):
    info = path.lstat()
    _require(not getattr(info, 'st_file_attributes', 0) & stat.FILE_ATTRIBUTE_REPARSE_POINT)
    _require(stat.S_ISDIR(info.st_mode) if directory else
             stat.S_ISREG(info.st_mode) and info.st_nlink == 1)
    return info


def _folder(path):
    _require(path.is_absolute() and re.fullmatch('[a-zA-Z]:', path.drive)
             and '..' not in path.parts and _dll('kernel32').GetDriveTypeW(path.anchor) == 3)
    for ancestor in (*reversed(path.parents), path):
        _stat(ancestor, True)
    _require(path.resolve(strict=True) == path)


def _read(path, limit=4 * 1024 * 1024):
    info = _stat(path)
    _require(0 < info.st_size <= limit)
    with path.open('rb') as stream:
        _require(os.path.samestat(info, os.fstat(stream.fileno())))
        data = stream.read(limit + 1)
    _require(len(data) == info.st_size)
    return data


def _python(programs, root):
    _require(sys.platform == 'win32' and sys.implementation.name == 'cpython'
             and sys.version_info >= (3, 10) and c.sizeof(c.c_void_p) == 8
             and sys.flags.isolated and sys.flags.no_site and sys.flags.dont_write_bytecode,
             '需要 Windows 全机安装的 64 位 CPython 3.10 或更新版本，请带 -I -S -B 参数。')
    exe = Path(sys.executable)
    base = exe.parent
    _require(exe.name.lower() in {'python.exe', 'pythonw.exe'} and base != programs
             and base.is_relative_to(programs) and base == Path(sys.prefix) == Path(sys.base_prefix),
             '请使用 Program Files 里的全机版 Python，不能使用用户目录或虚拟环境。')
    _folder(base)
    for directory in (base, *base.parents):
        _protected(directory)
        if directory == programs:
            break
    for item in sys.path:
        path = Path(item)
        _require(path == root or (path.is_relative_to(base) and '..' not in path.parts))
        if path != root and os.path.lexists(path):
            _stat(path, path.is_dir())
            _protected(path)
    for path in (base / 'python.exe', base / 'pythonw.exe', base / 'Lib', base / 'DLLs', base / 'tcl'):
        _stat(path, path.suffix != '.exe')
        _protected(path)
    try:
        import tkinter
    except ImportError:
        raise Refused('Python 缺少 Tk，未更改系统。') from None
    for folder, filename in ((f'tcl{tkinter.TclVersion}', 'init.tcl'), (f'tk{tkinter.TkVersion}', 'tk.tcl')):
        lib = base / 'tcl' / folder
        _stat(lib, True)
        _protected(lib)
        _stat(lib / filename)
        _protected(lib / filename)
    return base / 'pythonw.exe'


def _paths():
    _require(sys.platform == 'win32', '工作台部署仅支持 Windows。')
    programs = _known(0x26)
    root = programs / APP
    return root, _python(programs, root)


def _payload(folder, installed=False):
    _folder(folder)
    files = FILES
    for item in DIRECTORIES:
        _stat(folder / item, True)
    if installed:
        files = (*FILES, ICON)
        names = set(files) | set(DIRECTORIES) | {MARKER, MANIFEST}
        for directory in (folder, *(folder / item for item in DIRECTORIES)):
            _protected(directory)
            for path in directory.iterdir():
                rel = path.relative_to(folder).as_posix()
                _require(rel in names, '工作台中有未登记的文件，已停止。')
                _stat(path, rel in DIRECTORIES)
                _protected(path)
    return {name: _read(folder / name) for name in files}


def _manifest(data, token, python):
    return dict(schema=1, id=token, python=str(python), files={
        name: hashlib.sha256(value).hexdigest() for name, value in data.items()
    })


def _verify(root, python):
    data = _payload(root, True)
    token = _read(root / MARKER, 32).decode('ascii')
    _require(re.fullmatch('[0-9a-f]{32}', token))
    metadata = json.loads(_read(root / MANIFEST, 32768))
    _require(metadata == _manifest(data, token, python), '工作台文件或解释器已变化，已停止。')
    return token


def runtime_paths():
    """Validate the running deployed copy before returning the fixed UAC/task targets."""
    root, python = _paths()
    _require(Path(__file__) == root / 'workbench_deploy.py' and Path(sys.argv[0]) == root / ENTRY,
             '请从已部署的桌面入口打开工作台。')
    _verify(root, python)
    return python, root / ENTRY


def _powershell(script, **values):
    system = _system()
    shell = system / 'WindowsPowerShell/v1.0/powershell.exe'
    env = dict(SystemRoot=str(system.parent), WINDIR=str(system.parent), PATH=str(system),
               PSModulePath=str(shell.parent / 'Modules'), **values)
    return subprocess.run([shell, '-NoLogo', '-NoProfile', '-NonInteractive', '-Command',
                           "$ErrorActionPreference='Stop'; $env:PSModulePath=$PSHOME+'\\Modules'; " + script],
                          cwd=system, env=env, check=True, timeout=35, stdin=subprocess.DEVNULL,
                          stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                          creationflags=subprocess.CREATE_NO_WINDOW).stdout


def _icon(folder):
    icon = _powershell(r"""
Add-Type -AssemblyName System.Drawing
$src = [Drawing.Bitmap]::new($env:LOGO)
$bmp = [Drawing.Bitmap]::new($src, 64, 64)
$icon = [Drawing.Icon]::FromHandle($bmp.GetHicon())
$out = [IO.MemoryStream]::new()
$icon.Save($out)
$out.Position = 0
$out.CopyTo([Console]::OpenStandardOutput())
""", LOGO=str(folder / 'docs/images/logo.png'))
    _require(icon.startswith(b'\0\0\1\0') and len(icon) < 65536)
    return icon


def _shortcut(path, root, python, token, create=False):
    if create:
        _require(not os.path.lexists(path))
    else:
        _stat(path)
    _powershell(r"""
$w = New-Object -ComObject WScript.Shell
$s = $w.CreateShortcut($env:LINK)
if ($env:CREATE -eq 'yes') {
    if (Test-Path -LiteralPath $env:LINK) { throw 'Occupied' }
    $s.TargetPath = $env:PYTHONW
    $s.WorkingDirectory = $env:WORKBENCH
    $s.Arguments = $env:ARGS
    $s.Description = $env:MARKER
    $s.IconLocation = $env:ICON + ',0'
    $s.Save()
    $s = $w.CreateShortcut($env:LINK)
}
if ($s.TargetPath -ne $env:PYTHONW -or $s.WorkingDirectory -ne $env:WORKBENCH -or
    ($s.IconLocation -replace ',\s*0$', '') -ne $env:ICON -or
    $s.Arguments -cne $env:ARGS -or $s.Description -cne $env:MARKER) { throw 'Unexpected shortcut' }
""", LINK=str(path), WORKBENCH=str(root), PYTHONW=str(python), CREATE='yes' if create else 'no',
                ARGS=f'-I -S -B "{root / ENTRY}"', MARKER=APP + ' ' + token, ICON=str(root / ICON))
    _stat(path)


def _require_unused(root):
    for name in ('Claude Haven Network', 'ClaudeHavenAccountGuard'):
        _require(not os.path.lexists(root.parent / name), '请先撤销整机网络和专用保护配置。')
    _powershell(r"""
if (Get-ScheduledTask -TaskPath '\' | Where-Object {
    $_.TaskName -in @('ClaudeHavenNetwork','ClaudeHavenAccountGuard') }) { throw 'Task remains' }
$needle = $env:SCRIPT.Replace('\','\\').Replace("'","\'")
$query = "SELECT ProcessId FROM Win32_Process WHERE (Name='python.exe' OR Name='pythonw.exe') " +
         "AND (CommandLine LIKE '%$needle%' OR CommandLine IS NULL)"
if (Get-CimInstance -Query $query) { throw 'Workbench in use or unreadable' }
""", SCRIPT=str(root / ENTRY))


def _erase(folder, written, directories):
    # Only exact, individually recorded files. Never recurse or follow links.
    _folder(folder)
    for name in reversed(written):
        path = folder / name
        _folder(path.parent)
        _stat(path)
        path.unlink()
    for name in reversed(directories):
        _folder(folder / name)
        (folder / name).rmdir()
    folder.rmdir()


def _deploy(root, python, link, data):
    _require(not os.path.lexists(root) and not os.path.lexists(link), '已有同名目录或快捷方式，未覆盖。')
    token = secrets.token_hex(16)
    stage = root.with_name(APP + '-' + token)
    temp = link.with_name(APP + '-' + token + '.lnk')
    _require(not os.path.lexists(temp))
    directories, written = [], []
    published = linked = False

    def put(name, content):
        with (stage / name).open('xb') as stream:
            written.append(name)
            stream.write(content)

    stage.mkdir()
    try:
        _protected(stage)
        for name in DIRECTORIES:
            (stage / name).mkdir()
            directories.append(name)
        for name, content in data.items():
            put(name, content)
        icon = _icon(stage)
        put(ICON, icon)
        put(MARKER, token.encode())
        put(MANIFEST, json.dumps(_manifest({**data, ICON: icon}, token, python), sort_keys=True).encode())
        _require(_verify(stage, python) == token)
        stage.rename(root)  # Windows rename refuses an existing destination.
        published = True
        _shortcut(temp, root, python, token, create=True)
        temp.rename(link)
        linked = True
        _shortcut(link, root, python, token)
        _require(_verify(root, python) == token)
    except BaseException:
        try:
            path = link if linked else temp
            if published and os.path.lexists(path):
                if linked:
                    _shortcut(path, root, python, token)
                else:
                    _stat(path)  # A failed WSH save may leave an incomplete temporary link.
                path.unlink()
        finally:
            _erase(root if published else stage, written, directories)
        raise


def main(argv=None):
    args = sys.argv[1:] if argv is None else argv
    try:
        _require(args in ([], ['--apply'], ['--remove']), '只接受 --apply、--remove 或无参数检查。')
        root, python = _paths()
        desktop = _known(0x19)
        _folder(desktop)
        _protected(desktop)
        link = desktop / (APP + '.lnk')
        if args:
            _require(_dll('shell32').IsUserAnAdmin(), '部署或撤销需要管理员权限。')
        if args == ['--remove'] or (not args and os.path.lexists(root)):
            token = _verify(root, python)
            _shortcut(link, root, python, token)
            if not args:
                print('工作台及公共桌面入口校验通过，未作更改。')
                return 0
            _require_unused(root)
            link.unlink()
            _erase(root, [MARKER, MANIFEST, ICON, *FILES], DIRECTORIES)
            print('工作台和公共桌面入口已撤销。网络配置未改动。')
            return 0
        data = _payload(Path(__file__).absolute().parent)
        for name, content in data.items():
            if name.endswith('.py'):
                compile(content, name, 'exec')
        _require(not os.path.lexists(link), '公共桌面已有同名入口，未覆盖。')
        if not args:
            print('解释器、Tk、源码及目标目录检查通过。未部署，未更改网络。')
            return 0
        _deploy(root, python, link, data)
        print('工作台已部署。请从公共桌面打开 Claude Haven Workbench。网络配置未改动。')
        return 0
    except Refused as error:
        print(str(error))
    except Exception:
        print('未完成。请确认使用全机 Python，核对工作台文件与目录权限。撤销前请关闭工作台，先移除网络和专用保护。')
    return 1


if __name__ == '__main__':
    if sys.stdout is not None:
        sys.stdout.reconfigure(errors='backslashreplace')
    raise SystemExit(main())
