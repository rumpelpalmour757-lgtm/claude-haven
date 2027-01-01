"""Offline invariants of the local collectors, the verdict table and the share page.

Set HAVEN_TEST_SEED to replay another search and HAVEN_TEST_SCALE to multiply
the number of generated cases. A failure prints the seed and a shrunk input.
History: db8187e, 334f955, 59419e0 and 4806981 are generalised below.
Known bugs found by this search are the expectedFailure cases at the end.
"""
from base64 import b64decode
from collections import Counter
from contextlib import redirect_stderr, redirect_stdout
import copy
import html
import io
import json
import os
from pathlib import Path
import random
import re
import sys
import tempfile
import unittest
from unittest.mock import patch

import audit_client_boundary as boundary_audit
import environment_report as er
import inspect_unix_network as net
import share_report
import wifi_observation as wifi


SEED = int(os.environ.get("HAVEN_TEST_SEED", "1729"), 0)
SCALE = int(os.environ.get("HAVEN_TEST_SCALE", "1"), 0)
SECRET = "canary7"
LIVE = ("live_dns", "live_ipv6", "live_disconnect", "live_wifi", "live_monitor")
SECTIONS = ("network", "clientBoundary", "claudeLocalData")
JUNK = (None, True, False, 0, -1, 1, 3, 0.0, 1.5, "", "0", "observed", "pass", SECRET,
        [], [None], {}, {"status": "observed"}, [[]])


# ---------------------------------------------------------------- search tools

def smaller(value):
    """Yield structurally smaller variants of a nested JSON-like value."""
    if isinstance(value, dict):
        for key in value:
            yield {k: v for k, v in value.items() if k != key}
        for key in value:
            for item in smaller(value[key]):
                yield dict(value, **{key: item})
    elif isinstance(value, (list, tuple)):
        for i in range(len(value)):
            yield value[:i] + value[i + 1:]
        for i in range(len(value)):
            for item in smaller(value[i]):
                yield value[:i] + type(value)([item]) + value[i + 1:]


def shrink(value, fails, budget=400):
    progress = True
    while progress:
        progress = False
        for candidate in smaller(value):
            budget -= 1
            if budget < 0:
                return value
            if fails(candidate):
                value, progress = candidate, True
                break
    return value


def nodes(value, path=()):
    yield path, value
    if isinstance(value, dict):
        for key, item in value.items():
            yield from nodes(item, path + (key,))
    elif isinstance(value, list):
        for i, item in enumerate(value):
            yield from nodes(item, path + (i,))


def replaced(value, path, *new):
    """Copy with the node at path replaced, or deleted when no value is given."""
    value = copy.deepcopy(value)
    if not path:
        return new[0]
    parent = value
    for key in path[:-1]:
        parent = parent[key]
    if new:
        parent[path[-1]] = copy.deepcopy(new[0])
    else:
        del parent[path[-1]]
    return value


class Properties(unittest.TestCase):
    def setUp(self):
        self.rng = random.Random(f"{SEED}:{self.id().rpartition('.')[2]}")
        self.reached = set()

    def forall(self, make, check, cases):
        for trial in range(cases * SCALE):
            value = make(self.rng)
            try:
                check(value)
            except AssertionError:
                def fails(candidate):
                    try:
                        check(candidate)
                    except AssertionError:
                        return True
                    except Exception:  # A shrunk input no longer fits the generator's format.
                        return False
                    return False
                small = shrink(value, fails)
                try:
                    check(small)
                except AssertionError as error:
                    self.fail(f"seed={SEED} trial={trial} minimal input={small!r}\n{error}")
                raise


# ---------------------------------------------------- routes: model and formats

TUNNEL, WIRED, WIFI, VIRTUAL, LOOP, OTHER = (
    "tunnel_candidate", "wired_or_wifi_candidate", "wifi_candidate",
    "virtual_or_bridge", "loopback", "other_or_unknown")
# name: (iproute2 link kind, class with metadata, class from the name alone)
LINUX = {
    "tun0": ("tun", TUNNEL, TUNNEL), "my-" + SECRET: ("wireguard", TUNNEL, OTHER),
    "Meta": ("tun", TUNNEL, TUNNEL), "wg-" + SECRET: ("wireguard", TUNNEL, TUNNEL),
    "eth7": ("wireguard", TUNNEL, WIRED), "tun9": ("veth", VIRTUAL, TUNNEL),
    "utun3": ("bridge", VIRTUAL, TUNNEL), "br-lan": ("bridge", VIRTUAL, VIRTUAL),
    "eth0": (None, WIRED, WIRED), "enp3s0": (None, WIRED, WIRED), "wlan0": (None, WIFI, WIFI),
    "lo": (None, LOOP, LOOP), "usb0": (None, OTHER, OTHER), "wwan0": (None, OTHER, OTHER),
}
MAC = {"utun4": TUNNEL, "utun11": TUNNEL, "ppp0": TUNNEL, "en0": WIRED, "en7": WIRED,
       "lo0": LOOP, "bridge100": OTHER, "feth1": OTHER}
ZERO = "0" * 32
# semantic destination: iproute2, netstat, /proc (destination, mask or length)
DESTINATIONS = {
    "ipv4": {"default": ("default", "default", ("00000000", "00000000")),
             "low": ("0.0.0.0/1", "0/1", ("00000000", "00000080")),
             "high": ("128.0.0.0/1", "128.0/1", ("00000080", "00000080")),
             "noise": ("10.8.0.0/16", "10.8/16", ("0000080A", "0000FFFF")),
             "noise2": ("0.0.0.0/2", "0/2", ("00000000", "000000C0"))},
    "ipv6": {"default": ("default", "default", (ZERO, "00")),
             "low": ("::/1", "::/1", (ZERO, "01")),
             "high": ("8000::/1", "8000::/1", ("8" + "0" * 31, "01")),
             "global": ("2000::/3", "2000::/3", ("2" + "0" * 31, "03")),
             "noise": ("fe80::/64", "fe80::%en0/64", ("fe80" + "0" * 28, "40")),
             "noise2": ("2000::/4", "2000::/4", ("2" + "0" * 31, "04"))},
}


def make_routes(source):
    """Rows as {dest, state, dev} with optional multipath hops (iproute2 only)."""
    names = list(MAC if source == "netstat" else LINUX)
    states = {"ip": ["up"] * 4 + ["linkdown", "dead", "blackhole", "unreachable", "local"],
              "proc": ["up"] * 4 + ["reject", "down"],
              "netstat": ["up"] * 4 + ["scoped", "reject", "blackhole", "down"]}[source]

    def table(rng, family):
        rows = []
        for _ in range(rng.randint(0, 5)):
            row = {"dest": rng.choice(list(DESTINATIONS[family]) + ["default"]),
                   "state": rng.choice(states), "dev": rng.choice(names)}
            if source == "ip" and rng.random() < .3:
                row["hops"] = [{"dev": rng.choice(names), "state": rng.choice(["up", "up", "linkdown", "dead"])}
                               for _ in range(rng.randint(1, 3))]
                row["state"] = rng.choice(["up", "up", "blackhole"])
            rows.append(row)
        return rows
    return lambda rng: {"source": source, "ipv4": table(rng, "ipv4"), "ipv6": table(rng, "ipv6")}


def active_devices(row):
    """None when the row cannot forward, otherwise the set of its live devices."""
    if row["state"] != "up":
        return None
    if "hops" in row:
        return {hop["dev"] for hop in row["hops"] if hop["state"] == "up"} or None
    return {row["dev"]}


def render_ip(rows, family):
    result = []
    for row in rows:
        item = {"dst": DESTINATIONS[family][row["dest"]][0], "flags": [], "table": "77"}
        if row["state"] in ("blackhole", "unreachable", "local"):
            item["type"] = row["state"]
        elif row["state"] != "up":
            item["flags"] = [row["state"]]
        if "hops" in row:
            item["nexthops"] = [{"gateway": "192.0.2.77", "dev": hop["dev"], "weight": 1,
                                 "flags": [] if hop["state"] == "up" else [hop["state"]]} for hop in row["hops"]]
        elif row["state"] != "blackhole":
            item.update(dev=row["dev"], gateway="192.0.2.77")
        result.append(item)
    return json.dumps(result)


def render_proc(rows, family):
    flags = {"up": 0x0003, "reject": 0x0201, "down": 0x0002}
    lines = ["Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT"] \
        if family == "ipv4" else []
    for row in rows:
        dest, mask = DESTINATIONS[family][row["dest"]][2]
        flag = flags[row["state"]]
        lines.append(f"{row['dev']}\t{dest}\t4D0200C0\t{flag:04X}\t0\t0\t100\t{mask}\t0\t0\t0   " if family == "ipv4"
                     else f"{dest} {mask} {ZERO} 00 {ZERO} 00000400 00000001 00000000 {flag:08x} {row['dev']:>8}")
    return "".join(line + "\n" for line in lines)


def render_netstat(rows, family, legacy=False):
    flags = {"up": "UGScg", "scoped": "UGScIg", "reject": "UGRS", "blackhole": "UGSB", "down": "GS"}
    extra = "  12  345 " if legacy else " "
    lines = ["Routing tables", "", "Internet:" if family == "ipv4" else "Internet6:",
             "Destination  Gateway  Flags " + ("Refs Use " if legacy else "") + "Netif Expire"]
    for row in rows:
        gateway = "192.0.2.77" if family == "ipv4" else "fe80::%" + row["dev"]
        lines.append(f"{DESTINATIONS[family][row['dest']][1]}  {gateway}  {flags[row['state']]}{extra}{row['dev']}  !")
    return "\n".join(lines) + "\n"


def device_class(source, name):
    return MAC[name] if source == "netstat" else LINUX[name][1 if source == "ip" else 2]


def collect_model(model, *, unreadable=(), legacy=False, resolvers=""):
    """Drive the real collector with the model rendered in the chosen OS format."""
    source = model["source"]

    def run(*args):
        if args[:4] == ("ip", "-j", "-details", "link"):
            return None if source != "ip" else json.dumps([
                {"ifname": name, "link_type": "loopback" if name == "lo" else "ether",
                 **({"linkinfo": {"info_kind": kind}} if kind else {})} for name, (kind, *_ ) in LINUX.items()])
        family = "ipv6" if "-6" in args or "inet6" in args else "ipv4"
        if family in unreadable or args[0] in ("resolvectl", "scutil"):
            return None
        if args[0] == "netstat":
            return render_netstat(model[family], family, legacy)
        if source != "ip":
            return None
        return render_ip([r for r in model[family] if r["dest"] == "default" or args[-1] != "default"], family)

    def read(path):
        if path == "/etc/resolv.conf":
            return resolvers
        family = "ipv6" if "ipv6" in path else "ipv4"
        return render_proc(model[family], family) if source == "proc" and family not in unreadable else None

    return net.collect("Darwin" if source == "netstat" else "Linux", read, run, lambda: False)


def checks_of(report):
    return {row["id"]: row for row in er.build_tri_state_summary(report)["checks"]}


class CollectorProperties(Properties):
    SOURCES = ("ip", "proc", "netstat")

    def test_every_route_format_reports_the_same_facts(self):
        """334f955: dead links, dead hops and reject routes are never forwarding candidates."""
        def check(model):
            for legacy in (False, True):
                seen = collect_model(model, legacy=legacy)
                for family in ("ipv4", "ipv6"):
                    for section, total, wanted in (
                        ("default_routes", "default_route_count", {"default"}),
                        ("split_tunnel_routes", "split_route_count", {"low", "high", "global"}),
                    ):
                        rows = [r for r in model[family] if r["dest"] in wanted]
                        live = [active_devices(r) for r in rows]
                        devices = set().union(*(d for d in live if d))
                        got = seen[section][family]
                        self.assertEqual(
                            (got["status"], got[total], got["forwarding_candidate_count"],
                             got["candidate_interface_types"]),
                            ("observed", len(rows), sum(d is not None for d in live),
                             Counter(device_class(model["source"], d) for d in devices)), (family, section))
                self.assertNotIn(SECRET, json.dumps(seen))
                self.assertNotIn("192.0.2.77", json.dumps(seen))
        for source in self.SOURCES:
            self.forall(make_routes(source), check, 300)

    def test_damaged_tables_are_unavailable_never_an_empty_table(self):
        """A cut-off or foreign table must not read as 'no IPv6 route', which looks safe."""
        def make(rng):
            source = rng.choice(self.SOURCES)
            model = make_routes(source)(rng)
            family = rng.choice(("ipv4", "ipv6"))
            model[family].append({"dest": "default", "state": "up", "dev": "en0" if source == "netstat" else "eth0"})
            text = {"ip": render_ip, "proc": render_proc, "netstat": render_netstat}[source](model[family], family)
            if source == "ip":
                text = rng.choice([text[:rng.randrange(len(text))], "{}", "[1]", "null", "Error: x", text + "x"])
            elif source == "proc":
                lines = text.splitlines()
                keep = rng.randint(1, 7 if family == "ipv4" else 9)
                lines[-1] = " ".join(lines[-1].split()[:keep])
                # A cut inside the destination of a row cannot be told from another destination.
                text = "\n".join(lines)
            else:
                text = rng.choice([text[:text.index("Destination")], text.replace("Netif", "x"),
                                   "\n".join(text.splitlines()[:-1] + ["default 192.0.2.77 UGS"]), "", "Error"])
            return {"source": source, "family": family, "text": text}

        def check(case):
            source, family, text = case["source"], case["family"], case["text"]

            def run(*args):
                right = {"ip": ("-4", "-6"), "netstat": ("inet", "inet6")}.get(source, ("", ""))[family == "ipv6"]
                return text if source != "proc" and right in args else None
            seen = net.collect("Darwin" if source == "netstat" else "Linux",
                               lambda path: text if source == "proc" and ("ipv6" in path) == (family == "ipv6") else None,
                               run, lambda: False)
            for section in ("default_routes", "split_tunnel_routes"):
                self.assertEqual(seen[section][family], {"status": "unavailable"}, section)
            row = checks_of({"platform": "x", "network": {"status": "collected", "data": seen}})
            self.assertEqual(row["routing_and_ipv6_surface"]["status"], "unknown")
        self.forall(make, check, 200)

    def test_routing_verdict_follows_the_collected_routes(self):
        """db8187e: the report understands what the collector writes, in every format.

        A readable table with a non-tunnel IPv6 default and no IPv6 tunnel is a gap. So is
        a readable IPv4 table without a tunnel. Nothing here may ever be a pass.
        """
        def make(rng):
            model = make_routes(rng.choice(self.SOURCES))(rng)
            if rng.random() < .03:  # macOS: tunnel split routes next to the native IPv6 default.
                split = rng.sample(["low", "high", "global"], rng.randint(1, 3))
                model = {"source": "netstat", "ipv4": [{"dest": "default", "state": "up", "dev": "utun4"}],
                         "ipv6": [{"dest": "default", "state": "up", "dev": "en0"}]
                         + [{"dest": dest, "state": "up", "dev": "utun4"} for dest in split]}
            elif rng.random() < .4:  # Mostly healthy tables, so the coverage rules decide.
                mac = rng.random() < .7
                model = {"source": "netstat" if mac else "ip", **{family: [
                    {"dest": dest, "state": rng.choice(("up", "up", "up", "scoped" if mac else "linkdown")),
                     "dev": ("utun4" if mac else "tun0") if rng.random() < .7 else ("en0" if mac else "eth0")}
                    for dest in rng.sample(list(DESTINATIONS[family]), rng.randint(1, 3))]
                    for family in ("ipv4", "ipv6")}}
            model["unreadable"] = [f for f in ("ipv4", "ipv6") if rng.random() < .12]
            return model

        claims = ("没有看到可用的 IPv6 默认路由", "都在疑似隧道网卡上", "已覆盖全部公网地址",
                  "没有核实策略路由的优先级")

        def check(model):
            seen = collect_model(model, unreadable=model["unreadable"])
            kinds = {}
            for family in ("ipv4", "ipv6"):
                live = [active_devices(r) for r in model[family] if not r["dest"].startswith("noise")]
                kinds[family] = None if family in model["unreadable"] else {
                    device_class(model["source"], d) for group in live if group for d in group}
            row = checks_of({"platform": "x", "network": {"status": "collected", "data": seen}})[
                "routing_and_ipv6_surface"]
            v4, v6, status, text = kinds["ipv4"], kinds["ipv6"], row["status"], row["detail"]
            self.reached.update(claim for claim in claims if claim in text)
            self.assertIn(status, ("gap", "unknown"))
            if v4 is None or OTHER in v4:
                self.assertEqual(status, "unknown", text)
                return
            exposed = v6 is not None and OTHER not in v6 and bool(v6 - {TUNNEL})
            if TUNNEL not in v4 or (exposed and TUNNEL not in v6):
                self.assertEqual(status, "gap", text)
            elif status == "gap":
                self.assertTrue(exposed, text)
            # Reassuring wording needs the matching facts.
            if claims[0] in text:
                self.assertEqual(v6, set())
            if claims[1] in text:
                self.assertEqual(v6, {TUNNEL})
            if claims[3] in text:  # The best verdict: IPv4 has a tunnel default, or both halves (macOS).
                by_tunnel = {r["dest"] for r in model["ipv4"] if any(
                    device_class(model["source"], d) == TUNNEL for d in active_devices(r) or ())}
                halves = model["source"] == "netstat" and {"low", "high"} <= by_tunnel
                self.assertTrue(halves or "default" in by_tunnel and v4 == {TUNNEL}, by_tunnel)
            if claims[2] in text:
                by_tunnel = {r["dest"] for r in model["ipv6"] if r["state"] == "up" and MAC[r["dev"]] == TUNNEL}
                self.assertTrue(by_tunnel & {"low", "global"}, by_tunnel)
        self.forall(make, check, 2000)
        self.assertEqual(self.reached, set(claims))  # Otherwise the checks above never ran.

    def test_contradictory_saved_routes_never_reassure(self):
        """Counts and types that cannot describe one table must drop the reassuring wording."""
        up = {"state": "up", "dest": "default"}
        healthy, linux = (collect_model({"source": source, "ipv4": [dict(up, dev=dev)], "ipv6": [dict(up, dev=dev)]})
                          for source, dev in (("netstat", "utun4"), ("ip", "tun0")))
        no_ipv6 = collect_model({"source": "ip", "ipv4": [dict(up, dev="tun0")], "ipv6": []}, unreadable=("ipv6",))
        for section in ("default_routes", "split_tunnel_routes"):
            no_ipv6[section]["ipv6"]["reason"] = "address_family_unsupported"

        def detail(data):
            row = checks_of({"platform": "x", "network": {"status": "collected", "data": data}})
            return row["routing_and_ipv6_surface"]["detail"]
        for data, claim in ((healthy, "都在疑似隧道网卡上"), (linux, "都在疑似隧道网卡上"), (no_ipv6, "当前内核不支持 IPv6")):
            self.assertIn(claim, detail(data))
        routes = collect_model({"source": "ip", "ipv4": [], "ipv6": [dict(up, dest="global", dev="eth0")]})
        contradiction = replaced(no_ipv6, ("split_tunnel_routes", "ipv6"), routes["split_tunnel_routes"]["ipv6"])
        self.assertNotIn("当前内核不支持 IPv6", detail(contradiction))
        for section, total in (("default_routes", "default_route_count"), ("split_tunnel_routes", "split_route_count")):
            for family in ("ipv4", "ipv6"):
                path = (section, family)
                old = healthy[section][family]
                live = old["forwarding_candidate_count"]
                for change in ({total: live - 1}, {total: None}, {"forwarding_candidate_count": live + 1},
                               {"interface_scoped_route_count": old[total] - live + 1},
                               {"interface_scoped_route_count": -1}, {"interface_scoped_route_count": True},
                               {"candidate_interface_types": {} if live else {"tunnel_candidate": 1}},
                               {"candidate_interface_types": {"tunnel_candidate": -1}},
                               {"candidate_interface_types": {"new_kind": 1}}, {"status": "unavailable"}):
                    for base in (healthy, linux):
                        damaged = replaced(base, path, dict(base[section][family], **change))
                        with self.subTest(platform=base["platform"], section=section, family=family, change=change):
                            self.assertNotIn("都在疑似隧道网卡上", detail(damaged))

    def test_every_resolver_in_scutil_and_resolv_conf_is_counted(self):
        def check(case):
            ips = [f"{'1.1.1' if n % 2 else '10.0.0'}.{n}" for n in case["hosts"]]
            mac = "DNS configuration\n\nresolver #1\n" + "".join(
                f"  nameserver[{i}] : {ip}\n" for i, ip in enumerate(ips)) + "  flags    : Request A records\n"
            linux = "# nameserver 9.9.9.9\nsearch x\n" + "".join(f"nameserver {ip}\n" for ip in ips)
            for system in ("Darwin", "Linux"):
                got = net.collect(system, lambda path: linux if path == "/etc/resolv.conf" else None,
                                  lambda *a: mac if a == ("scutil", "--dns") else None, lambda: False)
                self.assertEqual(got["dns_configuration"]["resolver_address_types"], Counter(
                    "global_address" if ip.startswith("1.1") else "other_address" for ip in set(ips)), system)
        self.forall(lambda rng: {"hosts": [rng.randint(1, 250) for _ in range(rng.randint(0, 12))]}, check, 60)

    def test_an_oversized_proc_table_is_unread_instead_of_cut(self):
        with tempfile.TemporaryDirectory() as folder, patch.object(net, "MAX_TEXT", 64):
            path = Path(folder) / "route"
            for size in (63, 64, 65, 200):
                path.write_text("x" * size, encoding="utf-8")
                self.assertEqual(net.read_local_file(path), "x" * size if size <= 64 else None, size)

    def test_resolver_count_survives_every_decoration(self):
        """Ports, zones, brackets, server names and wrapping never add or lose a resolver."""
        pool = {"1.1.1.1": "global_address", "8.8.8.8": "global_address", "127.0.0.53": "loopback",
                "10.0.0.1": "other_address", "169.254.3.4": "link_local", "::1": "loopback",
                "fe80::1": "link_local", "fd00::53": "other_address", "2606:4700:4700::1111": "global_address"}

        def make(rng):
            rows = []
            for _ in range(rng.randint(0, 6)):
                ip = rng.choice(list(pool))
                port = f":{rng.choice((1, 53, 853, 65535))}" if rng.random() < .4 else ""
                text = f"[{ip}]{port}" if ":" in ip and port else ip + port
                text += "%" + rng.choice(("2", "eth0")) if rng.random() < .3 else ""
                text += "#" + SECRET + ".example" if rng.random() < .3 else ""
                rows.append([ip, text, rng.choice((" ", "\n    "))])
            return {"rows": rows, "split": rng.randint(0, 6)}

        def check(case):
            first, second = case["rows"][:case["split"]], case["rows"][case["split"]:]
            body = "".join(f"{head}:{''.join(gap + text for _, text, gap in part)}\n" for head, part in
                           (("Global", first), ("Link 2 (eth0)", second)))
            got = net.collect("Linux", lambda _: None, lambda *a: body if a[0] == "resolvectl" else None,
                              lambda: False)["dns_configuration"]
            ips = {ip for ip, *_ in case["rows"]}
            self.assertEqual(got["source"], "systemd_resolved")
            self.assertEqual(got["configured_resolver_count"], len(ips))
            self.assertEqual(got["resolver_address_types"], Counter(pool[ip] for ip in ips))
            self.assertNotIn(SECRET, json.dumps(got))
        self.forall(make, check, 300)

    def test_bad_ports_and_text_are_not_resolvers(self):
        good = ("1.1.1.1", "::1", "fe80::1")
        for _ in range(300 * SCALE):
            ip = self.rng.choice(good)
            port = self.rng.choice(("0", "65536", "-1", "+53", "", "5 3", "٥٣", "99999999999", "x"))
            text = f"[{ip}]:{port}" if ":" in ip else f"{ip}:{port}"
            value = self.rng.choice((text, ip[:-1] + "g", "[" + ip, "", "nameserver", "1.1.1.1.1"))
            self.assertIsNone(net._parse_resolver_ip(value), f"seed={SEED} {value!r}")


# ------------------------------------------------------------- Wi-Fi and tunnel

def observe(system, replies, what):
    """Run a real observer against canned tool output. Unexpected tools fail."""
    def read(name, *args):
        return replies[(name.rpartition("\\")[2], *args[:1])]
    wifi._linux_uses_iw.cache_clear()
    try:
        with patch.object(wifi.platform, "system", return_value=system), patch.object(wifi, "_read", side_effect=read), \
                patch.object(wifi.shutil, "which", return_value="/usr/sbin/iw" if ("iw", "dev") in replies else None), \
                patch.object(wifi, "_entry_reader", side_effect=OSError):
            return what()
    finally:
        wifi._linux_uses_iw.cache_clear()


def render_wifi(tool, links, end):
    """links: [name, connected] per radio."""
    if tool == "netsh":
        text = "There is 1 interface on the system:" + end
        for name, on in links:
            text += f"{end}    Name                   : WLAN{end}    State                  : x{end}"
            if on:
                text += f"    SSID                   : {name}{end}    AP BSSID               : 02:00:00:00:00:01{end}"
            text += f"    Profile                : {name}{end}"
        return "Windows", {("netsh.exe", "wlan"): text.encode()}
    if tool == "airport":
        name, on = links[0]
        ports = f"{end}Hardware Port: Ethernet{end}Device: en5{end}{end}" + "".join(
            f"Hardware Port: Wi-Fi{end}Device: en{i}{end}Ethernet Address: 02:00:00:00:00:01{end}{end}"
            for i, _ in enumerate(links))
        reply = f"Current Wi-Fi Network: {name}{end}" if on else f"You are not associated with an AirPort network.{end}"
        return "Darwin", {("networksetup", "-listallhardwareports"): ports.encode(),
                          ("networksetup", "-getairportnetwork"): reply.encode()}
    if tool == "iw":
        text = f"phy#0{end}\tUnnamed/non-netdev interface{end}\t\twdev 0x2{end}\t\ttype P2P-device{end}"
        for i, (name, on) in enumerate(links):
            text += f"\tInterface wlan{i}{end}\t\tifindex {i}{end}" + (f"\t\tssid {name}{end}" if on else "")
            text += f"\t\ttype managed{end}"
        text += f"\tInterface ap0{end}\t\tssid own-hotspot{end}\t\ttype AP{end}"
        return "Linux", {("iw", "dev"): text.encode()}
    rows = "".join(f"{'yes' if on else 'no'}:{name}{end}" for name, on in links)
    return "Linux", {("nmcli", "-t"): (rows + f"no:neighbour{end}").encode()}


class LinkProperties(Properties):
    NAMES = ("Home", "Home 5G", "home", "SSID : x", "yes:no", "咖啡厅", "type managed", SECRET, "a", "Interface", "Caf?")
    HIDDEN = ("", "--", "<redacted>", "<hidden>", "(null)", "<unknown ssid>", "<REDACTED>")

    def test_wifi_token_needs_exactly_one_visible_network(self):
        def make(rng):
            tool = rng.choice(("netsh", "airport", "iw", "nmcli"))
            return {"tool": tool, "end": "\r\n" if tool == "netsh" else "\n",
                    "links": [[rng.choice(self.NAMES + self.HIDDEN), rng.random() < .8]
                              for _ in range(rng.choice((1, 1, 1, 2, 3)))]}

        def token(case):
            return observe(*render_wifi(case["tool"], case["links"], case["end"]), wifi.observe_wifi)

        def check(case):
            links = case["links"]
            if not links:
                return
            visible = [name for name, on in links if on]
            usable = len(visible) == 1 and visible[0] not in self.HIDDEN
            if case["tool"] == "netsh":  # netsh prints '?' for letters it cannot show.
                usable = usable and "?" not in visible[0]
            if case["tool"] == "airport":  # Two radios are ambiguous even when one is idle.
                usable = usable and len(links) == 1
            got = token(case)
            if not usable:
                self.assertIsNone(got)
                return
            self.assertRegex(got or "", r"\A[0-9a-f]{32}\Z")
            self.assertEqual(got, token(case))
            for other in self.NAMES[:-1]:
                renamed = dict(case, links=[[other if on else n, on] for n, on in links])
                self.assertEqual(token(renamed) == got, other == visible[0], other)
        self.forall(make, check, 250)

    # kind: link is a tunnel, a physical network card or something else
    CARDS = {"Linux": {"tun0": "t", "wg1": "t", "corp": "t", "eth0": "p", "wlan0": "p", "lo": "o", "docker0": "o"},
             "Darwin": {"utun0": "t", "utun9": "t", "ipsec0": "t", "en0": "p", "en5": "p", "lo0": "o", "awdl0": "o"}}

    @staticmethod
    def render_links(system, cards):
        if system == "Linux":
            kinds = {"tun0": "tun", "wg1": "wireguard", "corp": "wireguard", "docker0": "bridge"}
            return {("ip", "-j"): json.dumps([{
                "ifindex": i, "ifname": name, "link_type": "ether",
                "flags": {"up": ["UP", "LOWER_UP"], "stalled": ["NO-CARRIER", "UP"], "nolower": ["UP"],
                          "dormant": ["UP", "LOWER_UP"], "down": []}[state],
                "operstate": {"up": "UNKNOWN" if kinds.get(name) else "UP", "stalled": "DOWN", "down": "DOWN",
                              "nolower": "UNKNOWN", "dormant": "DORMANT"}[state],
                **({"linkinfo": {"info_kind": kinds[name]}} if name in kinds else {}),
            } for i, (name, state) in enumerate(cards, 1)]).encode()}
        flags = {"up": "8863<UP,BROADCAST,RUNNING>", "stalled": "8003<UP,BROADCAST>", "down": "8010<MULTICAST>"}
        return {("ifconfig", "-a"): "".join(
            f"{name}: flags={flags[state]} mtu 1500\n\tether 02:00:00:00:00:01\n"
            f"\tstatus: {'active' if state == 'up' else 'inactive'}\n" for name, state in cards).encode()}

    def test_tunnel_state_matches_the_cards(self):
        """True needs a running tunnel, False needs a working card, a stalled tunnel is unknown."""
        def make(rng):
            system = rng.choice(list(self.CARDS))
            names = rng.sample(list(self.CARDS[system]), rng.randint(0, 5))
            states = ("up", "up", "up", "down", "stalled") + (("nolower", "dormant") if system == "Linux" else ())
            return {"system": system, "cards": [[n, rng.choice(states)] for n in names]}

        def check(case):
            kind = self.CARDS[case["system"]]
            tunnels = [s for n, s in case["cards"] if kind[n] == "t"]
            expected = (None if set(tunnels) - {"up", "down"} else True if "up" in tunnels
                        else False if ["p", "up"] in [[kind[n], s] for n, s in case["cards"]] else None)
            replies = self.render_links(case["system"], case["cards"])
            self.assertIs(observe(case["system"], replies, wifi.observe_tunnel), expected)
        self.forall(make, check, 300)

    def test_tunnel_token_changes_with_the_set_and_not_with_the_order(self):
        names = {"Linux": ("tun0", "wg1", "corp"), "Darwin": ("utun0", "utun9", "ipsec0")}

        def make(rng):
            system = rng.choice(list(names))
            return {"system": system, "tunnels": [[n, rng.randint(1, 9)] for n in rng.sample(
                names[system], rng.randint(1, 3))]}

        def check(case):
            system, tunnels = case["system"], case["tunnels"]

            def token(rows):
                replies = self.render_links(system, [(name, "up") for name, _ in rows])
                if system == "Linux":
                    (key, data), = replies.items()
                    replies = {key: json.dumps([dict(card, ifindex=row[1])
                                                for card, row in zip(json.loads(data), rows)]).encode()}
                return observe(system, replies, wifi.observe_tunnel_token)
            full = token(tunnels)
            self.assertEqual(full, token(tunnels[::-1]))
            for i, (name, index) in enumerate(tunnels):
                self.assertNotEqual(full, token(tunnels[:i] + tunnels[i + 1:]), name)
                self.assertNotEqual(full, token(tunnels[:i] + [["wg1" if system == "Linux" else "utun7", 30]]
                                                + tunnels[i + 1:]), name)  # Same number, another tunnel.
                if system == "Linux":  # A tunnel created again under the same name is another tunnel.
                    self.assertNotEqual(full, token(tunnels[:i] + [[name, index + 20]] + tunnels[i + 1:]), name)
        self.forall(make, check, 60)

    def test_windows_native_cards_follow_the_same_rules(self):
        """Hardware cards prove a link, tunnels are known by either name, odd states are unknown."""
        labels = {"t": (("Meta", ""), ("x", "Wintun Userspace Tunnel"), ("wg0", "")),
                  "p": (("WLAN", "Intel Wi-Fi"), ("Meta", "hardware card")), "o": (("vEthernet", "Hyper-V"),)}

        def make(rng):
            return [[kind, list(rng.choice(labels[kind])), rng.choice((1, 1, 1, 2, 2, 6, 7, 3, 4, 5))]
                    for kind in rng.choices("ttppo", k=rng.randint(0, 4))]

        def check(cards):
            def fill(level, row):
                kind, names, row.oper_status = cards[row.index - 1]
                row.flags, row.guid[0] = kind == "p", row.index
                for field, value in zip((row.alias, row.description), names):
                    field[:len(value)] = [ord(c) for c in value]
                return 0
            with patch.object(wifi.platform, "system", return_value="Windows"), \
                    patch.object(wifi, "_entry_reader", return_value=fill), patch.object(wifi, "_read", return_value=None), \
                    patch.object(wifi.socket, "if_nameindex", return_value=[(i, "") for i in range(1, len(cards) + 1)]):
                got = wifi.observe_tunnel()
            tunnels = {state for kind, _, state in cards if kind == "t"}
            self.assertIs(got, None if tunnels & {3, 4, 5} else True if 1 in tunnels
                          else False if any(kind == "p" and state == 1 for kind, _, state in cards) else None)
        self.forall(make, check, 200)

    def test_cut_or_foreign_link_lists_are_unobserved(self):
        for _ in range(200 * SCALE):
            system = self.rng.choice(("Linux", "Darwin"))
            physical = "eth0" if system == "Linux" else "en0"
            replies = self.render_links(system, [(physical, "up"), ("tun0" if system == "Linux" else "utun0", "up")])
            (key, data), = replies.items()
            if system == "Linux":
                data = data[:self.rng.randrange(len(data))]
            else:  # Cut inside the flags of a card.
                start = self.rng.choice([m.end() for m in re.finditer(rb"(?m)^\w+: flags=", data)])
                data = data[:start + self.rng.randint(0, 20)]
            with self.subTest(seed=SEED, data=data):
                self.assertIsNone(observe(system, {key: data}, wifi.observe_tunnel))


# --------------------------------------------------------------- verdict table

def good_report():
    """Every check that can pass from static and drill evidence passes here."""
    tls, denied = dict.fromkeys(("ipv4", "ipv6"), "tls"), dict.fromkeys(("ipv4", "ipv6"), "denied")
    return {
        "schemaVersion": 2, "platform": "Windows", "generatedAtUtc": "2026-01-01T00:00:00Z",
        "network": {"status": "collected", "data": {
            "Routing": {"ActiveStore": "observed", "Interfaces": "observed", "Candidates": [
                {"DestinationPrefix": "0.0.0.0/0", "AddressFamily": "IPv4", "InterfaceIndex": 3,
                 "InterfaceState": "Connected"}]},
            "Dns": {"AdapterResolvers": "unavailable"}, "Firewall": {"ActiveStore": "unavailable"}}},
        "clientBoundary": {"status": "collected", "data": {
            "localClientFootprints": dict.fromkeys(er.CLI_FOOTPRINTS + er.DESKTOP_FOOTPRINTS
                                                   + ("claudeProjectSettingsPresent",), False),
            "cliSettingsReadState": "absent",
            "cliSettingsSources": dict.fromkeys(("user", "project", "projectLocal"), "absent"),
            "cliAntiTelemetryFlags": {k + "_enabled": False for k in boundary_audit.AUDITED_ENV_KEYS},
            "cliAntiTelemetryUndetermined": [], "cliPrivacyProjectComparison": None,
            "cliPrivacyControls": dict.fromkeys(boundary_audit.CORE_CONTROLS, False),
            "localMcpBridges": {"claudeDesktopMcpServerCount": 0, "claudeDesktopMcpUnreadableConfigCount": 0,
                                "claudeCliMcpServerCount": 0, "claudeCliMcpUnreadableConfigCount": 0,
                                "projectMcpConfigInspected": True}}},
        "claudeLocalData": {"status": "collected", "data": {"files": 2, "bytes": 9, "unsafe_or_unavailable": 0}},
        "liveNetwork": {"schema": 1, "baseline": tls, "wifi": {"changed": True, "before": tls, "after": tls},
                        "disconnect": {"connected": True, "down": True, "restored": True, "before": tls,
                                       "after": tls, "attempts": [denied, denied]}},
    }


BOUNDARY = ("clientBoundary", "data")
# Evidence each green verdict rests on. Damaging any one of these must remove the green.
EVIDENCE = {
    "network_collector": [("network",), ("network", "status"), ("network", "data"),
                          ("network", "data", "Routing"), ("network", "data", "Routing", "ActiveStore")],
    "host_client_boundary": [("clientBoundary",), BOUNDARY, BOUNDARY + ("localClientFootprints",)]
    + [BOUNDARY + ("localClientFootprints", k) for k in er.CLI_FOOTPRINTS + er.DESKTOP_FOOTPRINTS],
    "cli_anti_telemetry_switches": [
        BOUNDARY + (k,) for k in ("cliAntiTelemetryFlags", "cliPrivacyControls", "cliSettingsSources")]
    + [BOUNDARY + ("localClientFootprints", k) for k in er.CLI_FOOTPRINTS]
    + [BOUNDARY + ("cliSettingsSources", k) for k in ("user", "project", "projectLocal")]
    + [BOUNDARY + ("cliPrivacyControls", k) for k in boundary_audit.CORE_CONTROLS]
    + [BOUNDARY + ("cliAntiTelemetryFlags", k + "_enabled") for k in boundary_audit.REQUIRED_ENV_KEYS],
    "local_mcp_host_bridges": [BOUNDARY + ("localMcpBridges",)] + [BOUNDARY + ("localMcpBridges", k) for k in (
        "claudeDesktopMcpServerCount", "claudeDesktopMcpUnreadableConfigCount", "claudeCliMcpServerCount",
        "claudeCliMcpUnreadableConfigCount", "projectMcpConfigInspected")],
    "claude_local_data_audit": [("claudeLocalData",), ("claudeLocalData", "status"), ("claudeLocalData", "data")]
    + [("claudeLocalData", "data", k) for k in ("files", "bytes", "unsafe_or_unavailable")],
    "live_dns": [("liveNetwork",), ("liveNetwork", "schema"), ("liveNetwork", "baseline"),
                 ("liveNetwork", "baseline", "ipv4")],
    "live_ipv6": [("liveNetwork", "schema"), ("liveNetwork", "baseline"), ("liveNetwork", "baseline", "ipv6")],
    "live_wifi": [("liveNetwork", "wifi") + p for p in ((), ("changed",), ("before",), ("after",), ("after", "ipv6"))],
    "live_disconnect": [("liveNetwork", "disconnect") + p for p in (
        (), ("connected",), ("down",), ("restored",), ("before",), ("after",), ("attempts",),
        ("attempts", 0), ("attempts", 1, "ipv6"))],
}


def same(a, b):
    return type(a) is type(b) and a == b


class VerdictProperties(Properties):
    def test_missing_or_damaged_evidence_never_passes(self):
        """4806981, 59419e0, 334f955: sweep every green verdict over every kind of damage.

        docs/CLIENT-BOUNDARY-AND-LEAK-REPORT.md: unknown means insufficient evidence.
        """
        base = good_report()
        self.assertEqual({k for k, r in checks_of(base).items() if r["status"] == "pass"}, set(EVIDENCE))
        judged = refused = 0
        for check, paths in EVIDENCE.items():
            for path in paths:
                old = base
                for key in path:
                    old = old[key]
                for new in ((), *((junk,) for junk in JUNK)):
                    if new and (same(new[0], old) or path[-1] in ("files", "bytes") and type(new[0]) is int
                                and new[0] >= 0):
                        continue
                    with self.subTest(seed=SEED, check=check, path=path, new=new):
                        try:
                            got = checks_of(replaced(base, path, *new))[check]["status"]
                        except (AttributeError, TypeError, ValueError):
                            refused += 1  # main() turns these into a one-line usage error, see below.
                            continue
                        judged += 1
                        self.assertNotEqual(got, "pass")
        self.assertGreater(judged, 20 * refused)  # An evaluator that always raises proves nothing.

    def test_project_settings_without_user_files_are_not_an_absent_client(self):
        for source in ("project", "projectLocal"):
            report = good_report()
            report["clientBoundary"]["data"]["cliSettingsSources"][source] = "read"
            report["clientBoundary"]["data"]["localClientFootprints"]["claudeProjectSettingsPresent"] = True
            self.assertNotEqual(checks_of(report)["cli_anti_telemetry_switches"]["status"], "pass", source)

    def test_mcp_flags_that_contradict_the_counts_never_pass(self):
        for prefix in ("claudeDesktopMcp", "claudeCliMcp"):
            for flag in JUNK:
                path = BOUNDARY + ("localMcpBridges", prefix + "Configured")
                got = checks_of(replaced(good_report(), path, flag))["local_mcp_host_bridges"]["status"]
                with self.subTest(prefix=prefix, flag=flag):
                    self.assertEqual(got, "pass" if flag is False else "unknown")

    def test_zero_files_cannot_hold_bytes(self):
        """59419e0: an impossible inventory is not a completed one."""
        def check(data):
            got = checks_of({"claudeLocalData": {"status": "collected", "data": data}})["claude_local_data_audit"]
            values = [data.get(k) for k in ("files", "bytes", "unsafe_or_unavailable")]
            possible = all(type(v) is int and v >= 0 for v in values) and values[2] == 0 and (values[0] or not values[1])
            self.assertEqual(got["status"], "pass" if possible else "unknown")
        self.forall(lambda rng: {k: rng.choice((0, 0, 1, 7, 2**70, True, None)) for k in
                                 ("files", "bytes", "unsafe_or_unavailable")}, check, 200)

    def test_windows_static_evidence_never_passes_and_gaps_need_a_fact(self):
        states = ("Connected", "Connected", "Disconnected", None, "1")
        prefixes = ("0.0.0.0/0", "0.0.0.0/1", "::/0", "::/1", "8000::/1", "10.0.0.0/8")

        def make(rng):
            counts, actions = ((0, 1, 1), ("Block", "Block", "Block", "Allow", "NotConfigured")) if rng.random() < .5 \
                else ((0, 0, 1, 1, 2, None, True, -1, "1"), ("Block", "Block", "Allow", "NotConfigured", None))

            def count():
                return rng.choice(counts)
            names = rng.choice((["Domain", "Private", "Public"],
                                [rng.choice(("Domain", "Private", "Public", "x")) for _ in range(rng.randint(0, 4))]))
            return {
                "Routing": {"ActiveStore": rng.choice(("observed", "observed", "unavailable")),
                            "Interfaces": rng.choice(("observed", "observed", "unavailable")),
                            "Candidates": [{"AddressFamily": rng.choice(("IPv4", "IPv4", "IPv6", "2")),
                                            "DestinationPrefix": rng.choice(prefixes),
                                            "InterfaceState": rng.choice(states)} for _ in range(rng.randint(0, 3))]},
                "Dns": {"AdapterResolvers": "observed", "SystemRegistrations": rng.choice(("observed", "unavailable")),
                        "Interfaces": [{"InterfaceIndex": rng.choice((1, 2, 3, None)),
                                        "AddressFamily": rng.choice(("IPv4", "IPv6", None)),
                                        "ResolverCount": count(), "RegisteredDohCount": count(),
                                        "AutoUpgradeCount": count(), "AutoUpgradeWithFallback": count()}
                                       for _ in range(rng.choice((1, 1, 2, 3)))] if rng.random() < .7 else [
                            {"InterfaceIndex": rng.choice((1, 2)), "AddressFamily": rng.choice(("IPv4", "IPv6")),
                             "ResolverCount": n, "RegisteredDohCount": n, "AutoUpgradeCount": n,
                             "AutoUpgradeWithFallback": 0}  # Healthy or empty cards, sometimes listed twice.
                            for n in rng.choices((0, 0, 1, 2), k=rng.randint(1, 3))]},
                "Firewall": {"ActiveStore": "observed", "Profiles": [
                    {"Profile": name, "Enabled": rng.choice(("True", "True", "True", True, "False", None)),
                     "DefaultOutboundAction": rng.choice(actions)} for name in names]},
            }

        claims = ("都登记了", "没有看到网卡配置了 DNS", "默认拦截程序联网")

        def check(data):
            rows = checks_of({"platform": "Windows", "network": {"status": "collected", "data": data}})
            routing, dns, firewall = (rows[k] for k in (
                "routing_and_ipv6_surface", "system_dns_observations", "firewall_and_fail_closed"))
            self.assertNotIn("pass", (routing["status"], dns["status"], firewall["status"]))
            live = [r for r in data["Routing"]["Candidates"] if r["InterfaceState"] != "Disconnected"]
            if routing["status"] == "gap":  # The only claim is "no usable default route".
                self.assertEqual((data["Routing"]["ActiveStore"], data["Routing"]["Interfaces"], live),
                                 ("observed", "observed", []))
            strict = [r for r in data["Dns"]["Interfaces"] if [type(v) for v in r.values()][2:] == [int] * 4
                      and r["ResolverCount"] == r["RegisteredDohCount"] == r["AutoUpgradeCount"] > 0
                      and r["AutoUpgradeWithFallback"] == 0]
            empty = [r for r in data["Dns"]["Interfaces"] if all(same(r[k], 0) for k in list(r)[2:])]
            self.reached.update(c for c in claims if c in dns["detail"] + firewall["detail"])
            if claims[0] in dns["detail"]:
                self.assertEqual(len(strict) + len(empty), len(data["Dns"]["Interfaces"]))
                self.assertTrue(strict)
                cards = [(r["InterfaceIndex"], r["AddressFamily"]) for r in data["Dns"]["Interfaces"]]
                self.assertEqual(len(set(cards)), len(cards))  # Repeated cards contradict each other.
                self.assertFalse(any(None in card for card in cards))
            if claims[1] in dns["detail"]:
                self.assertEqual(len(empty), len(data["Dns"]["Interfaces"]))
            # Any explicit gap survives conflicting rows, regardless of order.
            profiles = data["Firewall"]["Profiles"]
            names = {"Domain", "Private", "Public"}
            open_ = [r for r in profiles if r["Profile"] in names and (r["Enabled"] in (False, "False")
                     or r["Enabled"] in (True, "True") and r["DefaultOutboundAction"] == "Allow")]
            self.assertEqual(firewall["status"], "gap" if open_ else "unknown")
            if claims[2] in firewall["detail"]:
                self.assertEqual(len(profiles), 3)
                self.assertEqual({r["Profile"] for r in profiles}, names)
                self.assertTrue(all(r["Enabled"] in (True, "True") and r["DefaultOutboundAction"] == "Block"
                                    for r in profiles))
        self.forall(make, check, 3000)
        self.assertEqual(self.reached, set(claims))  # Otherwise the checks above never ran.

    def test_collector_pass_needs_one_observed_subsystem(self):
        """db8187e: a collector that ran but read nothing is not 'collected'."""
        def check(states):
            data = (collect_model({"source": "ip", "ipv4": [], "ipv6": []},
                                  unreadable=[f for f in ("ipv4", "ipv6") if not states[f]],
                                  resolvers="nameserver 1.1.1.1" if states["dns"] else None) if states["unix"] else
                    {"Routing": {"ActiveStore": "observed" if states["ipv4"] else "unavailable"},
                     "Dns": {"AdapterResolvers": "observed" if states["ipv6"] else "unavailable"},
                     "Firewall": {"ActiveStore": "observed" if states["dns"] else "unavailable"}})
            got = checks_of({"platform": "x", "network": {"status": "collected", "data": data}})
            self.assertEqual(got["network_collector"]["status"],
                             "pass" if states["ipv4"] or states["ipv6"] or states["dns"] else "unknown")
        for bits in range(16):
            check({k: bool(bits >> i & 1) for i, k in enumerate(("unix", "ipv4", "ipv6", "dns"))})

    def test_summary_totals_always_add_up(self):
        def make(rng):
            report = good_report()
            for _ in range(rng.randint(0, 4)):
                path, _ = rng.choice([n for n in nodes(report) if n[0]])
                report = replaced(report, path, rng.choice(JUNK)) if rng.random() < .7 else replaced(report, path)
            return report

        def check(report):
            try:
                summary = er.build_tri_state_summary(report)
            except (AttributeError, TypeError, ValueError, OverflowError):
                refused.append(1)  # Accepted for malformed imports, main() reports it.
                return
            judged.append(1)
            rows = summary["checks"]
            self.assertEqual(sorted(r["id"] for r in rows), sorted(share_report.CHECK_LABELS_ZH))
            tally = Counter(r["status"] for r in rows)
            self.assertEqual(summary["counts"], {k: tally[k] for k in ("pass", "gap", "unknown")})
            self.assertEqual(sum(summary["evidenceTiers"].values()), len(rows))
            self.assertEqual(summary["blindSpots"], [r["id"] for r in rows if r["status"] == "unknown"])
        refused, judged = [], []
        self.forall(make, check, 400)
        self.assertGreater(len(judged), 4 * len(refused))


# ----------------------------------------------------- share page and file output

HOSTILE = (f"<script>{SECRET}</script>", f"\"'><img src=x onerror={SECRET}>", f"C:\\Users\\{SECRET}",
           f"{SECRET}@example.com", f"</style><b>{SECRET}", f"192.0.2.77 {SECRET}", "\u202e" + SECRET,
           share_report._SHARE_MARKER + share_report._SHARE_TITLE + SECRET)
SHARE_ROW = re.compile(r'<tr><th scope="row">([^<]+)</th><td><span class="(\w+)">([^<]+)</span></td><td>([^<]+)</td></tr>')
BASIS = {"联网实测", "未实测", "证据不足", "演练未完成", "解析超时", "无可测地址", "实测超时", "本机拒绝", "证书未验证",
         "连接未完成", "仍可连接", "记录不一致", "连续采样", "已取消", "需另行核实", "未检查项目", "本机观测", "静态检查"}


def share_rows(page):
    ids = {label: key for key, label in share_report.CHECK_LABELS_ZH.items()}
    return {ids[label]: (status, basis) for label, status, _, basis in SHARE_ROW.findall(page)}


def polluted(rng, report):
    """Add hostile text as unknown fields, values, rows and cached conclusions everywhere."""
    for path, value in list(nodes(report)):
        if isinstance(value, dict) and rng.random() < .5:
            value[rng.choice(HOSTILE)] = rng.choice(HOSTILE)
        elif isinstance(value, str) and rng.random() < .1 and path:
            report = replaced(report, path, rng.choice(HOSTILE))
    for key in ("kitVersion", "generatedAtUtc", "platform", "scope", "evidenceOrigin"):
        if rng.random() < .5:
            report[key] = rng.choice(HOSTILE)
    boundary = report.get("clientBoundary")
    if isinstance(boundary, dict) and isinstance(boundary.get("data"), dict):
        boundary["data"].update(boundaryNotes=[rng.choice(HOSTILE)],
                                hostEnvironment=dict.fromkeys(("timezoneName", "detectedLocale"), rng.choice(HOSTILE)))
    report["summary"] = {"counts": {"pass": 16}, "checks": [
        {"id": key, "title": SECRET, "status": "pass", "detail": rng.choice(HOSTILE), "evidenceTier": SECRET}
        for key in share_report.CHECK_LABELS_ZH]}
    return report


class ShareProperties(Properties):
    def test_share_page_is_fixed_words_whatever_the_report_contains(self):
        """Redaction. 4806981, 59419e0: cached conclusions never reach the page either."""
        def make(rng):
            report = good_report()
            for _ in range(rng.randint(0, 3)):
                report.pop(rng.choice(SECTIONS + ("liveNetwork",)), None)
            return polluted(rng, report)

        def check(report):
            real = {k: r["status"] for k, r in checks_of(report).items()}
            page = er.render_share_html(report)
            self.assertNotIn(SECRET, page)
            self.assertNotIn("192.0.2.77", page)
            rows = share_rows(page)
            self.assertEqual(set(rows), set(share_report.CHECK_LABELS_ZH))
            for key, (status, basis) in rows.items():
                self.assertIn(basis, BASIS)
                self.assertIn(status, (real[key], "unknown"), key)  # Never more certain than the report.
                if key in LIVE and basis in ("联网实测", "连续采样"):
                    self.assertEqual(status, "pass")
            totals = dict(re.findall(r'<li class="(\w+)"><strong>(\d+)</strong>', page))
            self.assertEqual({k: int(n) for k, n in totals.items()},
                             {k: sum(s == k for s, _ in rows.values()) for k in totals})
            # Everything except the rows, totals and history mark is one constant document.
            self.assertEqual(SHARE_ROW.sub("", re.sub(r"<strong>\d+</strong>", "", page)).replace(
                " · 历史记录复核，未在当前设备复测", ""), self.skeleton)
            personal = er.render_html_report(report)
            self.assertNotRegex(personal, r"<(?:script|img|b)\b")
            link = re.search(r'download="privacy-summary.html"[^>]*;base64,([^"]+)"', personal)
            self.assertEqual(b64decode(link[1]).decode(), page)
        self.skeleton = SHARE_ROW.sub("", re.sub(r"<strong>\d+</strong>", "", er.render_share_html({})))
        self.forall(make, check, 60)

    def test_cached_summary_cannot_raise_a_share_verdict(self):
        """Direct renderer: one well-formed row per check, all sections, and matching live evidence."""
        ids = list(share_report.CHECK_LABELS_ZH)

        def make(rng):
            report = good_report()
            for key in SECTIONS + ("liveNetwork",):
                if rng.random() < .15:
                    report.pop(key)
            if "clientBoundary" in report and rng.random() < .3:
                report["clientBoundary"]["data"]["localMcpBridges"]["projectMcpConfigInspected"] = False
            if rng.random() < .2:
                report["networkMonitor"] = {"schema": 1}  # Contradicts the single measurement next to it.
            report["summary"] = {"checks": [rng.choice(JUNK) if rng.random() < .1 else {
                "id": rng.choice(ids + [SECRET, None, []]),
                "status": rng.choice(("pass", "pass", "gap", "unknown", "PASS", True, [], None))}
                for _ in range(rng.randint(0, 20))]}
            return report

        def check(report):
            rows = share_rows(share_report.render_share_html(report))
            full = all(isinstance(report.get(k), dict) for k in SECTIONS)
            cached = [r for r in report["summary"]["checks"] if isinstance(r, dict)]
            for key in ids:
                mine = [r.get("status") for r in cached if same(r.get("id"), key)]
                allowed = {"unknown"}
                if len(mine) == 1 and mine[0] in ("gap", "unknown") or mine == ["pass"] and full:
                    allowed = {mine[0]} if key not in LIVE else {mine[0], "unknown"}
                if key == "live_monitor" or key in LIVE and ("liveNetwork" not in report or mine != ["pass"]):
                    allowed = {"unknown"}
                if key in LIVE and "networkMonitor" in report:
                    allowed = {"unknown"}
                if key == "local_mcp_host_bridges" and mine == ["pass"] and full and not report[
                        "clientBoundary"]["data"]["localMcpBridges"]["projectMcpConfigInspected"]:
                    allowed = {"unknown"}
                self.assertIn(rows[key][0], allowed, key)
        self.forall(make, check, 200)

    def setUp(self):
        super().setUp()
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name)

    def run_main(self, *args):
        """Exit code and stderr. Any exception other than SystemExit is a traceback for the user."""
        err = io.StringIO()
        with redirect_stdout(io.StringIO()), redirect_stderr(err):
            try:
                code = er.main([str(a) for a in args])
            except SystemExit as stop:
                code = stop.code
        return code, err.getvalue()

    def test_any_saved_json_gives_all_outputs_or_none(self):
        """4806981: imports are recomputed offline. Damage is one error line, never half a result."""
        source, share, private, page = (self.root / n for n in ("in.json", "s.html", "p.json", "p.html"))

        def make(rng):
            report = polluted(rng, good_report()) if rng.random() < .3 else good_report()
            for _ in range(rng.randint(0, 3)):
                path, _ = rng.choice(list(nodes(report)))
                if path and rng.random() < .3:
                    report = replaced(report, path)
                else:
                    report = replaced(report, path, rng.choice(JUNK + ("\ud800", 10**400, float("inf"), float("nan"))))
                if not isinstance(report, dict):
                    break
            return report

        def check(report):
            for path in (share, private, page):
                path.unlink(missing_ok=True)
            source.write_text(json.dumps(report), encoding="utf-8")
            with patch.object(er.live_network, "collect", side_effect=AssertionError("network used")), \
                    patch.object(er, "capture_json", side_effect=AssertionError("collector used")):
                try:
                    code, err = self.run_main("--from-json", source, "--share-out", share,
                                              "--json-out", private, "--html-out", page)
                except Exception as error:
                    self.fail(f"traceback: {type(error).__name__}: {error}")
            written = [path.exists() for path in (share, private, page)]
            self.assertEqual(set(written), {not err}, err)
            self.assertIn(code, (0, 2))
            self.assertEqual(sorted(p.name for p in self.root.iterdir() if p.suffix == ".part"), [])
            if written[0]:
                self.assertNotIn(SECRET, share.read_text(encoding="utf-8"))
                self.assertTrue(share_report.is_share_page(share))
                # A private file mistaken for a share page could never be refreshed, or worse, be sent out.
                self.assertFalse(share_report.is_share_page(private) or share_report.is_share_page(page))
                saved = json.loads(private.read_text(encoding="utf-8"))
                self.assertEqual(saved["evidenceOrigin"], "saved_report")
                # Old conclusions are replaced, and a partial record supports no green at all.
                self.assertEqual(saved["summary"], er.build_tri_state_summary(saved))
                if not all(isinstance(saved.get(key), dict) for key in SECTIONS):
                    self.assertEqual(saved["summary"]["counts"]["pass"], 0)
        self.forall(make, check, 120)

    def test_repeated_json_fields_are_refused_at_any_depth(self):
        """4806981: a second field must not silently replace conflicting evidence."""
        report = good_report()
        places = [p for p, v in nodes(report) if isinstance(v, dict) and v]
        for trial in range(40 * SCALE):
            place = self.rng.choice(places)
            holder = report
            for key in place:
                holder = holder[key]
            name = self.rng.choice(list(holder))
            text = json.dumps(replaced(report, place + ("@@",), 1)).replace('"@@": 1', json.dumps(name) + ": null")
            source, out = self.root / "dup.json", self.root / "out.json"
            source.write_text(text, encoding="utf-8")
            code, err = self.run_main("--from-json", source, "--json-out", out, "--quiet")
            with self.subTest(seed=SEED, place=place, name=name):
                self.assertEqual((code, out.exists()), (2, False))
                self.assertIn("duplicate", err)

    def test_private_output_never_lands_on_a_share_page(self):
        """59419e0: the reserved name in any spelling Windows treats as equal, and any renamed share page."""
        page = er.render_share_html({})
        for trial in range(60 * SCALE):
            name = "".join(c.upper() if self.rng.random() < .4 else c for c in "privacy-summary.html")
            name += "".join(self.rng.choice(" .") for _ in range(self.rng.randint(0, 3)))
            renamed = self.root / f"copy{trial}.html"
            legacy = page.replace(share_report._SHARE_MARKER + "\n", "") if self.rng.random() < .5 else page
            renamed.write_text(legacy, encoding="utf-8")
            for target in (self.root / name, renamed):
                with self.subTest(seed=SEED, target=target.name), self.assertRaises(ValueError):
                    er._write_text_safely(target, SECRET, private=True)
            self.assertEqual(renamed.read_text(encoding="utf-8"), legacy)
            self.assertFalse((self.root / name).exists())

    def test_failed_write_keeps_the_old_report(self):
        target = self.root / "report.json"
        er._write_text_safely(target, "old", private=True)
        for trial in range(30 * SCALE):
            content = "x" * self.rng.randint(0, 20000) + "\ud800" + "y" * self.rng.randint(0, 9)
            broken_rename = self.rng.random() < .5
            with self.subTest(seed=SEED, trial=trial, rename=broken_rename), \
                    patch.object(er.os, "replace", side_effect=PermissionError if broken_rename else os.replace), \
                    self.assertRaises((UnicodeEncodeError, PermissionError)):
                er._write_text_safely(target, content[:-1].replace("\ud800", "") if broken_rename else content)
            self.assertEqual([(p.name, p.read_text()) for p in self.root.iterdir()], [("report.json", "old")])

    def test_collector_output_is_an_object_or_unavailable(self):
        """Damaged output is never copied into the report."""
        good = json.dumps({"k": "值", "n": [1, {"x": None}]}, ensure_ascii=False).encode()
        for trial in range(200 * SCALE):
            cut = self.rng.randrange(len(good))
            data = self.rng.choice((good[:cut], good + b"x", b"[" + good + b"]", b"null", b"1", b"\xff" + good,
                                    good[:cut] + b"\x00" + good[cut:], SECRET.encode()))
            code = self.rng.choice((0, 0, 0, 1, -9))
            done = type("Done", (), {"returncode": code, "stdout": data})
            with patch.object(er.subprocess, "run", return_value=done):
                got = er.capture_json(["x"])
            if code:  # A failed collector is not trusted even when its output looks complete.
                data = self.rng.choice((data, good))
                done.stdout = data
                with patch.object(er.subprocess, "run", return_value=done):
                    got = er.capture_json(["x"])
            with self.subTest(seed=SEED, data=data, code=code):
                self.assertEqual(got["status"], "unavailable")
                self.assertNotIn(SECRET, json.dumps(got))
            done = type("Done", (), {"returncode": 0, "stdout": self.rng.choice((b"", b"\xef\xbb\xbf")) + good})
            with patch.object(er.subprocess, "run", return_value=done):
                self.assertEqual(er.capture_json(["x"]), {"status": "collected", "data": json.loads(good)})

    def test_a_collector_that_reads_stdin_gets_end_of_file(self):
        """db8187e: a child must not wait for, or consume, the user's keyboard input."""
        code = "import sys, json; print(json.dumps({'got': sys.stdin.read()}))"
        reading, writing = os.pipe()
        saved = os.dup(0)
        try:
            os.write(writing, SECRET.encode())
            os.close(writing)  # Without DEVNULL the child would read the text above.
            os.dup2(reading, 0)
            got = er.capture_json([sys.executable, "-I", "-B", "-c", code])
        finally:
            os.dup2(saved, 0)
            os.close(saved)
            os.close(reading)
        self.assertEqual(got, {"status": "collected", "data": {"got": ""}})


# -------------------------------------------------------------- known bugs, open

class KnownCounterexamples(unittest.TestCase):
    def test_mac_card_without_flags_does_not_hide_the_tunnel(self):
        # BUG: Macs commonly list 'stf0: flags=0<> mtu 1280' (not checked on a real Mac). _mac_tunnel() demands at least one
        # flag name, so the whole list is rejected and the tunnel state is always unobserved.
        cards = (b"en0: flags=8863<UP,BROADCAST,RUNNING> mtu 1500\n\tstatus: active\n"
                 b"stf0: flags=0<> mtu 1280\n"
                 b"utun4: flags=8051<UP,POINTOPOINT,RUNNING,MULTICAST> mtu 1380\n")
        self.assertIs(observe("Darwin", {("ifconfig", "-a"): cards}, wifi.observe_tunnel), True)
        for invalid in (b"1<>", b"8051<>", b"0<", b"0<UP\n>"):
            broken = cards.replace(b"0<>", invalid)
            self.assertIsNone(observe("Darwin", {("ifconfig", "-a"): broken}, wifi.observe_tunnel))

    @unittest.expectedFailure
    def test_project_settings_that_were_read_are_not_reported_as_absent(self):
        # BUG (damaged or hand-edited JSON only, the collector always writes both fields): the
        # sources say a project settings file was read, its presence flag is missing, and the
        # report passes with "no command line tool files found" instead of staying unknown.
        report = good_report()
        boundary = report["clientBoundary"]["data"]
        boundary["cliSettingsSources"]["project"] = "read"
        del boundary["localClientFootprints"]["claudeProjectSettingsPresent"]
        self.assertNotEqual(checks_of(report)["cli_anti_telemetry_switches"]["status"], "pass")


if __name__ == "__main__":
    unittest.main()
