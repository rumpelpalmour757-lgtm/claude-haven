"""Local reviews and an explicitly opt-in protection window."""

from pathlib import Path
import platform
from queue import Empty, SimpleQueue
import sys
from threading import Thread

import account_batch
import audit_account_export
import client_review
import config_snapshot
import exit_policy
import risk_model
import routing_review


def account_steps(windows):
    python = "py -3" if windows else "python3"
    text = [
        "双账户验收  /  本窗口只显示步骤，不会联网",
        "",
        "在工具包目录打开普通终端。在两个账户各自运行对应命令，切换用户时保留本轮复测码。",
        "测试会请求连接 example.com，对方可能看到来源 IP。每次都等你确认，两个账户的复测码不能混用。",
        "先暂停敏感业务，保留可在本机使用的恢复办法。不要在远程桌面上断网。",
    ]
    for title, stage in (("启用前，各自记录基线", "before"),
                         ("限制期间，主账户应正常，工作账户应被拒绝", "during"),
                         ("仍有限制时，重启、唤醒或换网后复测", "recheck"),
                         ("撤回后，两个账户都应恢复", "after")):
        text.extend(("", title))
        for role, label in (("main", "主账户"), ("work", "工作账户")):
            text.append(f"{label}    {python} -B account_review.py --role {role} --stage {stage}")
    text.extend(("", "复测码 24 小时有效。受限阶段仅适用于预期工作账户完全离线的演练。",
                 "超时不能证明断网成功。主账户的日常应用或 VPN 出现异常，先撤回原工具的变更。"))
    return "\n".join(text)


def _audit_export_text(paths):
    return audit_account_export.format_text_report(audit_account_export.audit_export_paths(paths))


def _assessment(paths, country, rules, logs, rule=None):
    summary, hits = risk_model.inspect_routes(rules, logs)
    report = risk_model.evaluate_risk(
        env_report=risk_model.environment_report.build_report(platform.system()),
        export_report=audit_account_export.audit_export_paths(paths) if paths else None,
        expected_country=country,
        routing_summary=summary, vaccess_summary=hits,
    )
    mismatch = report["featureRow"]["hostTimezoneMismatch"]
    comparison = {True: "超出该地区的常见范围", False: "在该地区的常见范围内", None: "证据不足，待核实"}
    rule = rule or exit_policy.RULES[0]
    return "\n".join((
        f"手动保护目标  ·  {rule.zone}    开机服务固定台北", exit_policy.check_zone(rule)["message"],
        "时差与参考地区对照  ·  " + comparison[mismatch],
        "参考地区只用于离线对照，不改变系统时区，也不能确认当前 IP 的所在地。", "",
        risk_model.format_text_report(report),
    ))


def _routing_text(rules, logs):
    summary, hits = risk_model.inspect_routes(rules, logs)
    if summary.get("profile") == "claude-only":
        lines = ["Claude 手机专用规则  ·  与随包 Android 清单相同",
                 "其他目标直连。日志只核对清单内的域名和网段，不能据此判断其他流量。"]
    else:
        lines = [
            "统一出口核对  ·  离线查看规则和历史命中", "",
            "生态规则置顶及阻断顺序  ·  " + ("通过" if summary["valid"] else "存在缺口"),
            "末条全端口代理兜底  ·  " + ("有" if summary["hasExplicitProxyFallback"] else "未确认"),
        ]
    if hits:
        lines.append(f"相关记录 {hits['claudeMatchedConnections']} 条，代理 {hits['proxyHits']}，"
                     f"直连 {hits['directHits']}，阻断 {hits['blockHits']}，其他 {hits['otherHits']}。")
        if hits["directHits"]:
            lines.append("发现直连记录。请暂停使用并核对当前启用的配置、命中顺序和出站标签。")
        elif not hits["proxyHits"] or hits["otherHits"]:
            lines.append("记录不足或存在未知出口，无法确认所有相关连接都走代理。")
    else:
        lines.append("未选择日志，实际流量待核实。")
    lines.extend(("", "配置和日志无法证明公网 IP 一致。「单出口保护」只能核对本机代理的测试出口。"))
    return "\n".join(lines)


def _run(out, task, *args):
    try:
        value = task(*args)
    except Exception:
        # Even library exception text can contain a selected file name or a raw value.
        if task is routing_review.review_files:
            value = "对比未完成。请选择本工具支持的两份本地规则 JSON 数组，每份不超过 16 MiB。"
        elif task is _audit_export_text:
            value = "导出包自查未完成。请选择官方 Claude 账号导出的本地 .zip 或 .json 文件（拒绝符号链接）。"
        elif task in (_assessment, _routing_text):
            value = "核对未完成。请确认所选本地文件可读、格式正确、不是链接，并检查地区代码。"
        else:
            value = "检查未完成。请核实本机读取权限。"
    out.put(value)


class ReviewWindow:
    def __init__(self, parent):
        import tkinter as tk
        from tkinter import ttk
        from tkinter.scrolledtext import ScrolledText

        self.window = w = tk.Toplevel(parent)
        w.title("Claude 账号、分流与恢复验收")
        w.transient(parent)
        paper, ink, teal = "#f2f5f7", "#172f3c", "#086457"
        area = tk.Frame(w, padx=15, pady=14, bg=paper)
        area.pack(fill="both", expand=True)
        region = tk.Frame(area, bg="#dff1eb", padx=10, pady=9)
        region.pack(fill="x", pady=(0, 8))
        tk.Label(region, text="出口地区", fg=teal, bg=region["bg"], font="TkHeadingFont").pack(side="left")
        self.region = ttk.Combobox(region, state="readonly", width=14,
                                   values=[r.label for r in exit_policy.RULES])
        self.region.current(0)
        self.region.pack(side="left", padx=8, fill="x", expand=True)
        self.region.bind("<<ComboboxSelected>>", lambda _event: self.check_region())
        self.actions = []

        def action(row, label, command, primary=False):
            btn = tk.Button(row, text=label, command=command, takefocus=True, cursor="hand2",
                            bg=teal if primary else "#e1ebf0", fg="white" if primary else ink,
                            activebackground="#084e46" if primary else "#d2e3ea",
                            activeforeground="white" if primary else ink,
                            font="TkDefaultFont", relief="flat", borderwidth=0, padx=8, pady=5)
            self.actions.append(btn)
            return btn

        def row():
            frame = tk.Frame(area, bg=paper)
            frame.pack(fill="x", pady=(0, 5))
            return frame

        account, tools = row(), row()
        for group, label, command in (
            (tools, "客户端检查", lambda: self.start(client_review.review)),
            (tools, "规则对比", self.compare),
            (tools, "双账户验收", lambda: self.set_text(account_steps(sys.platform == "win32"))),
            (tools, "断网急救", lambda: self.set_text(config_snapshot.first_aid_text())),
            (account, "账号导出复盘", self.audit_export),
            (account, "逐包审计与评分", self.batch),
            (account, "账号风险评估", self.assess),
            (tools, "统一出口核对", self.inspect_routes),
            (account, "浏览器隐私…", self.privacy),
            (account, "手机分流…", self.mobile),
        ):
            action(group, label, command)
        # Size both rows from the widest label. Wrap at high scaling so
        # the rightmost control is never pushed off a small display.
        room = w.winfo_screenwidth() - 44
        cell = max(button.winfo_reqwidth() for button in self.actions) + 6
        columns = 5 if cell * 5 + 30 <= room else 3
        for group in (account, tools):
            for index, button in enumerate(group.winfo_children()):
                group.columnconfigure(index % columns, weight=1, uniform="command")
                button.grid(row=index // columns, column=index % columns, sticky="ew", padx=2, pady=1)
        action(region, "核对时区与语言", self.check_region).pack(side="left", padx=3)
        action(region, "单出口保护…", self.guard, True).pack(side="left", padx=3)
        available = w.winfo_screenheight() - 80
        w.minsize(min(room, max(570, columns * cell + 30)), min(available, 415))
        w.geometry(f"{min(room, max(790, columns * cell + 30))}x{min(available, 584 + (5-columns)*45)}")

        footer = tk.Frame(area, bg=paper)
        footer.pack(side="bottom", fill="x", pady=(10, 0))
        ttk.Button(footer, text="关闭", command=self.close).pack(side="right")
        tk.Label(footer, text="仅在本机显示结果。联网与更改时区需另行确认。", bg=paper,
                 fg="#486274").pack(side="left")
        self.body = ScrolledText(area, wrap="char", padx=16, pady=15, width=48, height=7,
                                 relief="flat", bg="white", fg=ink, font="TkDefaultFont", spacing3=6)
        self.body.pack(fill="both", expand=True, pady=(6, 0))
        self.body.tag_configure("title", foreground=teal, font="TkHeadingFont", spacing3=9)
        self.set_text("先选出口地区，再核对时区和语言\n"
                      "地区由你指定，不查询 IP 属地。单出口保护只覆盖明确接入的客户端。\n"
                      "手机分流只代理清单内的 Claude 目标，其他目标直连。安卓可扫码，iPhone 可另存配置。\n"
                      "浏览器隐私页会在你点「开始检查」后显示该浏览器的时区、语言和指纹接口。\n\n"
                      "选哪种账号检查\n"
                      "逐包审计与评分  ·  多份独立导出，每个文件单独算。\n"
                      "账号导出复盘  ·  合看一个账号同一次导出的分卷。\n"
                      "账号风险评估  ·  对照一个账号的导出、本机设置、规则与访问日志。\n\n"
                      "遇到断流\n"
                      "先用统一出口核对查看历史直连记录。Windows 上可用 Start-Record.cmd 只记录掉线。\n"
                      "按网卡阻断可能让主账户一起离线。需要保留主账户网络时，请勿叠加网卡断网规则。")
        self.out = SimpleQueue()
        self.pending = None
        w.protocol("WM_DELETE_WINDOW", self.close)
        w.bind("<Escape>", lambda event: self.close())
        w.grab_set()

    def set_text(self, text):
        self.body.configure(state="normal")
        self.body.delete("1.0", "end")
        self.body.insert("1.0", text)
        for i, line in enumerate(text.splitlines(), 1):
            if i == 1 or line in ("选哪种账号检查", "遇到断流"):
                self.body.tag_add("title", f"{i}.0", f"{i}.end")
        self.body.configure(state="disabled")
        self.body.yview_moveto(0)

    def compare(self):
        from tkinter import filedialog
        files = []
        for title in ("先选旧规则 JSON", "再选新规则 JSON"):
            path = filedialog.askopenfilename(parent=self.window, title=title, filetypes=[("JSON", "*.json")])
            if not path:
                self.set_text("已取消，没有对比或修改文件。")
                return
            files.append(path)
        self.start(routing_review.review_files, *files)

    def _exports(self, title):
        from tkinter import filedialog
        return filedialog.askopenfilenames(
            parent=self.window, title=title,
            filetypes=[("Export ZIP/JSON", "*.zip *.json"), ("ZIP", "*.zip"), ("JSON", "*.json")],
        )

    def batch(self):
        paths = self._exports("逐包审计与评分 · 每个 ZIP 或 JSON 单独计算")
        if paths:
            self.start(account_batch.review_exports, [Path(p) for p in paths])

    def _confirm_merge(self, paths):
        from tkinter import messagebox
        return len(paths) < 2 or messagebox.askyesno(
            "合并这些记录？", "只有同一账号同一次导出的分卷才适合合看。不同账号会互相影响，"
            "请改用「逐包审计与评分」。确认是同一份导出的分卷吗？", parent=self.window, default="no")

    def audit_export(self):
        paths = self._exports("只选同一账号同一次导出的文件 · 多选将合并记录")
        if not paths or not self._confirm_merge(paths):
            self.set_text("已取消，未读取任何导出包文件。")
            return
        self.start(_audit_export_text, list(paths))

    def _select_logs(self):
        from tkinter import filedialog
        return filedialog.askopenfilenames(
            parent=self.window, title="可选 Xray 访问日志，取消跳过",
            filetypes=[("Xray", "*.txt *.log"), ("All", "*")])

    def inspect_routes(self):
        from tkinter import filedialog
        path = filedialog.askopenfilename(parent=self.window, title="选择 v2rayN 或 v2rayNG 规则数组",
                                          filetypes=[("JSON", "*.json")])
        if path:
            self.start(_routing_text, path, self._select_logs())

    def assess(self):
        from tkinter import filedialog, messagebox, simpledialog
        if not messagebox.askyesno(
                "开始本地评估？", "将运行本机离线体检。接下来可依次选择账号导出、规则和日志，"
                "文件选择框点取消可跳过该项。不会联网或保存结果。继续？", parent=self.window, default="no"):
            return
        country = simpledialog.askstring(
            "参考地区", "填两位地区代码，或留空参考导出记录。只用于对照，不改变系统时区。",
            initialvalue=self.selected_rule().country if self.region.current() else "", parent=self.window)
        if country is None:
            return
        if country.strip() and not audit_account_export.country_code(country):
            self.set_text("请填写两位英文字母的地区代码，或留空。")
            return
        paths = self._exports("可选同一账号的导出分卷 · 多选将合并，取消跳过")
        if not self._confirm_merge(paths):
            self.set_text("已取消合并，未读取导出包。")
            return
        rules = filedialog.askopenfilename(parent=self.window, title="可选规则数组，取消跳过",
                                           filetypes=[("JSON", "*.json")])
        self.start(_assessment, paths, country.strip() or None, rules, self._select_logs(), self.selected_rule())

    def privacy(self):
        import webbrowser
        page = Path(__file__).resolve().parent / "docs" / "browser_privacy.html"
        try:
            if page.is_file() and not page.is_symlink() and webbrowser.open(page.as_uri()):
                return
        except (OSError, webbrowser.Error):
            pass
        self.set_text("未能打开随包页面。请在浏览器里打开 docs/browser_privacy.html。")

    def mobile(self):
        import mobile_window
        mobile_window.show(self.window)

    def selected_rule(self):
        index = self.region.current()
        if index < 0:
            raise ValueError("未选出口地区。")
        return exit_policy.RULES[index]

    def check_region(self):
        self.start(exit_policy.review, self.selected_rule())

    def guard(self):
        from guard_window import GuardWindow
        rule = self.selected_rule()
        if rule == exit_policy.RULES[0]:
            GuardWindow(self.window)
        else:
            GuardWindow(self.window, rule)

    def start(self, task, *args):
        self.region.configure(state="disabled")
        for button in self.actions:
            button.configure(state="disabled")
        self.set_text("正在本机检查…")
        try:
            Thread(target=_run, args=(self.out, task, *args), daemon=True).start()
        except RuntimeError:
            self.out.put("未能启动检查，请稍后重试。")
        self.poll()

    def poll(self):
        self.pending = None
        try:
            self.set_text(self.out.get_nowait())
        except Empty:
            self.pending = self.window.after(100, self.poll)
            return
        for button in self.actions:
            button.configure(state="normal")
        self.region.configure(state="readonly")

    def close(self):
        if self.pending is not None:
            self.window.after_cancel(self.pending)
        self.window.destroy()
