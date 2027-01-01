"""Run exit_check.py on a GitHub Windows runner against a real sing-box tunnel.

Usage: python tools/ci/exit_check_live.py <sing-box.exe>
Normal, hung (the process is suspended), recovered and disconnected, with fake-ip on an IPv4-only tunnel
and with real DNS on a two-family tunnel. The outbound is "direct", so no node is needed. It takes over
the routes of the whole computer while it runs: do not run it on a computer you care about.
"""

import ctypes
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
import exit_check  # noqa: E402

failed = 0


def config(fake, two_families):
    servers = [{"type": "udp", "tag": "real", "server": "8.8.8.8"}]
    rules = []
    if fake:
        servers.append({"type": "fakeip", "tag": "fake", "inet4_range": "198.18.0.0/15"})
        rules.append({"query_type": ["A"], "server": "fake"})
    return {
        "log": {"level": "warn"},
        "dns": {"servers": servers, "rules": rules, "final": "real"},
        "inbounds": [{"type": "tun", "tag": "in", "interface_name": "singbox_tun", "auto_route": True, "strict_route": True,
                      "address": ["172.18.0.1/30"] + (["fdfe:dcba:9876::1/126"] if two_families else [])}],
        "outbounds": [{"type": "direct", "tag": "direct"}],
        "route": {"auto_detect_interface": True, "default_domain_resolver": "real",
                  "rules": [{"action": "sniff"}, {"protocol": "dns", "action": "hijack-dns"}]},
    }


def look(step, title, accept=None):
    global failed
    started = time.monotonic()
    seen = exit_check.collect()
    level, got, text = exit_check.judge(seen)
    ok = got == title and (accept is None or accept(text))
    failed += not ok
    print(f"[{'PASS' if ok else 'FAIL'}] {step}: {level} {got} | {seen} | {time.monotonic() - started:.1f} s", flush=True)


def wait_for(kind):
    for _ in range(40):
        if exit_check.path("1.1.1.1") == kind:
            time.sleep(3)  # let the tunnel finish its DNS setup
            return
        time.sleep(0.5)
    print(f"waited too long for {kind}", flush=True)


def freeze(process, on):
    call = ctypes.WinDLL("ntdll").NtSuspendProcess if on else ctypes.WinDLL("ntdll").NtResumeProcess
    call.argtypes = [ctypes.c_void_p]
    if call(int(process._handle)):
        raise OSError("could not suspend or resume")


def session(program, fake, two_families):
    name = f"{'fake-ip' if fake else 'real DNS'}, {'IPv4 and IPv6' if two_families else 'IPv4 only'}"
    with tempfile.TemporaryDirectory() as folder:
        settings = Path(folder) / "config.json"
        settings.write_text(json.dumps(config(fake, two_families)), encoding="utf-8")
        subprocess.run([program, "check", "-c", str(settings)], check=True)
        process = subprocess.Popen([program, "run", "-c", str(settings)], cwd=folder)
        try:
            wait_for("tunnel")
            both = (lambda text: "IPv4 和 IPv6 都走" in text) if two_families else (lambda text: "没有 IPv6 出口" in text)
            look(f"{name}: running", "连接从代理网卡出去，代理有回应", both)
            freeze(process, True)
            try:
                look(f"{name}: hung", "代理网卡还在，但没有回应")
            finally:
                freeze(process, False)
            time.sleep(3)
            look(f"{name}: recovered", "连接从代理网卡出去，代理有回应")
        finally:
            process.kill()
            process.wait(20)
        wait_for("direct")
        look(f"{name}: stopped", "没有走代理网卡")


def main():
    program = str(Path(sys.argv[1]).resolve())
    look("no proxy", "没有走代理网卡")
    session(program, fake=True, two_families=False)
    session(program, fake=False, two_families=True)
    return 1 if failed else 0


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    sys.exit(main())
