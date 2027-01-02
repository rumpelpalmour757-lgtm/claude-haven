"""Desktop controller. Tk owns the UI; workers only send redacted status messages."""

import asyncio
import json
from queue import Empty, SimpleQueue
from threading import Event, Thread

import exit_policy
import haven_guard
import taipei_time
from config_snapshot import SnapshotError


def _worker(out, action, guard, stop):
    try:
        if action == "serve":
            asyncio.run(haven_guard.run(guard, stop))
        elif action == "probe":
            ok = asyncio.run(guard.refresh())
            out.put((f"{guard.zone_label}时区和本次测试出口符合预期。" if ok else guard.status) + "单次核对结束，保护入口未启动。")
        elif action == "region":
            out.put(exit_policy.check_zone(guard)["message"])
        elif action in ("check", "apply"):
            result = taipei_time.apply() if action == "apply" else taipei_time.check()
            out.put(result["message"])
    except OSError:
        out.put("保护入口未启动，请检查本机端口是否被占用。")
    except Exception:
        out.put("未能完成检查，保护入口未运行。")
    finally:
        out.put(None)


class GuardWindow:
    def __init__(self, parent, rule=None):
        import tkinter as tk
        from tkinter import ttk

        self.parent = parent
        self.rule = exit_policy.RULES[0] if rule is None else rule
        if not isinstance(self.rule, exit_policy.Rule) or self.rule not in exit_policy.RULES:
            raise ValueError("未知地区。")
        self.window = w = tk.Toplevel(parent)
        w.title(self.rule.city + "时区与断线保护")
        w.transient(parent)
        w.resizable(True, False)
        box = ttk.Frame(w, padding=18)
        box.pack(fill="both", expand=True)
        box.columnconfigure(1, weight=1)

        def note(row, text, **kwargs):
            ttk.Label(box, text=text, wraplength=490, justify="left", **kwargs).grid(
                row=row, column=0, columnspan=2, sticky="ew", pady=5)

        self.controls = []

        def buttons(row, pairs):
            bar = ttk.Frame(box)
            bar.grid(row=row, column=0, columnspan=2, sticky="ew", pady=6)
            for text, command in pairs:
                button = ttk.Button(bar, text=text, command=command)
                button.pack(side="left", padx=2, fill="x", expand=True)
                self.controls.append(button)
            return bar

        note(0, f"Claude 单出口  ·  {self.rule.label}    {self.rule.zone}", font="TkHeadingFont")
        note(1, "地区由你指定，不联网定位。开机服务仍固定台北。请使用单一固定线路，关闭自动切换和负载均衡。")
        checks = [("检查时区", self.check)]
        if self.rule == exit_policy.RULES[0]:
            checks.append(("对齐台北时区…", self.apply))
        buttons(2, checks)
        ttk.Separator(box).grid(row=3, column=0, columnspan=2, sticky="ew", pady=8)
        note(4, "本机保护入口  ·  http://127.0.0.1:" + str(haven_guard.DEFAULT_PORT), font="TkHeadingFont")
        note(5, "只保护明确使用此端口的应用。请先设置可信的本机 HTTP 上游，关闭应用自身的直连回退。"
                "出口或时区核验失败时断开已有连接，复查通过后允许重新连接。")
        self.port = tk.StringVar(w)
        self.address = tk.StringVar(w)
        for row, (label, field, mask) in enumerate((
                ("上游 HTTP 端口", self.port, ""), ("预期公网 IPv4", self.address, "*")), 6):
            ttk.Label(box, text=label).grid(row=row, column=0, sticky="w", padx=(0, 12), pady=4)
            entry = ttk.Entry(box, textvariable=field, show=mask)
            entry.grid(row=row, column=1, sticky="ew")
            self.controls.append(entry)
        bar = buttons(8, [("核对一次…", lambda: self.network("probe", self.rule)),
                          ("启动保护…", lambda: self.network("serve", self.rule))])
        self.stop_button = ttk.Button(bar, text="停止保护", state="disabled", command=self.stop)
        self.stop_button.pack(side="left", padx=2, fill="x", expand=True)
        self.status = tk.StringVar(w)
        note(9, "", textvariable=self.status, foreground="#184f77")
        self.controls.append(ttk.Button(box, text="另存专用上游规则（v2rayN）…", command=self.save_rules))
        self.controls[-1].grid(row=10, column=0, sticky="w", pady=(6, 0))
        ttk.Button(box, text="关闭", command=self.close).grid(row=10, column=1, sticky="e", pady=(6, 0))
        self.out = SimpleQueue()
        self.shutdown = Event()
        self.action = None
        self.closing = False
        w.protocol("WM_DELETE_WINDOW", self.close)
        w.bind("<Escape>", lambda _event: self.close())
        w.bind("<Destroy>", lambda event: self.shutdown.set() if event.widget == w else None)
        w.grab_set()
        self.check()

    def check(self):
        self.start("region", self.rule)

    def apply(self):
        from tkinter import messagebox
        if messagebox.askyesno(
                "应用到整台电脑？", "仅设置台北时区。Windows 还会关闭自动设置时区。需要系统权限，"
                "可能有部分设置未完成。不会修改系统时间或时间同步。是否继续？",
                parent=self.window, default="no"):
            self.start("apply")

    def network(self, action, rule=None):
        from tkinter import messagebox
        try:
            options = dict(proxy_port=int(self.port.get().strip()), expected_ip=self.address.get().strip(),
                           notify=self.out.put if action == "serve" else None)
            guard = haven_guard.Guard(**options) if rule is None else exit_policy.RegionalGuard(rule, **options)
        except ValueError:
            self.status.set("请填有效的上游端口和公网 IPv4，两个端口不能相同。")
            return
        mode = ("通过后每 30 秒复查，阻断后每 5 秒重试。保持此窗口打开，关闭会中断受保护的连接。"
                if action == "serve" else "仅检查一次，不会开启保护入口。")
        if messagebox.askyesno(
                "允许通过本机代理核对出口？",
                "会通过指定代理请求 api.ipify.org，对方能看到请求的出口 IP。预期 IP 只在本地比较。"
                "核对结果只代表这次测试连接。\n\n" + mode, parent=self.window, default="no"):
            self.start(action, guard)

    def save_rules(self):
        from tkinter import filedialog, messagebox
        from desktop_check import save_exported_routing
        filename = filedialog.asksaveasfilename(
            parent=self.window, title="仅供独立上游配置使用，不要覆盖日常分流", defaultextension=".json",
            initialfile="routing-haven-guard.json", filetypes=[("JSON", "*.json")])
        if filename:
            try:
                content = json.dumps(haven_guard.guard_rules(), indent=2, ensure_ascii=False) + "\n"
                save_exported_routing(filename, content, ".json")
            except (OSError, RuntimeError, ValueError, SnapshotError):
                messagebox.showerror("未保存", "请选择新的本地 JSON 文件名。", parent=self.window)
            else:
                self.status.set("已保存专用规则。未导入，未修改现有代理。")

    def start(self, action, guard=None):
        if self.action is not None:
            return
        self.shutdown.clear()
        self.action = action
        for item in self.controls:
            item.configure(state="disabled")
        if action == "serve":
            self.stop_button.configure(state="normal")
        self.status.set("正在核验…" if action != "apply" else "正在设置并复查台北时区…")
        try:
            Thread(target=_worker, args=(self.out, action, guard, self.shutdown), daemon=True).start()
        except RuntimeError:
            self.out.put("无法启动本次任务。")
            self.out.put(None)
        self.poll()

    def poll(self):
        while True:
            try:
                text = self.out.get_nowait()
            except Empty:
                self.window.after(100, self.poll)
                return
            if text is None:
                self.action = None
                self.stop_button.configure(state="disabled")
                for item in self.controls:
                    item.configure(state="normal")
                if self.closing:
                    self.close()
                return
            self.status.set(text)

    def stop(self):
        self.stop_button.configure(state="disabled")
        self.shutdown.set()
        self.status.set("正在停止保护入口…")

    def close(self):
        from tkinter import messagebox
        if self.action is not None:
            if self.action == "serve" and not self.closing:
                if not messagebox.askyesno("停止保护？", "关闭会停止保护入口并断开现有连接。继续？",
                                           parent=self.window, default="no"):
                    return
                self.stop()
            self.closing = True
            return
        self.address.set("")
        self.window.destroy()
        self.parent.grab_set()
