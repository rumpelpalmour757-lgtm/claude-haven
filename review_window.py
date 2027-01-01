"""Local reviews and an explicitly opt-in protection window."""

from pathlib import Path
import platform
from queue import Empty, SimpleQueue
import sys
from threading import Thread

import audit_account_export
import client_review
import config_snapshot
import risk_model
import routing_review
import taipei_time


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


def _assessment(paths, country, rules, logs):
    report = risk_model.evaluate_risk(
        env_report=risk_model.environment_report.build_report(platform.system()),
        export_report=audit_account_export.audit_export_paths(paths) if paths else None,
        expected_country=country,
        routing_summary=risk_model.inspect_routing_file(Path(rules)) if rules else None,
        vaccess_summary=risk_model.inspect_vaccess_logs(logs) if logs else None,
    )
    mismatch = report["featureRow"]["hostTimezoneMismatch"]
    comparison = {True: "超出该地区的常见范围", False: "在该地区的常见范围内", None: "证据不足，待核实"}
    return "\n".join((
        "固定目标  ·  Asia/Taipei（UTC+8）", taipei_time.check()["message"],
        "时差与参考地区对照  ·  " + comparison[mismatch],
        "参考地区只用于离线对照，不改变系统时区，也不能确认当前 IP 的所在地。", "",
        risk_model.format_text_report(report),
    ))


def _routing_text(rules, logs):
    summary = risk_model.inspect_routing_file(Path(rules))
    lines = [
        "统一出口核对  ·  离线查看规则和历史命中", "",
        "生态规则置顶及阻断顺序  ·  " + ("通过" if summary["valid"] else "存在缺口"),
        "末条全端口代理兜底  ·  " + ("有" if summary["hasExplicitProxyFallback"] else "未确认"),
    ]
    if logs:
        hits = risk_model.inspect_vaccess_logs(logs)
        lines.append(f"相关记录 {hits['claudeMatchedConnections']} 条，代理 {hits['proxyHits']}，"
                     f"直连 {hits['directHits']}，阻断 {hits['blockHits']}，其他 {hits['otherHits']}。")
        if hits["directHits"]:
            lines.append("发现直连记录。请暂停使用并核对当前启用的配置、命中顺序和出站标签。")
        elif not hits["proxyHits"] or hits["otherHits"]:
            lines.append("记录不足或存在未知出口，无法确认所有相关连接都走代理。")
    else:
        lines.append("未选择日志，实际流量待核实。")
    lines.extend(("", "配置和日志无法证明公网 IP 一致。可在「台北时区与断线保护」中单独核对代理出口。"))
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
        w.title("网络恢复与验收")
        w.transient(parent)
        w.minsize(540, 350)
        w.geometry(f"{min(780, w.winfo_screenwidth()-44)}x{min(555, w.winfo_screenheight()-85)}")
        area = ttk.Frame(w, padding=14)
        area.pack(fill="both", expand=True)
        bar = ttk.Frame(area)
        bar.pack(fill="x")
        self.actions = []
        for label, command in (
            ("客户端检查", lambda: self.start(client_review.review)),
            ("规则对比", self.compare),
            ("双账户验收", lambda: self.set_text(account_steps(sys.platform == "win32"))),
            ("断网急救", lambda: self.set_text(config_snapshot.first_aid_text())),
            ("账号导出复盘", self.audit_export),
        ):
            btn = ttk.Button(bar, text=label, command=command)
            btn.pack(side="left", expand=True, fill="x", padx=2)
            self.actions.append(btn)
        extra = ttk.Frame(area)
        extra.pack(fill="x", pady=(7, 0))
        for label, command in (("账号风险评估", self.assess), ("统一出口核对", self.inspect_routes),
                               ("台北时区与断线保护…", self.guard)):
            btn = ttk.Button(extra, text=label, command=command)
            btn.pack(side="left", expand=True, fill="x", padx=2)
            self.actions.append(btn)
        self.body = ScrolledText(area, wrap="char", padx=14, pady=14, width=50, height=10,
                                 relief="flat", bg="#fffefb", fg="#1b2b3d", font="TkDefaultFont",
                                 spacing3=5)
        self.body.pack(fill="both", expand=True, pady=12)
        ttk.Label(area, text="评估仅在本机显示。联网核对和设置时区都需另行确认。").pack(side="left")
        ttk.Button(area, text="关闭", command=self.close).pack(side="right")
        self.set_text("先检查，再变更\n\n客户端检查  ·  查看运行中的程序和 DNS 冲突线索。\n"
                      "规则对比  ·  先选旧规则，再选新规则。只比较本地 JSON，不会导入。\n"
                      "双账户验收  ·  查看两个账户的终端命令。\n"
                      "断网急救  ·  查看 v2rayN 快照的离线恢复步骤。\n"
                      "账号导出复盘  ·  离线核查跨日记录与短时多端切换。\n"
                      "账号风险评估  ·  对照本机环境、导出包、规则和日志，列出缺失证据。\n"
                      "统一出口核对  ·  查看规则优先级和历史直连记录。\n"
                      "台北时区与断线保护  ·  检查系统时区，按需启动本机保护入口。\n\n"
                      "Windows 网页卡住时，在解压目录双击 Start-Recovery.cmd。只记录掉线请用 Start-Record.cmd。\n\n"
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

    def audit_export(self):
        from tkinter import filedialog
        paths = filedialog.askopenfilenames(
            parent=self.window,
            title="选择 Claude 账号导出的 .zip 或 .json 文件（可多选，仅本地离线只读）",
            filetypes=[("Export ZIP/JSON", "*.zip *.json"), ("ZIP", "*.zip"), ("JSON", "*.json")],
        )
        if not paths:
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
            "参考地区", "填两位地区代码，或留空参考导出记录。只用于对照，不影响台北时区。",
            parent=self.window)
        if country is None:
            return
        if country.strip() and not audit_account_export.country_code(country):
            self.set_text("请填写两位英文字母的地区代码，或留空。")
            return
        paths = filedialog.askopenfilenames(parent=self.window, title="可选账号导出，取消跳过",
                                            filetypes=[("Export ZIP/JSON", "*.zip *.json")])
        rules = filedialog.askopenfilename(parent=self.window, title="可选规则数组，取消跳过",
                                           filetypes=[("JSON", "*.json")])
        self.start(_assessment, paths, country.strip() or None, rules, self._select_logs())

    def guard(self):
        from guard_window import GuardWindow
        GuardWindow(self.window)

    def start(self, task, *args):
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

    def close(self):
        if self.pending is not None:
            self.window.after_cancel(self.pending)
        self.window.destroy()
