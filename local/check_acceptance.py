"""Offline packaging check for ACCEPTANCE.html. Uses only Python's standard library."""

import base64
import hashlib
from html.parser import HTMLParser
from pathlib import Path
import re


KEYS = """
origin platform_ready roles identity rescue kit before
owner_apps owner_vpn work_apps tcp4 tcp6 udp quic dns existing
local proxy service permissions switch sleep restart change unavailable
normal owner_after work_after interrupted missing deleted after_restart evidence
""".split()

ALLOWED = set("""
html head meta title style body main header div span h1 h2 b p label input strong
button output noscript section template script select option
""".split())


def check(ok, detail):
    if not ok:
        raise ValueError(detail)


class SheetParser(HTMLParser):
    def __init__(self):
        super().__init__()
        self.parents = []
        self.ids = set()
        self.keys = []
        self.radios = []
        self.sources = []
        self.policies = []
        self.styles = []
        self.parts = []
        self.pages = 0
        self.cells = []
        self.values = []

    def handle_starttag(self, tag, attrs):
        check(tag in ALLOWED, f"Unexpected tag {tag}")
        a = dict(attrs)
        check(len(a) == len(attrs), "Duplicate attributes")
        for name in a:
            check(not name.startswith("on") and name not in {
                "style", "href", "src", "srcset", "action", "formaction",
                "ping", "background", "poster", "data", "manifest",
            }, f"Unexpected attribute {name}")
        if "id" in a:
            check(a["id"] not in self.ids, "Duplicate ID")
            self.ids.add(a["id"])
        if tag == "meta" and "http-equiv" in a:
            check(a["http-equiv"] == "Content-Security-Policy", "Unexpected meta directive")
            self.policies.append(a["content"])
        if tag in {"style", "script"}:
            check(not attrs and self.policies, "Expected inline block following CSP")
        if tag == "select":
            check(a.get("autocomplete") == "off" and "disabled" in a and "multiple" not in a
                  and a.get("aria-label"), "Control must require explicit choice")
            self.cells.append(a.get("id"))
            self.values.append([])
        if tag == "option":
            check(self.parents[-1] == "select" and "selected" not in a,
                  "Unexpected pre-selected phase")
            self.values[-1].append(a.get("value"))
        if tag == "input":
            check(a.get("type") == "radio" and a.get("autocomplete") == "off"
                  and "checked" not in a, "Only unfilled radio choices allowed")
            self.radios.append((a.get("name"), a.get("value")))
        if tag == "section" and a.get("class") == "page":
            self.pages += 1
        if a.get("class") == "row":
            self.keys.append(a["data-check"])
        if tag not in {"input", "meta"}:
            self.parents.append(tag)

    def handle_endtag(self, tag):
        check(self.parents and self.parents.pop() == tag, f"Mismatched end tag {tag}")

    def handle_data(self, data):
        tag = self.parents[-1] if self.parents else ""
        if tag == "script":
            self.sources.append(data)
        elif tag == "style":
            self.styles.append(data)
        else:
            self.parts.append(data)


def verify(text):
    sheet = SheetParser()
    sheet.feed(text)
    sheet.close()
    check(not sheet.parents and sheet.pages == 4 and sheet.keys == KEYS,
          "Unexpected or incomplete checklist")
    check(sheet.cells == [a + "-" + b for a in ("before", "during", "after")
                          for b in ("main", "work")], "Three stages of two roles required")
    check(all(v == ["none", "paired", "unknown", "issue"] for v in sheet.values),
          "Unsupported cross-check verdict")
    check(sheet.radios == [("platform", "win"), ("platform", "mac"),
                           ("kind", "trial"), ("kind", "live"),
                           (None, "pass"), (None, "issue"),
                           (None, "unknown"), (None, "todo")], "Radio choices differ")
    check({"total", "pass", "issue", "unknown", "todo", "choices",
           "reset", "print", "hint", "verdict"} <= sheet.ids, "Missing form control")
    check(len(sheet.sources) == len(sheet.styles) == 1, "Expected one script and one style")
    script = sheet.sources[0]
    digest = base64.b64encode(hashlib.sha256(script.encode("utf-8")).digest()).decode("ascii")
    policy = ("default-src 'none'; style-src 'unsafe-inline'; "
              f"script-src 'sha256-{digest}'; base-uri 'none'; form-action 'none'")
    check(sheet.policies == [policy], "Unexpected CSP or script digest")
    check(not re.search(r"@import|url\s*\(|image-set\s*\(", sheet.styles[0], re.I),
          "No external CSS resources allowed")
    check(all(s in sheet.styles[0] for s in ["@media print", "@page", "break-before:page",
                                             "input:checked+span", "max-width:550px"]),
          "Missing print or mobile rules")
    check(not re.search(r"fetch|XMLHttpRequest|WebSocket|EventSource|sendBeacon|\bstorage\b"
                        r"|localStorage|sessionStorage|indexedDB|cookie|document\.write"
                        r"|innerHTML|\beval\b|https?://|location\.|serviceWorker|\bimport\b",
                        script, re.I), "Unexpected data API")
    check(all(s in script for s in ["'pagehide', resetSheet", "'pageshow', resetSheet",
                                    "field.disabled = !active", "window.print()",
                                    "counts[field.value]++", "late(now, started, 30)", "late(now, stage, 10)",
                                    "late(now, pair, 5)", "field.value === 'pass'", "!live || expired || issue",
                                    "'beforeprint', update", "later.value = 'none'", "performance.now()"]), "Missing handling")
    copy = "".join(sheet.parts)
    for key in ["没有真机证据就不能交付", "v0.5.0", "native-check/evidence.py", "配对格式 P3", "同一批次", "记录来源", "演练", "真机记录", "v0.7.0", "16 项", "主账户 VPN",
                "TCP", "UDP", "QUIC", "DNS", "IPv4", "IPv6", "已有会话", "本地通信",
                "系统服务代发", "账户删除", "授权", "签名与公证", "重启", "休眠",
                "独立复核", "不能证明所有网络流量都被隔离"]:
        check(key in copy, f"Missing coverage: {key}")


if __name__ == "__main__":
    verify(Path(__file__).with_name("ACCEPTANCE.html").read_text(encoding="utf-8"))
    print(f"PASS: offline checklist, {len(KEYS)} items, 4 sections, 2 roles x 3 stages, CSP and print rules")
