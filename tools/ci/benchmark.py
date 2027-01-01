"""Repeatable benchmark of the kit's hot paths: throughput, P50/P99 latency, peak memory, code size.

    python tools/ci/benchmark.py --save now.json             # measure this checkout (about 5 minutes)
    python tools/ci/benchmark.py --against ../old            # old and new in turns, then compare
    python tools/ci/benchmark.py --compare before.json after.json

Keep the machine idle. To claim a speed-up use --against: on a shared or cloud machine the same code
can differ by a factor of two between two separate runs, and measuring in turns cancels most of that.
"--against ." compares the code with itself and shows what is left. --only NAME runs some
cases, --smoke checks that every case still works without producing usable numbers, and --pwsh names
the PowerShell to use (its cases are left out, and listed as such, when there is none).

Rules that keep the numbers honest:
- Input is generated from fixed seeds. Every result is checked against facts counted by the
  generator, outside the timer. A case that gives a wrong answer has no numbers.
- Every case also feeds broken input that the code must refuse or notice ("reject").
- Latency rotates over three inputs and P99 counts every sample. Throughput runs a large input once
  per new process, so a cached answer does not help, and takes the fastest run: other load on the
  machine only ever makes a run slower.
- A digest of each result is saved. --compare reports results that changed, and refuses files that
  were made by different versions of this script or on different machines.
- Windows cmdlets are mocked and waiting is skipped: the PowerShell cases measure the kit's own
  work, not what Windows takes. No network, no root, nothing outside a temporary folder.
"""

import argparse
import ast
import contextlib
import copy
from datetime import datetime, timedelta, timezone
import hashlib
import io
import ipaddress
import json
import os
from pathlib import Path
import platform
import queue
import random
import re
import shutil
import statistics
import subprocess
import sys
import tempfile
import threading
import time
import tokenize
import tracemalloc
import zipfile

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve()
SEEDS = (11, 12, 13)
LARGE_SEED = 99
ROUNDS = 3
MIB = 1024 * 1024


class Wrong(Exception):
    """The measured code gave a wrong answer."""


def same(got, want, what):
    if got != want:
        raise Wrong(f"{what}: got {str(got)[:200]!r}, want {str(want)[:200]!r}")


def refuses(call, what, errors=Exception):
    try:
        with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            result = call()
    except errors:
        return
    except SystemExit as stop:
        if stop.code not in (0, None):
            return
        result = 0
    if isinstance(result, int) and not isinstance(result, bool) and result != 0:
        return  # A command line that reported failure.
    raise Wrong(f"{what} was accepted")


def sha(data):
    return hashlib.sha256(data).hexdigest()


def digest(value):
    return sha(json.dumps(value, sort_keys=True, ensure_ascii=True, default=str).encode())[:16]


def tree(folder):
    return {p.relative_to(folder).as_posix(): sha(p.read_bytes()) for p in sorted(folder.rglob("*")) if p.is_file()}


def quiet(call, *args, **kwargs):
    with contextlib.redirect_stdout(io.StringIO()) as out:
        return call(*args, **kwargs), out.getvalue()


class Case:
    """make() writes the input and returns (units, facts); run() is timed; check() returns a digest."""

    unit = "次"
    small = large = 1

    def __init__(self, root):
        self.root = root

    def setup(self, facts):
        """Load what the code is given ready-made. Not timed."""

    def clean(self):
        """Remove what run() wrote. Not timed."""

    def reject(self, facts):
        raise NotImplementedError


# ---- account data -------------------------------------------------------------------------------

class Backup(Case):
    name, title, unit = "backup", "备份 Claude 本地数据", "MiB"
    small, large = 40, 2000

    def make(self, n, rng):
        config = self.root / "cfg"
        size = 0
        for i in range(n):
            path = config / "projects" / f"p{i // 25}" / f"s{i:05}.jsonl"
            path.parent.mkdir(parents=True, exist_ok=True)
            data = rng.randbytes(64).hex().encode() * (1250 if i % 20 == 0 else 32)  # 160 KB or 4 KB
            path.write_bytes(data)
            size += len(data)
        settings = {"permissions": {"allow": [f"Bash(tool{i} run:*)" for i in range(200)]}}
        (config / "settings.json").write_text(json.dumps(settings), encoding="utf-8")
        (config / ".credentials.json").write_text("{}", encoding="utf-8")
        for name in ("out", "back"):
            (self.root / name).mkdir()
        files = tree(config)
        del files[".credentials.json"]
        return size / MIB, {"hashes": sorted(files.values()), "files": files}

    def setup(self, facts):
        import claude_local_data
        self.code = claude_local_data

    def run(self):
        return self.code.backup(self.root / "cfg", None, self.root / "out")

    def check(self, result, facts):
        entries = list((self.root / "out").iterdir())
        same(entries, [Path(result)], "backup folders")
        same(sorted(tree(Path(result) / "work").values()), facts["hashes"], "backed-up files")
        return digest(facts["hashes"])

    def clean(self):
        for name in ("out", "back"):
            for path in (self.root / name).iterdir():
                shutil.rmtree(path)

    def reject(self, facts):
        settings = self.root / "cfg" / "settings.json"
        good = settings.read_bytes()
        settings.write_text(json.dumps({"env": {"API_TOKEN": "abcd" + "1234efgh5678"}}), encoding="utf-8")
        refuses(self.run, "a settings file with a secret")
        settings.write_bytes(good)
        self.clean()


class Recover(Backup):
    name, title = "recover", "校验并恢复备份"

    def make(self, n, rng):
        import claude_local_data
        units, facts = super().make(n, rng)
        facts["snapshot"] = str(claude_local_data.backup(self.root / "cfg", None, self.root / "out"))
        return units, facts

    def setup(self, facts):
        super().setup(facts)
        self.snapshot = Path(facts["snapshot"])

    def run(self):
        return self.code.recover(self.snapshot, self.root / "back")

    def check(self, result, facts):
        made = list((self.root / "back").iterdir())
        same(len(made), 1, "recovery folders")
        got = tree(made[0])
        hashes = facts["hashes"]
        same(sorted(h for h in got.values() if h in set(hashes)), hashes, "recovered files")
        return digest(hashes)

    def clean(self):
        for path in (self.root / "back").iterdir():
            shutil.rmtree(path)

    def reject(self, facts):
        victim = max((self.snapshot / "work").rglob("*.jsonl"))
        good = victim.read_bytes()
        victim.write_bytes(good[:-1] + bytes([good[-1] ^ 1]))
        refuses(self.run, "a backup with one changed byte")
        victim.write_bytes(good)
        self.clean()


WORDS = ["".join(random.Random(i).choices("abcdefghijklmnopqrstuvwxyz", k=3 + i % 7)) for i in range(2000)]
START = datetime(2026, 1, 1, tzinfo=timezone.utc)


def login(rng, when):
    system, browser = rng.choice((("Windows", "Chrome"), ("Mac OS X", "Safari"), ("iOS", "Claude")))
    return {"timestamp": when.isoformat(), "ip_address": f"198.51.100.{rng.randrange(1, 250)}", "method": "google",
            "user_agent": {"browser_family": browser, "os_family": system}, "location_info": {"country": "US"}}


class Export(Case):
    name, title, unit = "export", "检查账户导出（对话）", "MiB"
    small, large = 1, 56  # MiB of JSON
    logins, dense = 300, False

    def write(self, name, members):
        size = 0
        with zipfile.ZipFile(self.root / "export" / name, "w", zipfile.ZIP_DEFLATED) as pack:
            for member, value in members.items():
                data = json.dumps(value, ensure_ascii=False).encode()
                size += len(data)
                pack.writestr(member, data)
        return size

    def make(self, n, rng):
        (self.root / "export").mkdir()
        (self.root / "export" / "manifest.json").write_text(json.dumps(
            {"created_at": "2026-12-31T18:00:00+00:00", "total_files": 3, "data_files": []}), encoding="utf-8")
        size = count = part = 0
        while size < n * MIB:
            rows, made, goal = [], 0, min(14 * MIB, n * MIB - size)
            while made < goal:
                text = " ".join(rng.choices(WORDS, k=170)) + ("中文对话内容。" * 40 if count % 5 == 0 else "")
                rows.append({"uuid": f"c{count}", "name": "sample", "created_at": "2026-11-01T15:00:00+00:00",
                             "chat_messages": [{"uuid": f"m{count}-{j}", "text": text, "sender": "human",
                                                "content": [{"type": "text", "text": text}],
                                                "created_at": "2026-11-01T15:00:00+00:00"} for j in range(12)]})
                made += 24 * len(text.encode()) + 2000
                count += 1
            size += self.write(f"conversations-{part:03}.zip", {"conversations.json": rows})
            part += 1
        gap = timedelta(seconds=.5) if self.dense else timedelta(minutes=5 if n > 1 else 47)
        logins = self.logins if n == self.small else self.logins_large
        events = [login(rng, START + gap * i) for i in range(logins)]
        self.write("light_metadata-000.zip", {"users.json": [{"verified_phone_number": "+15550100"}],
                                              "login_history.json": {"login_events": events}})
        self.write("reflections-000.zip", {"time_spent.json": {"reflections": [
            {"date": (START + timedelta(days=i)).date().isoformat(), "seconds": 1000 + i, "unfocused_seconds": 9}
            for i in range(300)]}})
        window = [e for e in events if datetime.fromisoformat(e["timestamp"]) - START <= timedelta(hours=1)]
        facts = {"conversations": count, "logins": logins, "burst": len(window)}
        return (logins if self.dense else size / MIB), facts

    logins_large = 2000

    def setup(self, facts):
        import audit_account_export
        self.code = audit_account_export

    def run(self):
        return self.code.audit_export_paths([self.root / "export"])

    def check(self, result, facts):
        same(result["accountBaseline"]["conversationsCount"], facts["conversations"], "conversations")
        same(result["loginSummary"]["eventCount"], facts["logins"], "logins")
        same(result["loginSummary"]["peakBurst"]["eventCount"], facts["burst"], "largest login burst")
        same(result["notChecked"], [], "parts that were not checked")
        if "chat_messages" in json.dumps(result):
            raise Wrong("conversation content in the report")
        return digest({k: v for k, v in result.items() if k != "generatedAt"})

    def reject(self, facts):
        part = self.root / "export" / "conversations-000.zip"
        good = part.read_bytes()
        with zipfile.ZipFile(part, "w") as pack:
            pack.writestr("conversations.json", '[{"uuid":"a","uuid":"b"}]')
        try:
            noticed = bool(self.run()["notChecked"])
        except Exception:  # noqa: BLE001 - refusing outright is fine too
            noticed = True
        part.write_bytes(good)
        if not noticed:
            raise Wrong("a duplicate JSON key was accepted")


class Logins(Export):
    name, title, unit = "logins", "检查账户导出（一小时内密集登录）", "条登录"
    small, large = .05, .06
    logins, logins_large, dense = 250, 1500, True


# ---- logs, watching and the report --------------------------------------------------------------

class AccessLog(Case):
    name, title, unit = "access_log", "扫描 Xray 访问日志", "MiB"
    small, large = 3000, 150_000
    CLAUDE = ("claude.ai", "api.anthropic.com", "160.79.104.10", "[2607:6bc0::1]", "A.Claude.AI.")

    def make(self, n, rng):
        counts, lines = {"proxy": 0, "direct": 0, "block": 0}, []
        for i in range(n):
            claude = rng.random() < .1
            host = rng.choice(self.CLAUDE) if claude else rng.choice(
                ("192.0.2.44", "[2001:db8::5]", "notclaude.ai.example.org", f"v{rng.randrange(400)}.example.com"))
            tag = rng.choices(("proxy", "direct", "block"), (80, 18, 2))[0]
            stamp = f"2026/12/22 05:{i // 60 % 60:02}:{i % 60:02}.123456"
            if i % 20 == 19:
                lines.append(f"{stamp} [Warning] app/dispatcher: default route for tcp:{host}:443")
                continue
            counts[tag] += claude
            lines.append(f"{stamp} from tcp:127.0.0.1:{50000 + i % 9000} accepted tcp:{host}:443 [tun -> {tag}]")
        data = ("\n".join(lines) + "\n").encode()
        (self.root / "access.log").write_bytes(data)
        return len(data) / MIB, {"lines": n, **counts}

    def setup(self, facts):
        import risk_model
        self.code = risk_model

    def run(self):
        return self.code.inspect_vaccess_logs([self.root / "access.log"])

    def check(self, result, facts):
        same([result[k] for k in ("filesRead", "linesScanned", "proxyHits", "directHits", "blockHits", "otherHits")],
             [1, facts["lines"], facts["proxy"], facts["direct"], facts["block"], 0], "log counts")
        return digest(result)

    def reject(self, facts):
        path = self.root / "access.log"
        good = path.read_bytes()
        path.write_bytes(good + b"2026/12/22 05:00:00 from tcp:127.0.0.1:5 accepted tcp:claude.ai:443 [tun -> direct]\n")
        same(self.run()["directHits"], facts["direct"] + 1, "direct connections after one more line")
        path.write_bytes(good)


def sample(adapters=8):
    cards = [{"kind": "tun", "id": 33241, "state": "Up", "target": True},
             {"kind": "physical", "id": 82341, "state": "Up", "target": False}]
    cards += [{"kind": "physical", "id": 100 + i, "state": "Disconnected", "target": False} for i in range(adapters - 2)]
    return {"apps": [{"name": "sing-box", "id": 882481}, {"name": "v2rayn", "id": 929292}],
            "sessionApps": [929292], "sessionCores": [882481], "ownedCores": [882481], "cards": cards,
            "routes": [{"id": 33241, "route": "lo4"}, {"id": 33241, "route": "hi4"}, {"id": 82341, "route": "v4"}],
            "proxy": "listening"}


class WatchTicks(Case):
    """What one reading costs the two v2rayN watchers: decode, decide, show, format."""

    name, title, unit = "watch_ticks", "v2rayN 监控，每次读数", "次读数"
    small, large = 50, 7200

    def make(self, n, rng):
        good, bad = sample(), sample()
        bad["cards"][0]["state"], bad["routes"] = "Disconnected", bad["routes"][2:]
        spot = rng.randrange(3, 44)
        rows = [bad if spot <= i % 50 < spot + 3 else good for i in range(n)]
        (self.root / "rows.jsonl").write_text("\n".join(map(json.dumps, rows)), encoding="utf-8")
        return n, {"ticks": n}

    def setup(self, facts):
        import v2rayn_recovery
        import v2rayn_watch
        self.recovery, self.watch = v2rayn_recovery, v2rayn_watch
        self.rows = (self.root / "rows.jsonl").read_text(encoding="utf-8").split("\n")

    def watched(self, rows):
        """capture() with a clock that moves one second per reading."""
        clock, inbox, out, stop = [0.0], queue.Queue(), io.StringIO(), threading.Event()
        for row in rows:
            inbox.put(("fast", row))
        take = inbox.get

        def get(timeout=None):
            clock[0] += 1
            return ("fast", None) if inbox.empty() else take(timeout=0)

        inbox.get = get
        real = self.watch.time
        self.watch.time = type("Clock", (), {"monotonic": staticmethod(lambda: clock[0])})
        try:
            self.watch.capture(out, inbox, threading.Event(), stop, duration=10 ** 9)
        finally:
            self.watch.time = real
        return out.getvalue(), stop.is_set()

    def run(self):
        policy, shown, actions, rows = self.recovery.RecoveryPolicy(929292), None, {}, []
        with contextlib.redirect_stdout(io.StringIO()) as out:
            for i, line in enumerate(self.rows):
                row = json.loads(line)
                rows.append(row)
                action = policy.observe(i * 4, row)
                actions[action] = actions.get(action, 0) + 1
                shown = self.recovery._show_status(policy, row, shown)
            log, stopped = self.watched(rows)
        return actions, policy.armed, out.getvalue(), log, stopped

    def check(self, result, facts):
        actions, armed, shown, log, stopped = result
        same((actions, stopped), ({"wait": facts["ticks"]}, True), "decisions for short faults")
        if "882481" in log or log.count("\n") < facts["ticks"] // 50 * 2 or "消失" not in shown + log and "断" not in shown + log:
            raise Wrong("the log hides a fault or shows a real process id")
        return digest([actions, armed, shown, log])

    def reject(self, facts):
        policy, gone = self.recovery.RecoveryPolicy(929292), sample()
        gone.update(sessionCores=[], ownedCores=[], apps=gone["apps"][1:])
        actions = [policy.observe(i * 4, sample() if i < 5 else gone) for i in range(15)]
        if "confirm" not in actions or actions[:7] != ["wait"] * 7:
            raise Wrong(f"a lasting fault led to {actions}")


class Report(Case):
    name, title, unit = "report", "生成体检报告（摘要、网页、分享页）", "份"
    small, large = 1, 200

    def make(self, n, rng):
        os.environ["HOME"] = os.environ["USERPROFILE"] = str(self.root)
        import environment_report
        for folder in (".claude", "project"):
            (self.root / folder).mkdir()
        data = environment_report.build_report("Linux", self.root / ".claude", self.root / "project")
        data["platform"] = "Windows"
        data["network"] = {"status": "collected", "data": {
            "Routing": {"ActiveStore": "observed", "Interfaces": "observed", "Candidates": [
                {"DestinationPrefix": p, "AddressFamily": f, "InterfaceState": "Connected"}
                for _ in range(rng.randint(3, 5)) for p, f in (("0.0.0.0/0", "IPv4"), ("::/0", "IPv6"))]},
            "Dns": {"AdapterResolvers": "observed", "SystemRegistrations": "observed", "Interfaces": [
                {"InterfaceIndex": i + 1, "AddressFamily": f, "ResolverCount": 1, "RegisteredDohCount": 1,
                 "AutoUpgradeCount": 1, "AutoUpgradeWithFallback": 0} for i in range(6) for f in ("IPv4", "IPv6")]},
            "Firewall": {"ActiveStore": "observed", "Profiles": [
                {"Profile": p, "Enabled": "True", "DefaultOutboundAction": "Block"}
                for p in ("Domain", "Private", "Public")]}, "FailClosedVerified": False}}
        data["networkMonitor"] = {"schema": 1, "end": "complete", "samples": [{"ipv4": "tls", "ipv6": "tls"}] * 100,
                                  "wifiSeen": 100, "wifiChanges": 0}
        data["liveNetwork"] = {"schema": 1, "baseline": {"ipv4": "tls", "ipv6": "tls"}}
        (self.root / "report.json").write_text(json.dumps(data), encoding="utf-8")
        return n, {"repeat": n}

    def setup(self, facts):
        import environment_report
        self.code, self.repeat = environment_report, facts["repeat"]
        self.data = json.loads((self.root / "report.json").read_text(encoding="utf-8"))

    def run(self):
        for _ in range(self.repeat):
            data = copy.deepcopy(self.data)
            data["summary"] = self.code.build_tri_state_summary(data)
            pages = self.code.render_html_report(data), self.code.render_share_html(data)
        return data["summary"], pages

    def check(self, result, facts):
        summary, (page, share) = result
        same(sum(summary["counts"].values()), summary["totalChecks"], "checks")
        same(all(word in page for word in ("</html>", "<table")) and "</html>" in share, True, "complete pages")
        same(min(summary["counts"]["pass"], summary["counts"]["unknown"]) > 0, True, "passes and unknowns")
        return digest([summary, len(page), len(share)])

    def reject(self, facts):
        before = self.code.build_tri_state_summary(self.data)["counts"]
        data = copy.deepcopy(self.data)
        for row in data["networkMonitor"]["samples"][40:60]:
            row["ipv4"] = "failed"
        for profile in data["network"]["data"]["Firewall"]["Profiles"]:
            profile["Enabled"] = "False"
        if self.code.build_tri_state_summary(data)["counts"]["pass"] >= before["pass"]:
            raise Wrong("lost connections and a disabled firewall changed nothing")


class StartUp(Report):
    name, title = "startup", "启动并生成报告（命令行）"
    small, large = 1, 5

    def setup(self, facts):
        super().setup(facts)
        self.html, self.share = self.root / "o.html", self.root / "s.html"

    def command(self, source):
        return subprocess.run([sys.executable, "-B", str(REPO / "environment_report.py"), "--from-json", str(source),
                               "--html-out", str(self.html), "--share-out", str(self.share)], capture_output=True)

    def run(self):
        for _ in range(self.repeat):
            self.clean()
            result = self.command(self.root / "report.json")
        return result

    def check(self, result, facts):
        same(result.returncode, 0, "exit code " + result.stderr.decode(errors="replace")[-200:])
        same(all(p.read_bytes().rstrip().endswith(b"</html>") for p in (self.html, self.share)), True, "complete pages")
        return digest([self.html.stat().st_size, self.share.stat().st_size])

    def clean(self):
        for path in (self.html, self.share):
            path.unlink(missing_ok=True)

    def reject(self, facts):
        bad = self.root / "bad.json"
        bad.write_text('{"platform":"Windows","platform":"Linux"}', encoding="utf-8")
        refuses(lambda: self.command(bad).returncode, "a report with a duplicate field")
        self.clean()


# ---- routing, snapshots and the privacy scan ----------------------------------------------------

def payload(values):
    return ("payload:\n" + "".join(f"  - '{value}'\n" for value in values)).encode()


def lists(n, rng):
    letters = "abcdefghijklmnopqrstuvwxyz0123456789"
    domains = [("+." if i % 50 else "") + "".join(rng.choices(letters, k=rng.randint(4, 12))) + f"{i:x}."
               + rng.choice(("com", "cn", "com.cn", "net")) for i in range(n)]
    four, six = int(ipaddress.ip_address("36.0.0.0")), int(ipaddress.ip_address("2408::"))
    networks = [f"{ipaddress.ip_address(four + i * 512)}/24" for i in range(n // 26)]
    networks += [f"{ipaddress.ip_address(six + (i << 96))}/32" for i in range(n // 83)]
    return domains, networks


class Refresh(Case):
    name, title, unit = "refresh_lists", "把上游名单编译成规则", "条规则"
    small, large = 2500, 108_653  # large: the real list on 2027-01-01

    def make(self, n, rng):
        domains, networks = lists(n, rng)
        (self.root / "direct.txt").write_bytes(payload(domains))
        (self.root / "cncidr.txt").write_bytes(payload(networks))
        plain = sum(not d.startswith("+.") for d in domains)
        return n + len(networks), {"domains": n, "networks": len(networks), "full": plain}

    def setup(self, facts):
        import refresh_allowlists
        self.code, self.out = refresh_allowlists, self.root / "out"

    def run(self):
        return quiet(self.code.main, ["--generic", "--from-directory", str(self.root),
                                      "--output-directory", str(self.out)])[0]

    def check(self, result, facts):
        same(result, 0, "exit code")
        made = list(self.out.glob("routing-*.json"))
        same(len(made), 1, "rule files")
        rules = json.loads(made[0].read_text(encoding="utf-8"))
        same([r["outboundTag"] for r in rules], ["direct", "direct", "proxy", "direct", "direct", "proxy"], "rule order")
        same((len(rules[3]["domain"]), sum(d.startswith("full:") for d in rules[3]["domain"]), len(rules[4]["ip"])),
             (facts["domains"], facts["full"], facts["networks"]), "entries")
        return digest([[{k: v for k, v in r.items() if k != "id"}] for r in rules])

    def clean(self):
        shutil.rmtree(self.out, ignore_errors=True)

    def reject(self, facts):
        for name, lines in (("direct.txt", ("192.0.2.1", "-bad.example", "a b.example")),
                            ("cncidr.txt", ("192.0.0.0/8", "36.0.0.1/24"))):
            path = self.root / name
            good = path.read_bytes()
            for line in lines:
                path.write_bytes(good + f"  - '{line}'\n".encode())
                refuses(self.run, f"{line} in {name}")
                self.clean()
            path.write_bytes(good)


class Review(Case):
    name, title, unit = "review_rules", "比较两份规则", "条规则"
    small, large = 2500, 108_653

    def make(self, n, rng):
        domains, networks = lists(n, rng)
        old = [("domain:" + d[2:]) if d.startswith("+.") else "full:" + d for d in domains]
        kept = [d for d in old if rng.random() > .01]
        new = kept + [f"domain:new{i}.cn" for i in range(n // 100)]
        for name, entries in (("a.json", old), ("b.json", new)):
            rules = [{"outboundTag": "proxy", "domain": ["domain:claude.ai"], "enabled": True},
                     {"outboundTag": "direct", "domain": entries, "enabled": True},
                     {"outboundTag": "direct", "ip": networks, "enabled": True},
                     {"outboundTag": "proxy", "port": "0-65535", "enabled": True}]
            (self.root / name).write_text(json.dumps(rules, indent=2), encoding="utf-8")
        return 2 * (n + len(networks)), {"added": n // 100, "removed": n - len(kept)}

    def setup(self, facts):
        import routing_review
        self.code = routing_review

    def run(self):
        return self.code.review_files(self.root / "a.json", self.root / "b.json")

    def check(self, result, facts):
        for word, count in (("新增", facts["added"]), ("移除", facts["removed"])):
            if not re.search(rf"{word}\s*{count}\b", result):
                raise Wrong(f"{word} {count} is not in the review: {result[:300]}")
        return digest(result)

    def reject(self, facts):
        path = self.root / "b.json"
        good = path.read_text(encoding="utf-8")
        for bad in ("domain:-bad.cn", "domain:a b.cn"):
            path.write_text(good.replace("domain:new0.cn", bad), encoding="utf-8")
            refuses(self.run, bad)
        path.write_text(good, encoding="utf-8")


class PrivacyScan(Case):
    name, title, unit = "privacy_scan", "自动同步的隐私扫描", "MiB"
    small, large = 1, 40  # files of about 70 KB

    def make(self, n, rng):
        user, count, size = "zhang" + "wei", 0, 0
        planted = ("代理vl" + "ess://" + "abcdefgh12345678", "\\nss" + "://" + "YWVzLTI1Ni1nY206cGFzcw",
                   "ht" + "tp://name:" + "s3cretpw@host.example.net", "C:\\Us" + f"ers\\{user}\\x", f"/ho" + f"me/{user}/x",
                   "someone.zw@" + "corp-mail.cn")
        for i in range(n):
            lines = []
            for j in range(900):
                words = " ".join(rng.choices(WORDS, k=9))
                lines.append(rng.choice((words, f"    value = call({words!r})", "说明文字：" + words,
                                         "see https://example.com/" + words.replace(" ", "/"),
                                         "wss://example.com/path logo@2x.png me@example.com")))
            for spot, text in zip(rng.sample(range(900), len(planted)), planted):
                lines[spot] += " " + text
                count += 1
            data = "\n".join(lines).encode()
            (self.root / f"f{i}.txt").write_bytes(data)
            size += len(data)
        return size / MIB, {"planted": count, "files": n}

    def setup(self, facts):
        sys.path.insert(0, str(REPO / "tools"))
        import auto_update
        self.code = auto_update
        self.chunks = [p.read_bytes() for p in sorted(self.root.glob("f*.txt"))]
        self.patterns = [("proxy share link", auto_update.PROXY_LINK)]
        self.patterns += auto_update.identity_patterns(["zhang" + "wei"], ["someone.zw@" + "corp-mail.cn"], True)

    def run(self):
        return [self.code.scan_text(self.code.decode_for_scan(data), self.patterns) for data in self.chunks]

    def check(self, result, facts):
        rows = [sorted(map(str, r.items() if isinstance(r, dict) else r)) for r in result]
        same(len(rows), facts["files"], "files scanned")
        for row in rows:
            for word in ("proxy share link", "URL with embedded credentials", "user home path", "e-mail address"):
                if not any(word in item for item in row):
                    raise Wrong(f"{word} was not found: {row}")
        return digest(rows)

    def reject(self, facts):
        clean = "wss://example.com/path logo@2x.png me@example.com https://example.com/a:b@c"
        same(len(self.code.scan_text(clean, self.patterns)), 0, "findings in harmless text")


class Snapshot(Case):
    name, title, unit = "snapshot", "v2rayN 配置备份、校验、预览还原", "MiB"
    small, large = 10, 320

    def make(self, n, rng):
        source = self.root / "src"
        (source / "sub").mkdir(parents=True)
        (self.root / "out").mkdir()
        (source / "guiNConfig.json").write_text("{}", encoding="utf-8")
        (source / "guiNDB.db").write_bytes(rng.randbytes(n * 25_000))
        for i in range(n):
            (source / "sub" / f"f{i}.json").write_bytes(rng.randbytes(2000))
        return n * 27_000 / MIB, {"hashes": sorted(tree(source).values())}

    def setup(self, facts):
        import config_snapshot
        self.code = config_snapshot

    def run(self):
        made = self.code.create_snapshot(self.root / "src", self.root / "out")
        self.code.verify_snapshot(made)
        quiet(self.code.restore_snapshot, made, self.root / "src")
        return made

    def check(self, result, facts):
        same([p.name for p in (self.root / "out").iterdir()], [Path(result).name], "snapshot folders")
        found = tree(Path(result)).values()
        same([h for h in facts["hashes"] if h not in found], [], "files missing from the snapshot")
        return digest(facts["hashes"])

    def clean(self):
        for path in (self.root / "out").iterdir():
            shutil.rmtree(path)

    def reject(self, facts):
        made = Path(self.code.create_snapshot(self.root / "src", self.root / "out"))
        victim = next(made.rglob("guiNDB.db"))
        data = victim.read_bytes()
        victim.write_bytes(data[:-1] + bytes([data[-1] ^ 1]))
        refuses(lambda: self.code.verify_snapshot(made), "a snapshot with one changed byte")
        self.clean()


PYTHON_CASES = (Backup, Recover, Export, Logins, AccessLog, WatchTicks, Report, StartUp, Refresh, Review,
                PrivacyScan, Snapshot)


# ---- PowerShell ---------------------------------------------------------------------------------

PS_RESULT = r"""
function Write-BenchResult($Times, $Facts) {
    [Console]::Error.WriteLine('BENCH ' + (ConvertTo-Json -Compress -Depth 4 @{
        times = @($Times); facts = $Facts; peak = [Diagnostics.Process]::GetCurrentProcess().PeakWorkingSet64 }))
}
"""
WINDOWS_CHECK = "[Environment]::OSVersion.Platform -ne [PlatformID]::Win32NT"

WATCH_MOCKS = r"""
function Assert-SafePauseMarkerPath { param($Path) $Path }
$rules = [Collections.Generic.List[object]]::new()
for ($i = 0; $i -lt [int]$env:BENCH_N; $i++) { $rules.Add([pscustomobject]@{
    Name = "App$i-In-UDP"; DisplayName = "Synthetic app $i"; Group = "@FirewallAPI.dll,-$($i % 60)"
    Description = "Synthetic rule $i"; Direction = $(if ($i % 3) { 'Inbound' } else { 'Outbound' }); Action = 'Allow'
    Profile = 'Any'; Enabled = $(if ($i % 2) { 'True' } else { 'False' }) }) }
foreach ($r in $script:fwRules.Values) { $rules.Add($r) }
$adapters = @(
    [pscustomobject]@{ Name = 'Wi-Fi'; Status = 'Up'; HardwareInterface = $true; InterfaceIndex = 12; InterfaceDescription = 'Intel Wi-Fi' }
    [pscustomobject]@{ Name = 'xray_tun'; Status = 'Up'; HardwareInterface = $false; InterfaceIndex = 77; InterfaceDescription = 'Wintun Userspace Tunnel' }
    for ($i = 2; $i -lt 16; $i++) { [pscustomobject]@{ Name = "Local Area Connection* $i"; Status = 'Not Present'
        HardwareInterface = $false; InterfaceIndex = 100 + $i; InterfaceDescription = "WAN Miniport (Synthetic $i)" } })
$routes = @(
    [pscustomobject]@{ InterfaceIndex = 12; InterfaceAlias = 'Wi-Fi'; DestinationPrefix = '0.0.0.0/0'; NextHop = '192.168.42.1'; State = 'Alive' }
    [pscustomobject]@{ InterfaceIndex = 77; InterfaceAlias = 'xray_tun'; DestinationPrefix = '0.0.0.0/0'; NextHop = '0.0.0.0'; State = 'Alive' }
    for ($i = 2; $i -lt 40; $i++) { [pscustomobject]@{ InterfaceIndex = $(if ($i % 2) { 12 } else { 77 })
        InterfaceAlias = $(if ($i % 2) { 'Wi-Fi' } else { 'xray_tun' }); DestinationPrefix = "10.$i.0.0/24"; NextHop = '0.0.0.0'; State = 'Alive' } })
function Get-NetAdapter { param([switch]$IncludeHidden) $adapters }
function Get-NetRoute { param($PolicyStore) $routes }
$script:listings = 0; $script:before = 0; $script:blind = 0
function Get-NetFirewallRule { param($PolicyStore) $script:listings++; $rules }
$script:ticks = [Collections.Generic.List[double]]::new(); $script:sw = [Diagnostics.Stopwatch]::StartNew()
function Wait-WatcherStop { param([int]$Seconds)
    $script:ticks.Add($script:sw.Elapsed.TotalMilliseconds)
    if ($script:listings -eq $script:before) { $script:blind++ }
    $script:before = $script:listings
    Start-Sleep -Seconds $Seconds
    if ($env:BENCH_OFF -and $script:ticks.Count -eq 20) { foreach ($r in $script:fwRules.Values) { $r.Enabled = 'False' } }
    $script:sw.Restart(); $false }
"""

KILL_SWITCH_MOCKS = r"""
function Get-CimInstance { throw 'mock' }
$others = @(for ($i = 0; $i -lt [int]$env:BENCH_N; $i++) { [pscustomobject]@{ Name = "App-$i"; DisplayName = "Synthetic $i"
    Group = "G$($i % 60)"; Description = 'd'; Enabled = 'True'; Direction = 'Outbound'; Action = 'Allow'; Profile = 'Any' } })
$plan = New-RulePlan
foreach ($e in $plan.Rules) { $script:rules[$e.Name] = New-MockKsRule $e.Name $Group $Owner 'True' $plan.InterfaceAliases $e.Protocol $e.RemoteAddresses $e.RemotePorts $e.LocalPorts }
$own = @($script:rules.Values)
function Get-NetFirewallRule { param($PolicyStore) $others; $own }
for ($j = 0; $j -lt 20; $j++) { $r = Get-GuardStatus $plan }
$times = for ($j = 0; $j -lt [int]$env:BENCH_RUNS; $j++) { $w = [Diagnostics.Stopwatch]::StartNew(); $r = Get-GuardStatus $plan; $w.Elapsed.TotalMilliseconds }
$facts = @{ state = [string]$r.GuardState; owned = @($r.PersistentRules).Count; planned = @($plan.Rules).Count; matched = [bool]$r.ConfigurationMatched }
$own[0].Enabled = 'False'
$facts.noticed = [string](Get-GuardStatus $plan).GuardState -ne 'armed'
Write-BenchResult $times $facts
exit 0
"""

FIREWALL_BODY = r"""
$rules = @(for ($i = 0; $i -lt [int]$env:BENCH_N; $i++) { [pscustomobject]@{ Name = "App$i"; DisplayName = "Synthetic app $i"
    Group = $(if ($i % 2) { '@FirewallAPI.dll,-25000' } else { "Vendor $i" }); Action = $(if ($i % 5) { 'Allow' } else { 'Block' })
    Enabled = 'True'; Direction = 'Outbound' } })
$app = [pscustomobject]@{ Program = 'C:\Program Files\Vendor\app.exe' }; $port = [pscustomobject]@{ RemotePort = '53' }
function Get-NetFirewallRule { param($PolicyStore, $Direction, $Enabled) $rules }
function Get-NetFirewallApplicationFilter { [CmdletBinding()] param([Parameter(ValueFromPipeline)]$Rule) process { $app } }
function Get-NetFirewallPortFilter { [CmdletBinding()] param([Parameter(ValueFromPipeline)]$Rule) process { $port } }
for ($j = 0; $j -lt 5; $j++) { [void](Get-EnabledOutboundRuleSummary) }
$times = for ($j = 0; $j -lt [int]$env:BENCH_RUNS; $j++) { $w = [Diagnostics.Stopwatch]::StartNew(); $r = Get-EnabledOutboundRuleSummary; $w.Elapsed.TotalMilliseconds }
$facts = @{ allow = $r.Counts.Allow; block = $r.Counts.Block; dns = $r.Port53OutboundBlockCount; builtin = $r.AllowBreakdown.BuiltInOrMicrosoft }
$port.RemotePort = '80'
$facts.noticed = (Get-EnabledOutboundRuleSummary).Port53OutboundBlockCount -ne $facts.dns
Write-BenchResult $times $facts
"""


def swap(text, old, new):
    if text.count(old) != 1:
        raise Wrong(f"the script no longer has exactly one {old[:60]!r}: adapt the benchmark first")
    return text.replace(old, new)


def script(name):
    return (REPO / name).read_text(encoding="utf-8-sig").replace("\r\n", "\n")


def powershell(shell, command, env):
    result = subprocess.run([shell, "-NoProfile", "-NonInteractive", *command], cwd=REPO, capture_output=True,
                            text=True, encoding="utf-8", errors="replace", env={**os.environ, **env})
    found = re.search(r"BENCH (\{.*\})", result.stderr)
    if not found:
        raise Wrong(f"PowerShell case failed ({result.returncode}): {(result.stderr or result.stdout)[-600:]}")
    return json.loads(found[1]), result.stdout


def watch_loop(shell, folder, rules, runs, off=False):
    import test_tunnel_guard_watcher as mocks
    warm = min(50, runs)
    text = swap(script("Watch-WindowsTunnelGuard.ps1"), WINDOWS_CHECK, "$false")
    text = swap(text, "# CPPEK-WATCHER-ENTRY\nImport-Module NetSecurity -ErrorAction Stop",
                mocks.BASE_MOCKS + PS_RESULT + WATCH_MOCKS)
    end = "    if ($MaxIterations -gt 0) {\n        [pscustomobject]"
    text = swap(text, end, f"    Write-BenchResult @($script:ticks | Select-Object -Skip {warm}) @{{ blind = $script:blind }}\n" + end)
    path = folder / "watch.ps1"
    path.write_text(text, encoding="utf-8-sig")
    data, out = powershell(shell, [
        "-File", str(path), "-Action", "Watch", "-ManageKillSwitch", "-MaxIterations", str(warm + runs),
        "-LogDirectory", str(folder), "-KeepStateOnExit"], {
        "BENCH_N": str(rules), "BENCH_OFF": "1" if off else "", "WATCH_FIXTURE_ROOT": folder.name,
        "WATCH_WLAN_CONNECTED": "1", "WATCH_UPSTREAM": "1", "WATCH_TUNNEL": "up", "WATCH_LAN_INIT": "armed",
        "WATCH_KS_INIT": "armed"})
    final = json.loads(out)
    same(data["facts"]["blind"], 0, "polls that did not read the firewall rules")
    if off:
        if final["LastKillSwitchSync"]["Result"] == "unchanged" and final["FinalKillSwitchState"]["GuardState"] == "armed":
            return data, True
        return data, final["FinalKillSwitchState"]["GuardState"] != "armed" or final["LastKillSwitchSync"]["Result"] != "unchanged"
    same([final["LastDecision"]["State"], final["LastLanDnsSync"]["Result"], final["LastKillSwitchSync"]["Result"],
          final["FinalLanDnsState"]["OwnedCount"], final["FinalKillSwitchState"]["OwnedCount"],
          final["FinalKillSwitchState"]["GuardState"]], ["Armed", "unchanged", "unchanged", 4, 12, "armed"], "guard state")
    return data, True


def kill_switch(shell, folder, rules, runs):
    source = (HERE.parents[2] / "test_kill_switch_powershell.py").read_text(encoding="utf-8")
    mocks = source.split('mocks = r"""', 1)[1].split('"""', 1)[0]
    text = swap(script("Manage-WindowsKillSwitch.ps1"), WINDOWS_CHECK, "$false")
    text = swap(text, "Import-Module NetSecurity -ErrorAction Stop", mocks + PS_RESULT + KILL_SWITCH_MOCKS)
    path = folder / "kill.ps1"
    path.write_text(text, encoding="utf-8-sig")
    data, _ = powershell(shell, [
        "-File", str(path), "-Action", "Status", "-InterfaceAlias", "Wi-Fi", "-UpstreamAddress", "8.8.8.8",
        "-UpstreamPort", "443", "-UpstreamProtocol", "TCP", "-DhcpServer", "192.168.1.1", "-LogDirectory", str(folder)],
        {"BENCH_N": str(rules), "BENCH_RUNS": str(runs), "KS_TUNNEL": "up"})
    facts = data["facts"]
    same(facts, {"state": "armed", "owned": facts["planned"], "planned": facts["planned"], "matched": True,
                 "noticed": True}, "kill switch state")
    return data, True


def firewall(shell, folder, rules, runs):
    import test_inspect_windows_firewall as fixture
    head = fixture.FIXTURE.split("$script:lookups = 0")[0]
    path = folder / "firewall.ps1"
    path.write_text(head + PS_RESULT + FIREWALL_BODY, encoding="utf-8-sig")
    # The fixture finds the script through the current folder.
    data, _ = powershell(shell, ["-File", str(path)], {"BENCH_N": str(rules), "BENCH_RUNS": str(runs)})
    same(data["facts"], {"allow": rules * 4 // 5, "block": rules // 5, "dns": rules // 5, "builtin": rules * 2 // 5,
                         "noticed": True}, "rule summary")
    return data, True


SHELL_CASES = (
    ("guard_poll", "断线守护，每轮检查", watch_loop, 500, 8000),
    ("kill_switch_status", "断网保护状态（对照方案）", kill_switch, 500, 8000),
    ("firewall_summary", "统计出站防火墙规则", firewall, 250, 4000),
)


# ---- measuring ----------------------------------------------------------------------------------

def percentile(values, share):
    values = sorted(values)
    return values[max(0, -(-len(values) * share // 100) - 1)]


def peak_resident():
    """Peak resident memory of this process in bytes, or None. Not ru_maxrss: it starts at the parent's value."""
    try:
        text = Path("/proc/self/status").read_text()
    except OSError:
        return None
    return int(re.search(r"VmHWM:\s+(\d+)", text)[1]) * 1024


def worker(job):
    """One step of one case in its own process. Prints JSON."""
    step, name, folder = job["step"], job["case"], Path(job["folder"])
    cls = next(c for c in PYTHON_CASES if c.name == name)
    if step == "make":
        folder.mkdir(parents=True)
        units, facts = cls(folder).make(job["n"], random.Random(job["seed"]))
        return {"units": units, "facts": facts}
    if step == "latency":
        cases = []
        for path, facts in job["inputs"]:
            case = cls(Path(path))
            case.setup(facts)
            cases.append((case, facts))
        times, digests, begin = [], {}, time.perf_counter()
        for i in range(10 ** 6):
            case, facts = cases[i % len(cases)]
            start = time.perf_counter()
            result = case.run()
            took = time.perf_counter() - start
            value = case.check(result, facts)
            case.clean()
            same(digests.setdefault(i % len(cases), value), value, "a repeated run")
            if i >= 3:
                times.append(took * 1000)
            if len(times) >= job["samples"] and (len(times) >= 1000 or time.perf_counter() - begin > job["seconds"]):
                break
        for case, facts in cases:
            case.reject(facts)
        return {"times": times, "digests": list(digests.values())}
    facts = job["facts"]
    case = cls(folder)
    case.setup(facts)
    before = peak_resident()
    if step == "traced":
        tracemalloc.start()
    start = time.perf_counter()
    result = case.run()
    took = time.perf_counter() - start
    traced = tracemalloc.get_traced_memory()[1] if step == "traced" else None
    after = peak_resident()
    tracemalloc.stop()
    value = case.check(result, facts)
    case.clean()
    return {"seconds": took, "traced": traced, "before": before, "resident": after, "digest": value}


def step(repo, **job):
    result = subprocess.run([sys.executable, "-B", str(HERE), "--repo", str(repo), "--worker"],
                            input=json.dumps(job, default=str), capture_output=True, text=True, encoding="utf-8",
                            env={**os.environ, "PYTHONIOENCODING": "utf-8", "PYTHONHASHSEED": "0"})
    if result.returncode:
        raise Wrong(f"{job['case']} {job['step']}: {result.stderr.strip()[-900:]}")
    return json.loads(result.stdout)


def measure(cls, repos, root, smoke):
    """Results for each checkout. They take turns, so a slow spell of the machine hits all of them."""
    sides = []
    for number_, repo in enumerate(repos):
        top, inputs = root / str(number_), []
        for i, seed in enumerate(SEEDS):
            made = step(repo, step="make", case=cls.name, folder=top / f"s{i}", n=cls.small, seed=seed)
            inputs.append((str(top / f"s{i}"), made["facts"]))
        made = step(repo, step="make", case=cls.name, folder=top / "large", n=cls.small if smoke else cls.large, seed=LARGE_SEED)
        sides.append({"repo": repo, "inputs": inputs, "large": dict(case=cls.name, folder=top / "large", facts=made["facts"]),
                      "units": made["units"], "times": [], "runs": [], "digests": set()})
    for _ in range(1 if smoke else ROUNDS):
        for side in sides:
            low = step(side["repo"], step="latency", case=cls.name, folder=root, inputs=side["inputs"],
                       samples=3 if smoke else 40, seconds=0 if smoke else 1.5)
            side["times"] += low["times"]
            for _ in range(1 if smoke else 2):
                side["runs"].append(step(side["repo"], step="cold", **side["large"]))
            side["digests"].add(digest([low["digests"], side["runs"][-1]["digest"]]))
    results = []
    for side in sides:
        same(len(side["digests"]), 1, "different answers for the same input")
        runs, traced = side["runs"], step(side["repo"], step="traced", **side["large"])
        results.append({**summary(cls.title, cls.unit, side["units"], [r["seconds"] for r in runs], side["times"]),
                        "peakMiB": traced["traced"] / MIB,
                        "residentMiB": max(r["resident"] for r in runs) / MIB if runs[0]["resident"] else None,
                        "digest": side["digests"].pop()})
    return results


def summary(title, unit, units, seconds, times):
    return {"title": title, "unit": unit, "units": round(units, 3), "seconds": min(seconds),
            "secondsAll": [round(s, 4) for s in seconds], "throughput": units / min(seconds), "samples": len(times),
            "p50": statistics.median(times), "p99": percentile(times, 99)}


def measure_shell(entry, repos, shell, root, smoke):
    global REPO
    name, title, call, small, large = entry
    root.mkdir()
    sides = [{"times": [], "big": [], "peak": 0, "facts": set()} for _ in repos]
    rules = small if smoke else large
    for round_ in range(1 if smoke else ROUNDS):
        for repo, side in zip(repos, sides):
            REPO = repo
            sys.path[0] = str(repo)
            if call is watch_loop and round_ == 0:
                same(watch_loop(shell, root, small, 30, off=True)[1], True, "rules that were switched off half-way")
            data = call(shell, root, small, 20 if smoke else 70)[0]
            big = data if smoke else call(shell, root, large, 20)[0]
            side["times"] += data["times"]
            side["big"] += big["times"]
            side["peak"] = max(side["peak"], data["peak"], big["peak"])
            side["facts"].add(digest(data["facts"]))
    for side in sides:
        same(len(side["facts"]), 1, "different answers for the same input")
    return [{**summary(title, "条系统规则", rules, [t / 1000 for t in side["big"]], side["times"]),
             "peakMiB": None, "residentMiB": side["peak"] / MIB, "digest": side["facts"].pop()} for side in sides]


# ---- code size ----------------------------------------------------------------------------------

def strip_comments(text, suffix):
    """Comments out, strings kept. Good enough to count by, and the same rule for both sides."""
    if suffix == ".js":
        token = r"/\*.*?\*/|(?<![:\\\w])//[^\n]*|'(?:\\.|[^'\\\n])*'|\"(?:\\.|[^\"\\\n])*\"|`(?:\\.|[^`\\])*`"
        comment = ("/*", "//")
    else:
        token = r"<#.*?#>|(?<![\w`$])#[^\n]*|@'\n.*?\n'@|@\"\n.*?\n\"@|'(?:''|[^'])*'|\"(?:`.|\"\"|[^\"`])*\""
        comment = ("<#", "#")
    return re.sub(token, lambda m: re.sub(r"[^\n]", "", m[0]) if m[0].startswith(comment) else m[0], text, flags=re.S)


def strip_strings(text):
    return re.sub(r"'(?:''|\\.|[^'\n])*'|\"(?:`.|\\.|[^\"\n])*\"", "''", text)


def size_of(path):
    """(code lines, tokens, functions, branches). Blank lines, comments and docstrings do not count."""
    text = path.read_text(encoding="utf-8-sig")
    if path.suffix == ".py":
        parsed = ast.parse(text)
        docs = set()
        for node in ast.walk(parsed):
            if isinstance(node, ast.Expr) and isinstance(node.value, ast.Constant) and isinstance(node.value.value, str):
                docs.update(range(node.lineno, node.end_lineno + 1))
        lines, tokens = set(), 0
        skip = (tokenize.COMMENT, tokenize.NL, tokenize.NEWLINE, tokenize.INDENT, tokenize.DEDENT, tokenize.ENDMARKER)
        for item in tokenize.generate_tokens(io.StringIO(text).readline):
            if item.type not in skip and item.start[0] not in docs:
                lines.update(range(item.start[0], item.end[0] + 1))
                tokens += 1
        kinds = (ast.If, ast.IfExp, ast.For, ast.While, ast.ExceptHandler, ast.comprehension)
        branches = sum(isinstance(n, kinds) for n in ast.walk(parsed))
        branches += sum(len(n.values) - 1 for n in ast.walk(parsed) if isinstance(n, ast.BoolOp))
        functions = sum(isinstance(n, (ast.FunctionDef, ast.AsyncFunctionDef, ast.Lambda)) for n in ast.walk(parsed))
        return len(lines), tokens, functions, branches
    code = strip_comments(text, path.suffix)
    lines = sum(bool(line.strip()) for line in code.splitlines())
    bare = strip_strings(code)
    tokens = len(re.findall(r"[\w$]+|[^\w\s]", bare))
    if path.suffix == ".js":
        functions = len(re.findall(r"\bfunction\b|=>", bare))
        branches = len(re.findall(r"\b(?:if|for|while|case|catch)\b|&&|\|\||\?(?![.?])", bare))
    else:
        functions = len(re.findall(r"(?im)^\s*function\s", bare))
        branches = len(re.findall(r"(?i)\b(?:if|elseif|for|foreach|while|catch|where-object)\b|-(?:and|or)\b", bare))
    return lines, tokens, functions, branches


def code_size():
    files = [p for folder in ("", "mobile", "tools", "docs") for p in sorted((REPO / folder).glob("*"))
             if p.suffix in (".py", ".ps1", ".js") and not p.name.startswith("test_") and p.is_file()]
    rows = {p.relative_to(REPO).as_posix(): size_of(p) for p in files}
    return {"files": rows, "total": [sum(column) for column in zip(*rows.values())]}


# ---- reports ------------------------------------------------------------------------------------

def number(value):
    return "—" if value is None else f"{value:,.0f}" if value >= 100 else f"{value:.1f}" if value >= 10 else f"{value:.2f}"


def table(data):
    rows = ["| 热路径 | 大输入 | 吞吐量 | P50 (ms) | P99 (ms) | 内存峰值 (MiB) | 进程内存 (MiB) |", "|---|---|---|---|---|---|---|"]
    for name, r in data["cases"].items():
        rows.append(f"| {r['title']} `{name}` | {number(r['units'])} {r['unit']}，{r['seconds']:.3f} 秒 | {number(r['throughput'])} {r['unit']}/秒 "
                    f"| {number(r['p50'])} | {number(r['p99'])} | {number(r['peakMiB'])} | {number(r['residentMiB'])} |")
    lines, tokens, functions, branches = data["code"]["total"]
    rows += ["", f"有效代码 {lines:,} 行，{tokens:,} 个词，{functions:,} 个函数，{branches:,} 个分支。"]
    if data["skipped"]:
        rows.append("没有测：" + "、".join(data["skipped"]))
    return "\n".join(rows)


def compare(old, new):
    for key, what in (("script", "脚本版本"), ("machine", "机器或 Python 版本")):
        if old[key] != new[key]:
            raise SystemExit(f"两份结果的{what}不同，不能比较。")
    rows = ["| 热路径 | 吞吐量 前 → 后 | 倍数 | P99 前 → 后 (ms) | 倍数 | 内存 前 → 后 (MiB) | 结果 |", "|---|---|---|---|---|---|---|"]
    for name in dict.fromkeys([*old["cases"], *new["cases"]]):
        a, b = old["cases"].get(name), new["cases"].get(name)
        if not a or not b:
            rows.append(f"| `{name}` | 只有一边测了 | | | | | |")
            continue
        memory = ("peakMiB" if a["peakMiB"] is not None else "residentMiB")
        rows.append(f"| {a['title']} | {number(a['throughput'])} → {number(b['throughput'])} {a['unit']}/秒 | {b['throughput'] / a['throughput']:.2f}× "
                    f"| {number(a['p99'])} → {number(b['p99'])} | {a['p99'] / b['p99']:.2f}× | {number(a[memory])} → {number(b[memory])} "
                    f"| {'一致' if a['digest'] == b['digest'] else '**变了，要查**'} |")
    rows += ["", "| 代码 | 前 | 后 | 变化 |", "|---|---|---|---|"]
    for label, a, b in zip(("有效行", "词", "函数", "分支"), old["code"]["total"], new["code"]["total"]):
        rows.append(f"| {label} | {a:,} | {b:,} | {(b - a) / a:+.1%} |")
    return "\n".join(rows)


def machine():
    name = platform.processor() or platform.machine()
    with contextlib.suppress(OSError, AttributeError):
        name = re.search(r"model name\s*: (.*)", Path("/proc/cpuinfo").read_text())[1]
    return f"{platform.system()} · {name} × {os.cpu_count()} · Python {platform.python_version()}"


def main(argv=None):
    global REPO
    for stream in (sys.stdout, sys.stderr):
        stream.reconfigure(encoding="utf-8", errors="backslashreplace")
    names = [c.name for c in PYTHON_CASES] + [c[0] for c in SHELL_CASES]
    parser = argparse.ArgumentParser(description="Benchmark the kit's hot paths.")
    parser.add_argument("--repo", type=Path, default=HERE.parents[2], help="Checkout to measure (default: this one).")
    parser.add_argument("--against", type=Path, metavar="OLD", help="Older checkout to measure in turns with --repo.")
    parser.add_argument("--only", nargs="+", choices=names, metavar="NAME", help=" ".join(names))
    parser.add_argument("--save", type=Path, help="Write the results as JSON (of the new side).")
    parser.add_argument("--smoke", action="store_true", help="Only check that every case works.")
    parser.add_argument("--pwsh", help="PowerShell to use for the Windows scripts.")
    parser.add_argument("--compare", nargs=2, type=Path, metavar=("BEFORE", "AFTER"))
    parser.add_argument("--worker", action="store_true", help=argparse.SUPPRESS)
    args = parser.parse_args(argv)
    if args.compare:
        print(compare(*(json.loads(p.read_text(encoding="utf-8")) for p in args.compare)))
        return 0
    REPO = args.repo.resolve()
    sys.path[0] = str(REPO)
    if args.worker:
        job = json.load(sys.stdin)
        result = worker(job)
        print(json.dumps(result))
        return 0
    shell = args.pwsh or shutil.which("pwsh") or shutil.which("powershell")
    repos = [args.against.resolve(), REPO] if args.against else [REPO]
    sides = []
    for REPO in repos:
        sides.append({"script": sha(HERE.read_bytes().replace(b"\r\n", b"\n"))[:16], "machine": machine(),
                      "smoke": args.smoke, "cases": {}, "skipped": [], "code": code_size()})
    failed = False
    with tempfile.TemporaryDirectory(prefix="hb") as folder:
        root = Path(folder).resolve()
        for entry in (*PYTHON_CASES, *SHELL_CASES):
            name = entry.name if isinstance(entry, type) else entry[0]
            if args.only and name not in args.only:
                continue
            if not isinstance(entry, type) and not shell:
                for side in sides:
                    side["skipped"].append(name)
                continue
            try:
                results = (measure(entry, repos, root / name, args.smoke) if isinstance(entry, type)
                           else measure_shell(entry, repos, shell, root / name, args.smoke))
                for side, result in zip(sides, results):
                    side["cases"][name] = result
                print(f"{name}: ok", file=sys.stderr, flush=True)
            except Wrong as error:
                failed = True
                print(f"{name}: WRONG RESULT - {error}", file=sys.stderr, flush=True)
            shutil.rmtree(root / name, ignore_errors=True)
    print(f"{sides[-1]['machine']}\n\n{compare(*sides) if args.against else table(sides[-1])}")
    if args.save:
        args.save.write_text(json.dumps(sides[-1], ensure_ascii=False, indent=1) + "\n", encoding="utf-8")
    return int(failed)


REPO = HERE.parents[2]
if __name__ == "__main__":
    raise SystemExit(main())
