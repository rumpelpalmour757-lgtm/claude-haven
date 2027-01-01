"""Non-elevated, dedicated-account launcher for the three supported clients."""
import argparse
import os
import socket
import sys
import threading
import time
from queue import Empty, SimpleQueue

import haven_guard
import haven_session
from haven_session import platform_filter


class StartError(Exception):
    pass


def contact(key, port=haven_guard.DEFAULT_PORT):
    nonce = os.urandom(32).hex().encode("ascii")
    with socket.create_connection((haven_guard.LOOPBACK, port), timeout=2) as peer:
        peer.sendall(haven_session.request(key, nonce))
        deadline = time.monotonic() + 2
        response = bytearray()
        while len(response) < 128:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                return False
            peer.settimeout(remaining)
            chunk = peer.recv(128 - len(response))
            if not chunk:
                break
            response.extend(chunk)
        return haven_session.ready(key, nonce, response)


def renew():
    try:
        if platform_filter().check() is not True:
            return False
        from haven_service import home
        with (home() / "launch.key").open("rb") as f:
            return contact(f.read(33))
    except Exception:
        return False


def launch(kind):
    from protected_apps import launch as app_launch
    return app_launch(kind)


def start_app(kind):
    if not renew():
        raise StartError
    return launch(kind)


def dedicated_login():
    # This routes the old desktop shortcut only. Authorization always uses
    # the native account check, live rules and signed service response.
    try:
        if sys.platform == "win32":
            import ctypes
            name = ctypes.create_unicode_buffer(512)
            size = ctypes.c_uint32(len(name))
            if not ctypes.WinDLL("advapi32").GetUserNameW(name, ctypes.byref(size)):
                return False
            return name.value.casefold() == "havenprotected"
        if sys.platform == "darwin":
            import pwd
            return pwd.getpwuid(os.getuid()).pw_name == "havenprotected"
    except (KeyError, OSError):
        pass
    return False


def main():
    from config_snapshot import tolerate_unencodable_output
    tolerate_unencodable_output()
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("kind", choices=("browser", "cli", "desktop"), nargs="?")
    args = parser.parse_args()
    try:
        if platform_filter().check() is not True:
            raise StartError
    except Exception:
        print("未确认专用标准账户及隔离规则。请先完成安装并切换到专用账户。未启动应用。")
        return 1
    print("正在自动核对专用账户、固定台北和出口。保护窗口需要保持打开。")
    stopped = threading.Event()
    messages = SimpleQueue()

    def heartbeat():
        last = None
        while not stopped.is_set():
            ok = renew()
            if ok != last:
                messages.put(ok)
                last = ok
            stopped.wait(5 if ok else 1)

    worker = threading.Thread(target=heartbeat, daemon=True)
    worker.start()
    try:
        if args.kind:
            return run_client(args.kind, messages)
        return window(messages)
    except KeyboardInterrupt:
        return 130
    except Exception:
        print("无法启动保护窗口或客户端，请检查安装和专用账户。")
        return 1
    finally:
        stopped.set()
        worker.join(2)


def run_client(kind, messages):
    deadline = time.monotonic() + 35
    while time.monotonic() < deadline:
        try:
            if messages.get(timeout=1):
                break
        except Empty:
            pass
    else:
        print("保护核对未通过，请检查后台服务、台北时区和代理。未启动应用。")
        return 1
    process = start_app(kind)
    return process.wait()


def window(messages):
    import tkinter as tk
    from tkinter import ttk

    root = tk.Tk()
    root.title("Claude Haven · 专用账户")
    box = ttk.Frame(root, padding=22)
    box.pack(fill="both", expand=True)
    ttk.Label(box, text="专用环境  ·  Asia/Taipei", font=("TkDefaultFont", 15)).pack(anchor="w")
    state = tk.StringVar(value="正在核对隔离规则、台北时区和出口…")
    ttk.Label(box, textvariable=state, wraplength=430).pack(anchor="w", pady=14)
    row = ttk.Frame(box)
    row.pack(anchor="w")
    note = tk.StringVar(value="请保留本窗口。关闭后，专用连接将随保护到期而中断。")
    ttk.Label(box, textvariable=note, wraplength=430).pack(anchor="w", pady=(14, 0))
    children = []

    def run(kind):
        try:
            children.append(start_app(kind))
            note.set("已发出启动请求，请保留本窗口。")
        except StartError:
            note.set("保护复核失败，已取消启动。")
        except Exception:
            note.set("请检查专用账户里的客户端安装，关闭已有实例后再试。")

    buttons = []
    for name, kind in (("Claude 桌面", "desktop"), ("Claude Code", "cli"), ("专用 Chrome", "browser")):
        button = ttk.Button(row, text=name, command=lambda k=kind: run(k), state="disabled")
        button.pack(side="left", padx=3)
        buttons.append(button)

    def update():
        try:
            while True:
                ok = messages.get_nowait()
                state.set("隔离、台北和出口核对已通过。" if ok else
                          "保护尚未就绪，正在重试。请检查后台服务、台北时区和上游代理。")
                for button in buttons:
                    button.configure(state="normal" if ok else "disabled")
        except Empty:
            pass
        children[:] = [p for p in children if p.poll() is None]
        root.after(300, update)

    update()
    root.mainloop()
    return 0


if __name__ == "__main__":
    sys.exit(main())
