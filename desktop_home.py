"""Windows home for ordinary users. Only explicit choices start a wizard or recording."""
from collections import deque
from queue import Empty, SimpleQueue
from threading import Event, Thread
from time import monotonic
import tkinter as tk
from tkinter import filedialog, font, messagebox, ttk
from tkinter.scrolledtext import ScrolledText

import desktop_check
import machine_inventory
import machine_network
import machine_watch
from config_snapshot import SnapshotError
from environment_report import KIT_VERSION


class Recording:
    """Keep only the most recent display update, including while the window sleeps."""

    def __init__(self):
        self.stop = Event()
        self.updates = deque([(monotonic(), "等待首轮读数…")], maxlen=1)
        self.worker = Thread(target=self.run, daemon=False)
        self.worker.start()

    def update(self, text):
        self.updates.append((monotonic(), text))

    def run(self):
        try:
            machine_inventory.observe(self.stop, self.update)
        except Exception:
            self.stop.set()
            self.update("观察中止，未能生成摘要。")


def _read_summary(messages):
    try:
        text = machine_network.summary()
    except Exception:
        text = None
    messages.put(text or "暂时读不到环境状态。请检查读取权限，稍后刷新。")


class Home:
    def __init__(self, root, *, refresh=True):
        self.root = root
        self.recording = self.report = self.advanced = None
        self.unsaved = False
        self.messages = SimpleQueue()
        self.busy = False
        root.title(f"Claude Haven  ·  整机环境  ·  v{KIT_VERSION}")
        root.protocol("WM_DELETE_WINDOW", self.close)
        root.configure(bg="#f2f5f7")
        root.minsize(690, 540)
        root.geometry(f"{min(880, root.winfo_screenwidth()-44)}x{min(720, root.winfo_screenheight()-88)}")
        root.columnconfigure(0, weight=1)
        root.rowconfigure(1, weight=1)
        family = "Microsoft YaHei UI" if "Microsoft YaHei UI" in font.families(root) else "TkDefaultFont"
        normal = (family, 10)
        bold = (family, 11, "bold")
        style = ttk.Style(root)
        if "clam" in style.theme_names():
            style.theme_use("clam")
        style.configure("Home.TButton", font=normal, padding=(10, 6), background="#e8eef3", foreground="#20374a")
        style.configure("Setup.Home.TButton", font=bold, background="#116558", foreground="white")
        style.map("Setup.Home.TButton", background=[("disabled", "#dce5e6"), ("active", "#0e5349")],
                  foreground=[("disabled", "#526168"), ("!disabled", "white")])

        def label(frame, text, *, color="#1c334a", face=normal):
            return tk.Label(frame, text=text, bg=frame["bg"], fg=color, font=face, anchor="w", justify="left")

        def action(frame, title, command, *, primary=False):
            return ttk.Button(frame, text=title, command=command,
                              style="Setup.Home.TButton" if primary else "Home.TButton")

        top = tk.Frame(root, bg="#172e41", padx=22, pady=14)
        top.grid(row=0, column=0, sticky="ew")
        label(top, "Claude Haven", color="white", face=(family, 16, "bold")).pack(side="left")
        label(top, f"Windows   /   v{KIT_VERSION}", color="#c1d7e2").pack(side="right")

        body = tk.Frame(root, bg="white", padx=18, pady=12)
        body.grid(row=1, column=0, sticky="nsew", padx=18, pady=(16, 0))
        body.columnconfigure(0, weight=1)
        body.rowconfigure(2, weight=1)
        header = tk.Frame(body, bg="white")
        header.grid(row=0, column=0, sticky="ew")
        label(header, "整机网络环境", face=(family, 14, "bold")).pack(side="left")
        self.refresh_button = action(header, "刷新状态", self.refresh)
        self.refresh_button.pack(side="right")
        self.watch = label(body, "等待读取开机监测状态", color="#305b73")
        self.watch.grid(row=1, column=0, sticky="ew", pady=(6, 9))
        self.summary = ScrolledText(body, height=7, width=1, wrap="word", font=normal, padx=12, pady=8,
                                    background="#f2f6fa", foreground="#193249", relief="flat",
                                    state="disabled", spacing3=4)
        self.summary.grid(row=2, column=0, sticky="nsew")
        bar = tk.Frame(body, bg="white")
        bar.grid(row=3, column=0, sticky="ew", pady=(12, 5))
        self.setup = action(bar, "配置整机环境…", lambda: self.launch("--network-install"), primary=True)
        self.setup.pack(side="left")
        action(bar, "撤销整机配置…", lambda: self.launch("--network-undo")).pack(side="left", padx=10)
        action(bar, "专用账户说明", self.protection).pack(side="right")
        self.note = label(body, "配置会影响整台电脑的网络，向导确认后才会应用。", color="#425b70")
        self.note.grid(row=4, column=0, sticky="ew", pady=(2, 0))

        local = tk.Frame(root, bg="white", padx=18, pady=12)
        local.grid(row=2, column=0, sticky="ew", padx=18, pady=(12, 0))
        controls = tk.Frame(local, bg="white")
        controls.pack(fill="x")
        label(controls, "v2rayN 断流观察", face=bold).pack(side="left")
        self.save = action(controls, "查看摘要…", self.preview)
        self.save.configure(state="disabled")
        self.save.pack(side="right")
        self.toggle = action(controls, "开始观察 72 小时", self.observe)
        self.toggle.pack(side="right", padx=8)
        self.progress = label(local, "只读本机计数，不主动联网，不自动恢复。关闭窗口会结束观察。", color="#435a6e")
        self.progress.pack(fill="x", pady=(6, 0))
        self.progress.bind("<Configure>", lambda event: self.progress.configure(wraplength=max(250, event.width-8)))

        footer = tk.Frame(root, bg=root["bg"])
        footer.grid(row=3, column=0, sticky="ew", padx=18, pady=12)
        label(footer, "状态来自本机。实际访问情况需另行核实。", color="#455a71").pack(side="left")
        action(footer, "高级工具与出口检查…", self.tools).pack(side="right")
        if refresh:
            self.refresh()
            self.update_watch()

    def update_watch(self):
        latest = machine_watch.latest()
        text = "未读到近期后台记录，请确认已安装开机监测。"
        if latest is not None:
            route, zone = latest
            text = f"开机监测有更新   ·   {machine_watch.NETWORK[route]}   ·   {machine_watch.ZONE[zone]}"
        self.watch.configure(text=text)
        self.root.after(4000, self.update_watch)

    def show_summary(self, text):
        self.summary.configure(state="normal")
        self.summary.delete("1.0", "end")
        self.summary.insert("1.0", text)
        self.summary.configure(state="disabled")

    def refresh(self):
        if self.busy:
            return
        self.busy = True
        self.refresh_button.configure(state="disabled")
        self.show_summary("正在识别已有组件和网络设置…")
        try:
            Thread(target=_read_summary, args=(self.messages,), daemon=True).start()
        except RuntimeError:
            self.messages.put("无法开始读取，请稍后刷新。")
        self.poll()

    def poll(self):
        try:
            self.show_summary(self.messages.get_nowait())
        except Empty:
            self.root.after(150, self.poll)
        else:
            self.busy = False
            self.refresh_button.configure(state="normal")

    def launch(self, command):
        try:
            started = machine_network.launch(command)
        except Exception:
            started = False
        if started:
            self.note.configure(text="向导已打开。请在向导完成后刷新状态，核对实际结果。")
        else:
            self.note.configure(text="未打开向导。请从开始菜单运行已安装的程序，并确认管理员授权。")

    def protection(self):
        messagebox.showinfo("Claude 专用账户",
                            "需要单独启用。请在原安装包中打开「专用保护.exe」，按提示核对本机代理、固定出口和台北时区。"
                            "设置后切换到专用账户，打开 Claude Haven 查看实时放行状态。", parent=self.root)

    def tools(self):
        if self.advanced is None or not self.advanced.root.winfo_exists():
            self.advanced = desktop_check.DesktopCheck(tk.Toplevel(self.root))
        self.advanced.root.deiconify()
        self.advanced.root.lift()

    def observe(self):
        if self.recording:
            self.recording.stop.set()
            self.toggle.configure(text="结束中…", state="disabled")
            return
        if self.unsaved and not messagebox.askyesno("开始新观察？", "新观察会替换上一次的内存摘要。继续吗？",
                                                    default="no", parent=self.root):
            return
        try:
            self.recording = Recording()
        except RuntimeError:
            self.progress.configure(text="无法启动本机观察，请稍后重试。")
            return
        self.report = None
        self.unsaved = False
        self.save.configure(state="disabled")
        self.toggle.configure(text="结束观察")
        self.sample()

    def sample(self):
        record = self.recording
        if record.worker.is_alive():
            when, text = record.updates[-1]
            if monotonic() - when > 6:
                text = "近期读数不足，等待下轮采样。"
            self.progress.configure(text="\n".join(text.splitlines()[:2]))
            self.root.after(500, self.sample)
            return
        self.recording = None
        _, text = record.updates[-1]
        if "\n" in text:
            self.report = text
            self.unsaved = True
            self.save.configure(state="normal")
        self.toggle.configure(text="开始观察 72 小时", state="normal")
        lines = text.splitlines()
        status = lines[0]
        if len(lines) > 2:
            status += "   ·   " + ("有效数据不足" if "有效数据不足" in text else "请查看摘要核对")
            status += "\n" + lines[2]
        self.progress.configure(text=status)

    def preview(self):
        window = tk.Toplevel(self.root)
        window.title("断流观察摘要  ·  台北时间")
        window.transient(self.root)
        window.geometry(f"{min(800, window.winfo_screenwidth()-44)}x{min(580, window.winfo_screenheight()-88)}")
        footer = ttk.Frame(window, padding=10)
        footer.pack(side="bottom", fill="x")
        ttk.Button(footer, text="关闭", command=window.destroy).pack(side="right")
        ttk.Button(footer, text="导出为文本…", command=lambda: self.export(window)).pack(side="right", padx=8)
        text = ScrolledText(window, wrap="word", font="TkDefaultFont", padx=14, pady=12, spacing3=4)
        text.pack(fill="both", expand=True)
        text.insert("1.0", self.report)
        text.configure(state="disabled")
        window.grab_set()

    def export(self, parent):
        target = filedialog.asksaveasfilename(parent=parent, title="新建脱敏摘要，包含台北时间",
                                              initialfile="Haven-TUN.txt", defaultextension=".txt",
                                              filetypes=[("文本", "*.txt")], confirmoverwrite=False)
        if target and self.report:
            try:
                desktop_check.save_exported_routing(target, self.report, ".txt")
            except (OSError, SnapshotError, ValueError):
                messagebox.showerror("未保存", "请选择可写目录，使用未被占用的新文件名。", parent=parent)
            else:
                self.unsaved = False
                messagebox.showinfo("已保存", "观察摘要已导出，包含采样时间。分享前请检查。", parent=parent)

    def close(self):
        if self.recording:
            if not messagebox.askyesno("结束断流观察？", "退出将结束观察并丢弃内存记录。要保留摘要，请先结束观察并导出。",
                                       default="no", parent=self.root):
                return
            if self.recording:
                self.recording.stop.set()
        elif self.unsaved and not messagebox.askyesno("退出 Claude Haven？", "观察摘要尚未导出。确定丢弃吗？",
                                                     default="no", parent=self.root):
            return
        if self.advanced is not None and self.advanced.root.winfo_exists():
            self.advanced.close()
        self.root.destroy()


def main():
    root = tk.Tk()
    Home(root)
    root.mainloop()
    return 0
