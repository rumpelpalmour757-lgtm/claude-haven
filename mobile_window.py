"""View verified mobile presets locally. No node, credentials or automatic imports."""

from pathlib import Path

from config_snapshot import SnapshotError
from mobile import validate_claude_only as presets


def save(parent, *, android):
    from tkinter import filedialog, messagebox
    from desktop_check import save_exported_routing

    name = presets.ANDROID if android else presets.IOS
    extension = Path(name).suffix
    target = filedialog.asksaveasfilename(
        parent=parent, title="另存 Claude 专用规则，请保留原配置", initialfile=name,
        defaultextension=extension, filetypes=[("v2rayNG" if android else "Shadowrocket", "*" + extension)])
    if not target:
        return
    data = presets.android_rules() if android else presets.ios_profile()
    try:
        save_exported_routing(target, data.decode("ascii"), extension)
    except (OSError, RuntimeError, ValueError, SnapshotError):
        messagebox.showerror("未保存", "请选择一个新文件名，已有文件不会被覆盖。", parent=parent)
        return
    messagebox.showinfo("已保存", "请先备份手机原规则，再导入并重连。仍需手动选择固定线路。", parent=parent)


def show(parent):
    import tkinter as tk
    from tkinter import messagebox, ttk

    try:
        image = tk.PhotoImage(master=parent, data=presets.verified_qr())
        image = image.subsample(4 if min(parent.winfo_screenheight(), parent.winfo_screenwidth()) < 700 else 2)
    except (ValueError, OSError, tk.TclError):
        messagebox.showerror("文件核对失败", "未能验证手机规则和二维码，请完整解压同一版本。", parent=parent)
        return
    w = tk.Toplevel(parent)
    w.title("Claude 手机分流")
    w.transient(parent)
    frame = ttk.Frame(w, padding=12)
    frame.pack(fill="both", expand=True)
    qr = ttk.Label(frame, image=image)
    qr.image = image
    qr.pack(side="left", padx=(0, 10))
    side = ttk.Frame(frame)
    side.pack(side="left", fill="both", expand=True)

    def note(text, **options):
        ttk.Label(side, text=text, wraplength=292, justify="left", **options).pack(fill="x", pady=5)

    def close():
        w.destroy()
        parent.grab_set()

    note("只代理清单内的 Claude 目标", font="TkHeadingFont")
    note("其他目标直连，包括第三方登录和支付。按目标分流，不区分应用。请先备份旧规则。", foreground="#884411")
    note("Android 在 v2rayNG 的路由设置里扫码，或复制 JSON 导入。iPhone 在 Shadowrocket 导入配置，路由选「配置」。")
    note("手动选一条固定线路并重连。不要选自动切换组。规则不含节点，也无法锁定公网 IP。")
    for title, android in (("另存 Android 规则…", True), ("另存 iPhone 配置…", False)):
        ttk.Button(side, text=title, command=lambda choice=android: save(w, android=choice)).pack(fill="x", pady=3)
    ttk.Button(side, text="关闭", command=close).pack(anchor="e", pady=(6, 0))
    w.protocol("WM_DELETE_WINDOW", close)
    w.bind("<Escape>", lambda _event: close())
    w.grab_set()
