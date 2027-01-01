#!/usr/bin/env python3
"""Start real proxy clients on the exported routes and check which outbound each connection takes.

Usage: routing_live.py --sing-box PATH [--sing-box PATH ...] --mihomo PATH --xray PATH

Xray runs both the v2rayN and the v2rayNG exports.

Each probe enters through a loopback listener that forwards to a fixed address, like a TUN
connection that carries only an IP. "proxy" and, except in mihomo, "direct" lead to a closed local port.
mihomo's built-in DIRECT dials the address itself, so every target is a documentation range or
an Anthropic IPv6 address that must never be dialed. Small hand-made rule sets stand in for the
real geosite/geoip files: this checks rule order, sniffing and startup, not the upstream lists.
"""

import argparse
import contextlib
import json
import os
from pathlib import Path
import random
import re
import socket
import ssl
import subprocess
import sys
import tempfile
import time

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
import build_routing  # noqa: E402

CN_IP, OTHER_IP, ANTHROPIC_V6 = "203.0.113.7", "198.51.100.7", "2607:6bc0::1"
CN_SITE, FOREIGN_SITE = "cn-site.test", "foreign-site.test"
PRESETS = {
    "eco-split": {},
    "eco-global": {"global_proxy": True},
    "eco-ext": {"external_first_xray": True},
    "base-split": {"claude_ecosystem": False},
    "base-global": {"claude_ecosystem": False, "global_proxy": True},
}
ANSI = re.compile(r"\x1b\[[0-9;]*m")
WAIT_SECONDS = 15
RESEND_SECONDS = 1
PORT_POOL = random.sample(range(20000, 30000), 10000)


def probes(flags):
    """(name, network, address, SNI, expected outbound) for one preset."""
    eco = flags.get("claude_ecosystem", True)
    cn = "proxy" if flags.get("global_proxy") else "direct"
    rows = [
        ("cn-ip", "tcp", CN_IP, "unlisted.test", cn),
        ("cn-domain", "tcp", OTHER_IP, CN_SITE, cn),
        ("fallback", "tcp", OTHER_IP, "unlisted.test", "proxy"),
        ("eco-domain-on-cn-ip", "tcp", CN_IP, "sentry.io", "proxy" if eco else cn),
    ]
    if flags.get("external_first_xray"):
        rows.append(("foreign-domain-on-cn-ip", "tcp", CN_IP, FOREIGN_SITE, "proxy"))
    if eco:
        rows += [
            ("anthropic-ipv6", "tcp", ANTHROPIC_V6, "claude.ai", "reject"),
            ("quic", "udp", OTHER_IP, None, "reject"),
        ]
    return rows


def free_ports(count):
    """Ports free for TCP and UDP, each given out once per run.

    They lie below the ephemeral range, so no outgoing connection can take one before the client
    listens on it. Never repeating a number also keeps the log lines of two probes apart.
    """
    found = []
    while len(found) < count:
        port = PORT_POOL.pop()
        try:
            for kind in (socket.SOCK_STREAM, socket.SOCK_DGRAM):
                with socket.socket(socket.AF_INET, kind) as sock:
                    sock.bind(("127.0.0.1", port))
        except OSError:
            continue
        found.append(port)
    return found


def client_hello(name):
    context = ssl.create_default_context()
    outgoing = ssl.MemoryBIO()
    tls = context.wrap_bio(ssl.MemoryBIO(), outgoing, server_hostname=name)
    try:
        tls.do_handshake()
    except ssl.SSLWantReadError:
        pass
    return outgoing.read()


class Client:
    """Run a client, log to a file, and always stop it."""

    def __init__(self, command, directory, environment=None):
        self.log_path = directory / "client.log"
        self.stream = self.log_path.open("wb")
        self.process = subprocess.Popen(command, cwd=directory, env=environment, stdin=subprocess.DEVNULL,
                                        stdout=self.stream, stderr=subprocess.STDOUT)

    def __enter__(self):
        return self

    def __exit__(self, *_exc):
        self.process.terminate()
        try:
            self.process.wait(5)
        except subprocess.TimeoutExpired:
            self.process.kill()
            self.process.wait()
        self.stream.close()

    def log(self):
        return ANSI.sub("", self.log_path.read_text(encoding="utf-8", errors="replace"))

    def wait_for(self, find, what):
        deadline = time.monotonic() + WAIT_SECONDS
        while time.monotonic() < deadline:
            # Read the exit state first so the last lines of an exited client are still searched.
            exited = self.process.poll() is not None
            found = find(self.log())
            if found:
                return found
            if exited:
                break
            time.sleep(0.05)
        raise AssertionError(f"{what} not seen (exit code {self.process.poll()}). Log:\n{self.log()[-3000:]}")


def send(network, port, name):
    """Open one connection and return (socket, source port). Keep the socket until the verdict."""
    kind = socket.SOCK_DGRAM if network == "udp" else socket.SOCK_STREAM
    with contextlib.ExitStack() as cleanup:
        sock = socket.socket(socket.AF_INET, kind)
        cleanup.callback(sock.close)
        sock.settimeout(5)
        source, = free_ports(1)  # Known even if the connection is reset at once.
        sock.bind(("127.0.0.1", source))
        try:
            sock.connect(("127.0.0.1", port))
            sock.sendall(b"\0" * 64 if name is None else client_hello(name))
        except ConnectionError:
            pass  # An early reset may be a rejection. The log has the verdict.
        cleanup.pop_all()  # The caller now owns the socket.
        return sock, source


def _sources(source):
    """Match one source port or all attempts of a probe in a single log scan."""
    return {str(source)} if isinstance(source, int) else {str(port) for port in source}


def sing_box_verdict(log, source):
    sources = _sources(source)
    connections = set()
    for line in log.splitlines():
        start = re.search(r"\[(\d+) [^\]]*\] inbound/direct\[[^\]]*\]: inbound (?:packet )?"
                          r"connection from 127\.0\.0\.1:(\d+)\b", line)
        if start:
            if start.group(2) in sources:
                connections.add(start.group(1))
            else:
                connections.discard(start.group(1))
            continue
        if not any(f"[{key} " in line for key in connections):
            continue
        if "=> reject" in line:
            return "reject"
        out = re.search(r"outbound/\w+\[(\w+)\]: outbound (?:packet )?connection", line)
        if out:
            return out.group(1)
    return None


def mihomo_verdict(log, source):
    sources = _sources(source)
    for line in log.splitlines():
        origin = re.search(r"\b127\.0\.0\.1:(\d+)\b", line)
        if not origin or origin.group(1) not in sources:
            continue
        out = re.search(r" using (\w+)|\bdial (\w+) \(match", line)
        if out:
            name = (out.group(1) or out.group(2)).lower()
            return "reject" if name.startswith("reject") else name
    return None


def check_probes(client, rows, ports, verdict):
    failures = []
    for (name, network, address, sni, expected), port in zip(rows, ports):
        # mihomo opens its listeners shortly before it starts routing and silently drops what
        # arrives in between, so send again until one connection is routed. A wrong route is
        # never retried: the first verdict counts.
        sources = set()
        last_sent = None
        with contextlib.ExitStack() as sockets:
            def routed(log):
                nonlocal last_sent
                # Several attempts can appear in one read. Use verdict order
                # in the client's log, even if the connections completed out of order.
                if sources:
                    found = verdict(log, sources)
                    if found or time.monotonic() - last_sent < RESEND_SECONDS:
                        return found
                sock, source = send(network, port, sni)
                sockets.callback(sock.close)
                sources.add(source)
                last_sent = time.monotonic()
                return None
            actual = client.wait_for(routed, f"route for {name}")
        ok = actual == expected
        print(f"    {'ok  ' if ok else 'FAIL'} {name}: {network} {address} {sni or '-'} -> {actual}", flush=True)
        if not ok:
            failures.append(f"{name}: expected {expected}, got {actual}")
    return failures


def run_sing_box(binary, flags):
    rows = probes(flags)
    rows += [
        ("local-domain", "tcp", OTHER_IP, "nas.lan", "direct"),
        ("local-lookalike", "tcp", OTHER_IP, "nas.lan.example", "proxy"),
    ]
    *ports, closed_port = free_ports(len(rows) + 1)
    config = json.loads(build_routing.export_client_rules("singbox", **flags)[0])
    sink = {"type": "socks", "server": "127.0.0.1", "server_port": closed_port}
    config.update({
        "log": {"level": "debug"},
        "inbounds": [{"type": "direct", "tag": name, "listen": "127.0.0.1", "listen_port": port,
                      "network": network, "override_address": address, "override_port": 443}
                     for (name, network, address, _sni, _expected), port in zip(rows, ports)],
        "outbounds": [dict(sink, tag="proxy"), dict(sink, tag="direct")],
    })
    content = {
        "geosite-cn": {"domain_suffix": [CN_SITE]},
        "geoip-cn": {"ip_cidr": [CN_IP + "/32"]},
        "geosite-geolocation-!cn": {"domain_suffix": [FOREIGN_SITE]},
    }
    with tempfile.TemporaryDirectory(ignore_cleanup_errors=True) as name:
        directory = Path(name)
        for item in config["route"].get("rule_set", []):
            source = directory / "source.json"
            source.write_text(json.dumps({"version": 1, "rules": [content[item["tag"]]]}), encoding="utf-8")
            subprocess.run([binary, "rule-set", "compile", "--output", item["path"], source.name],
                           cwd=directory, check=True)
        (directory / "config.json").write_text(json.dumps(config), encoding="utf-8")
        with Client([binary, "run", "-c", "config.json"], directory) as client:
            client.wait_for(lambda log: "sing-box started" in log, "startup")
            return check_probes(client, rows, ports, sing_box_verdict)


def field(number, value):
    """One protobuf field: bytes as length-delimited, int as varint."""
    def varint(n):
        out = bytearray()
        while n > 127:
            out.append(n & 127 | 128)
            n >>= 7
        return bytes(out + bytes([n]))
    if isinstance(value, int):
        return varint(number << 3) + varint(value)
    return varint(number << 3 | 2) + varint(len(value)) + value


def write_geodata(directory, site_file, ip_file):
    """Minimal V2Ray GeoSiteList and GeoIPList files, so no client needs a download."""
    sites = {"CN": CN_SITE, "PRIVATE": "private-site.test", "GEOLOCATION-!CN": FOREIGN_SITE,
             "GOOGLE": "google-site.test"}
    (directory / site_file).write_bytes(b"".join(
        field(1, field(1, code.encode()) + field(2, field(1, 2) + field(2, site.encode())))
        for code, site in sites.items()))
    networks = {"CN": (CN_IP, 32), "PRIVATE": ("10.0.0.0", 8)}
    (directory / ip_file).write_bytes(b"".join(
        field(1, field(1, code.encode()) + field(2, field(1, socket.inet_aton(ip)) + field(2, bits)))
        for code, (ip, bits) in networks.items()))


def run_mihomo(binary, flags):
    # override-destination is off: by default mihomo replaces a sniffed IP with the domain, and
    # the exported IP rules (no-resolve) then have no address to match.
    rows = probes(flags)
    *ports, closed_port = free_ports(len(rows) + 1)
    tunnels = [{"network": [network], "address": f"127.0.0.1:{port}",
                "target": f"[{address}]:443" if ":" in address else f"{address}:443"}
               for (_name, network, address, _sni, _expected), port in zip(rows, ports)]
    # JSON values are valid YAML, so no YAML library is needed around the exported text.
    settings = {
        "mode": "rule", "log-level": "debug", "ipv6": True, "geodata-mode": True, "geo-auto-update": False,
        "sniffer": {"enable": True, "parse-pure-ip": True, "override-destination": False, "sniff": {"TLS": {"ports": [443]}}},
        "proxies": [{"name": "PROXY", "type": "socks5", "server": "127.0.0.1", "port": closed_port, "udp": True}],
        "tunnels": tunnels,
    }
    text = "".join(f"{key}: {json.dumps(value)}\n" for key, value in settings.items())
    text += build_routing.export_client_rules("clash", **flags)[0]
    with tempfile.TemporaryDirectory(ignore_cleanup_errors=True) as name:
        directory = Path(name)
        write_geodata(directory, "GeoSite.dat", "GeoIP.dat")
        (directory / "config.yaml").write_text(text, encoding="utf-8")
        with Client([binary, "-d", str(directory), "-f", str(directory / "config.yaml")], directory) as client:
            client.wait_for(lambda log: all(f"127.0.0.1:{port}" in log for port in ports), "startup")
            return check_probes(client, rows, ports, mihomo_verdict)


def xray_verdict(log, source):
    sources = _sources(source)
    for out in re.finditer(r"from (?:tcp:|udp:)?127\.0\.0\.1:(\d+) accepted [^\n]*\[\S+ (?:->|>>) (\w+)\]", log):
        if out.group(1) in sources:
            return "reject" if out.group(2) == "block" else out.group(2)
    return None


def run_xray(binary, flags, client_format):
    rows = probes(flags)
    if client_format == "v2rayng":
        # The Android rules match domains first on purpose: with IPOnDemand, an IPv6 block placed
        # earlier would also reject Claude domains after resolving them. Check the bare address.
        rows = [row[:3] + ("unlisted.test",) + row[4:] if row[0] == "anthropic-ipv6" else row for row in rows]
    if client_format == "guard":
        import haven_guard
        rules = haven_guard.guard_rules()
        rows += [
            ("guard-check", "tcp", CN_IP, haven_guard.PROBE_HOST, "proxy"),
            ("guard-api", "tcp", OTHER_IP, "api.anthropic.com", "proxy"),
            ("guard-ipv6", "tcp", "2001:db8::1", "unlisted.test", "reject"),
            ("guard-cgnat", "tcp", "100.64.0.1", "unlisted.test", "reject"),
        ]
    else:
        rules = json.loads(build_routing.export_client_rules(client_format, **flags)[0])
    *ports, closed_port = free_ports(len(rows) + 1)
    # v2rayN and v2rayNG drop these two display fields when they write the Xray configuration.
    rules = [dict({k: v for k, v in rule.items() if k not in ("remarks", "enabled")}, type="field") for rule in rules]
    sink = {"protocol": "socks", "settings": {"address": "127.0.0.1", "port": closed_port}}
    config = {
        "log": {"loglevel": "info"},
        "inbounds": [{"tag": name, "listen": "127.0.0.1", "port": port, "protocol": "dokodemo-door",
                      "settings": {"address": address, "port": 443, "network": network},
                      "sniffing": {"enabled": True, "destOverride": ["tls"], "routeOnly": True}}
                     for (name, network, address, _sni, _expected), port in zip(rows, ports)],
        "outbounds": [dict(sink, tag="proxy"), dict(sink, tag="direct"), {"protocol": "blackhole", "tag": "block"}],
        "routing": {"domainStrategy": "AsIs", "rules": rules},
    }
    with tempfile.TemporaryDirectory(ignore_cleanup_errors=True) as name:
        directory = Path(name)
        write_geodata(directory, "geosite.dat", "geoip.dat")
        (directory / "config.json").write_text(json.dumps(config), encoding="utf-8")
        environment = dict(os.environ, XRAY_LOCATION_ASSET=str(directory))
        with Client([binary, "run", "-c", "config.json"], directory, environment) as client:
            client.wait_for(lambda log: re.search(r"Xray \S+ started", log), "startup")
            return check_probes(client, rows, ports, xray_verdict)


def run_v2rayn(binary, flags):
    return run_xray(binary, flags, "v2rayn")


def run_v2rayng(binary, flags):
    return run_xray(binary, flags, "v2rayng")


def run_guard(binary, flags):
    return run_xray(binary, flags, "guard")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--sing-box", action="append", default=[], metavar="PATH")
    parser.add_argument("--mihomo", action="append", default=[], metavar="PATH")
    parser.add_argument("--xray", action="append", default=[], metavar="PATH")
    args = parser.parse_args(argv)
    runs = [(run_sing_box, path) for path in args.sing_box] + [(run_mihomo, path) for path in args.mihomo]
    runs += [(run, path) for path in args.xray for run in (run_v2rayn, run_v2rayng, run_guard)]
    if not runs:
        parser.error("give at least one client binary")
    failures = []
    for run, path in runs:
        presets = {"guard": {"global_proxy": True}} if run is run_guard else PRESETS
        for preset, flags in presets.items():
            print(f"{path} {run.__name__} {preset}", flush=True)
            try:
                problems = run(os.path.abspath(path), flags)
            except (AssertionError, OSError, subprocess.SubprocessError) as error:
                print(f"    FAIL {error}", flush=True)
                problems = [str(error).splitlines()[0]]
            failures += [f"{path} {run.__name__} {preset}: {problem}" for problem in problems]
    print("\n".join(["", "FAILED:"] + failures if failures else ["", "All routes matched."]))
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
