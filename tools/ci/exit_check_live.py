"""Run exit_check.py on a GitHub Windows runner against a real sing-box tunnel.

Usage: python tools/ci/exit_check_live.py <sing-box.exe>
Normal, hung (the process is suspended), recovered and disconnected, without and with the kill switch of this kit, with fake-ip on an IPv4-only tunnel
and with real DNS on a two-family tunnel. The outbound is "direct", so no node is needed. It takes over
the routes of the whole computer while it runs: do not run it on a computer you care about.
"""

import ctypes
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
import exit_check  # noqa: E402

failed = 0


def config(fake, two_families, strict):
    servers = [{"type": "udp", "tag": "real", "server": "8.8.8.8"}]
    rules = []
    if fake:
        servers.append({"type": "fakeip", "tag": "fake", "inet4_range": "198.18.0.0/15"})
        rules.append({"query_type": ["A"], "server": "fake"})
    return {
        "log": {"level": "warn"},
        "dns": {"servers": servers, "rules": rules, "final": "real"},
        "inbounds": [{"type": "tun", "tag": "in", "interface_name": "singbox_tun", "auto_route": True, "strict_route": strict,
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
        if exit_check._family("ipv4") == kind:
            time.sleep(3)  # let the tunnel finish its DNS setup
            return
        time.sleep(0.5)
    print(f"waited too long for {kind}", flush=True)


def freeze(process, on):
    call = ctypes.WinDLL("ntdll").NtSuspendProcess if on else ctypes.WinDLL("ntdll").NtResumeProcess
    call.argtypes = [ctypes.c_void_p]
    if call(int(process._handle)):
        raise OSError("could not suspend or resume")


def kill_switch(*arguments):
    """Run the kit script the documented way, from a folder other users cannot change."""
    folder = Path(os.environ["ProgramFiles"]) / "CPPEK-exit-live"
    folder.mkdir(exist_ok=True)
    script = Path(shutil.copy(ROOT / "Manage-WindowsKillSwitch.ps1", folder))
    done = subprocess.run(["powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", str(script), *arguments],
                          capture_output=True, text=True, encoding="utf-8", errors="replace", timeout=150,
                          # The module path of PowerShell 7, which starts this script in CI, breaks Windows PowerShell.
                          env={k: v for k, v in os.environ.items() if k.upper() != "PSMODULEPATH"})
    print(f"kill switch {arguments[1]}: exit {done.returncode} {done.stderr.strip()[-600:]}", flush=True)
    return done.returncode == 0


def raw(step, address):
    """What Windows itself says: UDP connect (sends nothing), UDP send and TCP connect to an address nobody answers on."""
    family = socket.AF_INET6 if ":" in address else socket.AF_INET
    said = []
    for name, kind in (("udp", socket.SOCK_DGRAM), ("tcp", socket.SOCK_STREAM)):
        for port in (53, 443, exit_check.PROBE_PORT):
            with socket.socket(family, kind) as sock:
                sock.settimeout(2)
                try:
                    sock.connect((address, port))
                    said.append(f"{name}{port} connect ok")
                    if name == "udp":
                        sock.send(b"x")
                        said.append("send ok")
                except OSError as error:
                    said.append(f"{name}{port} {type(error).__name__} {getattr(error, 'winerror', None) or error.errno}")
    print(f"RAW {step}: {', '.join(said)}", flush=True)


def native_ipv6():
    """Give the runner, which has IPv4 only, an IPv6 address and default route. Documentation prefix: nothing gets out."""
    card = str(exit_check._windows_interface("1.1.1.1"))
    for command in (["address", card, "2001:db8:77::2/64"], ["route", "::/0", card, "2001:db8:77::1"]):
        subprocess.run(["netsh", "interface", "ipv6", "add", *command, "store=active"], check=True)
    time.sleep(4)  # duplicate address detection


def ipv6_beside_ipv4_tunnel(program, strict):
    """An IPv4-only tunnel on a computer that has IPv6: strict routing keeps IPv6 in, otherwise it leaks."""
    with tempfile.TemporaryDirectory() as folder:
        settings = Path(folder) / "config.json"
        settings.write_text(json.dumps(config(True, False, strict)), encoding="utf-8")
        process = subprocess.Popen([program, "run", "-c", str(settings)], cwd=folder)
        try:
            wait_for("tunnel")
            raw(f"native IPv6, strict={strict}", "2001:db8:99::1")
            if strict:
                look("native IPv6, strict route", "连接从代理网卡出去，代理程序有回应", lambda text: "IPv6 被本机防火墙拦着" in text)
            else:
                look("native IPv6, no strict route", "IPv6 没走代理网卡")
        finally:
            process.kill()
            process.wait(20)
        wait_for("direct")


def session(program, fake, two_families, armed=False):
    name = ("kill switch on, " if armed else "") + f"{'fake-ip' if fake else 'real DNS'}, {'IPv4 and IPv6' if two_families else 'IPv4 only'}"
    with tempfile.TemporaryDirectory() as folder:
        settings = Path(folder) / "config.json"
        settings.write_text(json.dumps(config(fake, two_families, True)), encoding="utf-8")
        subprocess.run([program, "check", "-c", str(settings)], check=True)
        process = subprocess.Popen([program, "run", "-c", str(settings)], cwd=folder)
        try:
            wait_for("tunnel")
            both = (lambda text: "IPv4 和 IPv6 都走" in text) if two_families else (lambda text: "没有 IPv6 出口" in text)
            look(f"{name}: running", "连接从代理网卡出去，代理程序有回应", both)
            freeze(process, True)
            try:
                look(f"{name}: hung", "代理网卡还在，但没有回应")
            finally:
                freeze(process, False)
            time.sleep(3)
            look(f"{name}: recovered", "连接从代理网卡出去，代理程序有回应")
            if fake and not armed:
                # Sample the same, uninterrupted TUN after recovery. The fake DNS responder
                # answers inside sing-box. Fail on a missed window as well as a missing reply.
                started = time.monotonic()
                samples, interval = 180, 5  # fifteen minutes on one recovered interface
                for tick in range(1, samples + 1):
                    due = started + interval * tick
                    time.sleep(max(0, due - time.monotonic()))
                    look(f"{name}: continuous {tick}/{samples}", "连接从代理网卡出去，代理程序有回应", both)
                    if time.monotonic() - due >= interval or process.poll() is not None:
                        raise RuntimeError("TUN exited or missed a 5-second sample window")
        finally:
            process.kill()
            process.wait(20)
        wait_for("blocked" if armed else "direct")
        look(f"{name}: stopped", "直连被本机防火墙拦住了" if armed else "没有走代理网卡")


def main():
    global failed
    program = str(Path(sys.argv[1]).resolve())
    look("no proxy", "没有走代理网卡")
    session(program, fake=True, two_families=False)
    session(program, fake=False, two_families=True)
    # The moment that matters most: the proxy dropped and the kill switch holds the line.
    subprocess.run(["netsh", "advfirewall", "set", "allprofiles", "state", "on"], check=True)
    try:
        # Placeholder upstream and DHCP addresses: the script asks for them, nothing here uses them.
        installed = kill_switch("-Action", "Install", "-IncludeAllPhysicalAdapters", "-UpstreamAddress", "9.9.9.9",
                                "-UpstreamPort", "443", "-DhcpServer", "10.255.255.254")
        if not installed:
            failed += 1
        else:
            raw("kill switch on, IPv4", "203.0.113.50")
            look("kill switch on, no proxy", "直连被本机防火墙拦住了")
            session(program, fake=True, two_families=False, armed=True)
    finally:
        removed = kill_switch("-Action", "Remove")
        failed += not removed
    wait_for("direct")
    look("kill switch removed, no proxy", "没有走代理网卡")
    native_ipv6()
    raw("native IPv6, no proxy", "2001:db8:99::1")
    look("native IPv6, no proxy", "没有走代理网卡")
    ipv6_beside_ipv4_tunnel(program, strict=True)
    ipv6_beside_ipv4_tunnel(program, strict=False)
    return 1 if failed else 0


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    sys.exit(main())
