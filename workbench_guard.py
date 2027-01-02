"""Explicit, elevated account protection for the deployed Windows source workbench."""
import os
import socket
import sys
import time

import haven_guard
import haven_service as service
import machine_setup
import windows_haven as rules
import workbench_deploy as deploy


INSTALL, REMOVE = '--guard-install', '--guard-remove'
RECEIPT, STOPPED, CLEANING = 'workbench.install', 'workbench.stopped', 'workbench.cleaning'
TITLE = 'Claude Haven · 专用账户保护'


def _dialog(kind, text):
    from tkinter import Tk, messagebox
    root = Tk()
    root.withdraw()
    try:
        if kind == 'confirm':
            return messagebox.askyesno(TITLE, text, default='no', parent=root)
        show = messagebox.showinfo if kind == 'info' else messagebox.showerror
        show(TITLE, text, parent=root)
    finally:
        root.destroy()


def _account():
    import winreg
    sid = rules.account_sid()  # Dedicated local account, matching description, not an administrator.
    if sid == rules.current_sid():
        raise PermissionError
    try:
        with winreg.OpenKey(winreg.HKEY_USERS, sid):
            raise PermissionError
    except FileNotFoundError:
        return sid


def _identity():
    if sys.platform != 'win32' or service._frozen() or not machine_setup._admin():
        raise PermissionError
    python, entry = deploy.runtime_paths()
    if service.SOURCE != entry.parent or service._python() != python:
        raise PermissionError
    token = deploy._read(entry.parent / deploy.MARKER, 32)
    return python, b'workbench-guard-v1\n' + token + b'\n' + _account().encode('ascii')


def _verify_files(folder, receipt):
    """Never adopt a pre-existing script-mode or packaged desktop guard."""
    deploy._folder(folder)
    deploy._protected(folder)
    names = {p.name for p in folder.iterdir()}
    scripts = set(service._names())
    files = scripts | {'launch.key', 'broker.json'}
    if receipt is None:  # Only immediately after a successful, exclusive installation.
        phase = None
    else:
        phases = names.intersection((RECEIPT, STOPPED, CLEANING))
        if len(phases) != 1:
            raise PermissionError
        phase = phases.pop()
        names.remove(phase)
        deploy._stat(folder / phase)
        deploy._protected(folder / phase)
        if deploy._read(folder / phase, 256) != receipt:
            raise PermissionError
    if not names <= files or (phase != CLEANING and names != files):
        raise PermissionError
    for name in names:
        path = folder / name
        info = deploy._stat(path)
        deploy._protected(path)
        if name in scripts and deploy._read(path) != deploy._read(service.SOURCE / name):
            raise PermissionError
        if name == 'launch.key' and info.st_size != 32:
            raise PermissionError
        if name == 'broker.json' and not 0 < info.st_size <= 200:
            raise PermissionError
    return phase, names


def _absent_task():
    deploy._powershell(r"""
if (Get-ScheduledTask -TaskPath '\' | Where-Object { $_.TaskName -eq 'ClaudeHavenAccountGuard' }) {
    throw 'Task present'
}
""")


def _offline():
    # The scheduler may return while the service is still releasing its socket.
    deadline = time.monotonic() + 25
    while (remaining := deadline - time.monotonic()) > 0:
        try:
            with socket.create_connection((haven_guard.LOOPBACK, haven_guard.DEFAULT_PORT),
                                          timeout=min(5, remaining)):
                pass
        except ConnectionRefusedError:
            return
        except TimeoutError:
            # Windows can retry a loopback SYN before reporting refusal.
            # Silence is inconclusive, so keep the filters until a real refusal.
            pass
        time.sleep(min(.25, max(0, deadline - time.monotonic())))
    raise TimeoutError


def _remove(python, receipt, *, rollback=False):
    folder = service.home()
    phase, _ = _verify_files(folder, None if rollback else receipt)
    if _identity() != (python, receipt):
        raise PermissionError
    if phase in (None, RECEIPT):
        if not rules.verify():
            raise PermissionError
        # Reuses the exact task command, interpreter, arguments and directory check.
        service._task(python, folder, False)
        if not rollback:
            (folder / RECEIPT).rename(folder / STOPPED)
    _absent_task()
    if phase != CLEANING:
        _offline()
        if _identity() != (python, receipt):
            raise PermissionError
        machine_setup._rules(False)  # Transactionally remove only matching account filters.
        if not rollback:
            (folder / STOPPED).rename(folder / CLEANING)
    if rollback:
        service._clean(folder)
        return
    # Keep a resumable receipt until the last individually verified file is gone.
    phase, files = _verify_files(folder, receipt)
    if phase != CLEANING:
        raise PermissionError
    for name in files:
        (folder / name).unlink()
    (folder / CLEANING).unlink()
    folder.rmdir()


def _install(python, receipt):
    folder = service.home()
    if os.path.lexists(folder):
        raise FileExistsError
    _absent_task()
    # Wizard verifies the exit only after consent. Its provision() rolls back
    # the exclusive WFP transaction if staging/starting the listener fails.
    result = machine_setup._wizard(python)
    if result != 0:
        return result
    try:
        _verify_files(folder, None)
        if _identity() != (python, receipt) or not rules.verify():
            raise PermissionError
        marker = folder / RECEIPT
        stream = marker.open('xb')
        created = None
        try:
            with stream:
                created = os.fstat(stream.fileno())
                stream.write(receipt)
                stream.flush()
                os.fsync(stream.fileno())
            if _verify_files(folder, receipt)[0] != RECEIPT:
                raise PermissionError
        except BaseException:
            if created is not None and os.path.samestat(created, deploy._stat(marker)):
                marker.unlink()
            raise
    except BaseException:
        _remove(python, receipt, rollback=True)
        raise
    return 0


def main(command):
    if sys.platform != 'win32' or command not in (INSTALL, REMOVE):
        return 1
    try:
        try:
            python, receipt = _identity()
        except Exception:
            _dialog('error', '请使用已部署的工作台和管理员授权。需要已注销的本机标准账户 '
                    'HavenProtected，账户描述为 Claude Haven dedicated account。'
                    '请在 Windows 中另行建立专用账户，不要将日常账户改作专用账户。')
            return 1
        question = ('要启用专用保护吗？这会限制专用账户联网并注册开机守护。请先注销专用账户。'
                    '下一步将确认本机代理和出口。' if command == INSTALL else
                    '要撤销本工作台安装的专用保护吗？将停止专用守护并移除对应联网限制。'
                    '专用账户将可直接联网，账户和个人文件会保留。')
        if not _dialog('confirm', question):
            return 2
        if command == INSTALL:
            result = _install(python, receipt)
            if result == 0:
                _dialog('info', machine_setup._success_message())
            return result
        _remove(python, receipt)
        return 0
    except Exception:
        _dialog('error', '操作未完成。请核对工作台版本、专用账户、任务和保护记录。'
                '若撤销中断，请保留原安装文件并重试。未确认保护前请勿启动专用客户端。')
        return 1
