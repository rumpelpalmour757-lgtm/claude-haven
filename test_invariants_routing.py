"""Routing, boundary-audit and firewall-plan invariants, all offline.

Each property compares product output with an oracle written from the documented
policy. Set HAVEN_TEST_SEED to replay another search. Minimal counterexamples
are kept as regression tests at the end.
"""
import copy
from contextlib import redirect_stderr, redirect_stdout
from functools import lru_cache
from io import StringIO
import ipaddress
import json
import os
from pathlib import Path
import random
import re
import tempfile
import unittest
from unittest.mock import patch

import audit_client_boundary as boundary
import build_kill_switch as kill_switch
import build_routing as routing
import client_review
from mobile.validate_android_v2rayng import validate_v2rayng_rules
from mobile.validate_shadowrocket import validate as validate_shadowrocket
import refresh_allowlists as refresh
import routing_review


ROOT = Path(__file__).resolve().parent
SEED = int(os.environ.get("HAVEN_TEST_SEED", "1729"), 0)
MODES = [dict(external_first_xray=e, global_proxy=g, claude_ecosystem=c)
         for e, g in ((False, False), (True, False), (False, True)) for c in (False, True)]
JUNK = (None, True, 0, -1, 1.5, "", "x", [], ["x"], [1], [[]], {}, {"x": []})

# Independent data: expected policy facts, not imported from the product.
LOCAL = ("10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
         "192.168.0.0/16", "::1/128", "fd00::/8", "fe80::/10")
ANTHROPIC_V4, ANTHROPIC_V6 = ("160.79.104.0/21",), ("2607:6bc0::/48", "2607:6bc0:11::/48")
CN_NETS = ("1.0.1.0/24", "2400:3200::/32")
SYNTHETIC = ("198.18.0.0/15", "fc00::/18")
# Tiny stand-ins for the geosite/geoip databases. both.test is in two categories.
LOCAL_SUFFIXES = ("lan", "local", "localhost", "home.arpa")
SITES = {"private": LOCAL_SUFFIXES + ("private.test",), "cn": ("cn.test", "both.test", "google.cn.test"),
         "geolocation-!cn": ("foreign.test", "both.test"), "google": ("google.test", "google.cn.test")}
GEOIP = {"private": LOCAL + SYNTHETIC, "cn": CN_NETS}
SPECIAL = LOCAL + SYNTHETIC + (
    "0.0.0.0/8", "192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
    "fc00::/7", "2001:db8::/32", "ff00::/8")


parse_ip, parse_net = lru_cache(None)(ipaddress.ip_address), lru_cache(None)(ipaddress.ip_network)


def in_nets(ip, nets):
    return ip is not None and any(parse_ip(ip) in parse_net(n) for n in nets)


def under(host, suffixes):
    return host is not None and any(host.split(".")[-len(s.split(".")):] == s.split(".") for s in suffixes)


def edges(net):
    """Addresses just inside and just outside both ends of a network."""
    net = ipaddress.ip_network(net)
    lo, hi, kind = int(net[0]), int(net[-1]), type(net[0])
    return [str(kind(n)) for n in (lo - 1, lo, (lo + hi) // 2, hi, hi + 1) if 0 <= n < 1 << net.max_prefixlen]


def smaller(case):
    """Structurally smaller variants: shorter lists, missing tuple fields, dropped keys."""
    if isinstance(case, tuple):
        for i, item in enumerate(case):
            for new in ([None] if item is not None else []) + list(smaller(item)):
                yield case[:i] + (new,) + case[i+1:]
    elif isinstance(case, list):
        for i in range(len(case)):
            yield case[:i] + case[i+1:]
        for i, item in enumerate(case):
            for new in smaller(item):
                yield case[:i] + [new] + case[i+1:]
    elif isinstance(case, dict):
        for key in case:
            yield {k: v for k, v in case.items() if k != key}
            for new in smaller(case[key]):
                yield dict(case, **{key: new})


def sink(action):
    return {"reject": "block"}.get(action.lower(), action.lower())


def xray_rules(text):
    """Turn a v2rayN / v2rayNG array into (matcher, action) pairs, first match wins."""
    def domain_hit(item, host):
        kind, value = item.split(":", 1)
        return host is not None and {
            "geosite": lambda: under(host, SITES[value]), "domain": lambda: under(host, [value]),
            "full": lambda: host == value, "keyword": lambda: value in host}[kind]()

    def match(rule, host, ip, net, port):
        low, _, high = rule.get("port", "0-65535").partition("-")
        return (rule.get("network", net) == net and int(low) <= port <= int(high or low)
                and ("domain" not in rule or any(domain_hit(d, host) for d in rule["domain"]))
                and ("ip" not in rule or any(
                    in_nets(ip, GEOIP[i[6:]] if i.startswith("geoip:") else [i]) for i in rule["ip"])))

    rules = [r for r in json.loads(text) if r["enabled"]]
    return lambda *dest: next(sink(r["outboundTag"]) for r in rules if match(r, *dest))


def clash_rules(text):
    lines = [line[4:] for line in text.split("rules:\n", 1)[1].splitlines()]

    def route(host, ip, net, port):
        for line in lines:
            if line == "AND,((NETWORK,UDP),(DST-PORT,443)),REJECT":
                hit, action = net == "udp" and port == 443, "REJECT"
            elif line.startswith("MATCH,"):
                hit, action = True, line[6:]
            else:
                kind, value, action, *extra = line.split(",")
                # Without no-resolve an IP rule makes the client look the name up outside the tunnel.
                assert not kind.startswith(("IP-", "GEOIP")) or extra == ["no-resolve"], line
                hit = {"DOMAIN-SUFFIX": lambda: under(host, [value]),
                       "DOMAIN-KEYWORD": lambda: host is not None and value in host,
                       "GEOSITE": lambda: under(host, SITES[value]),
                       "GEOIP": lambda: in_nets(ip, GEOIP[value.lower()]),
                       "IP-CIDR": lambda: in_nets(ip, [value]), "IP-CIDR6": lambda: in_nets(ip, [value])}[kind]()
            if hit:
                return sink(action)
    return route


def singbox_rules(text):
    route = json.loads(text)["route"]
    sets = {item["tag"]: item for item in route.get("rule_set", [])}
    for tag, item in sets.items():  # docs/USAGE.md names these local files; a remote set would download at startup
        assert (item["type"], item["format"], item["path"]) == ("local", "binary", tag + ".srs"), item

    def choose(host, ip, net, port):
        # An IP connection (TUN) has no domain until the sniff action ran.
        seen = host if ip is None else None
        for rule in route["rules"]:
            if rule.get("action") == "sniff":
                seen = host
                continue
            sites = [s[8:] for s in rule.get("rule_set", []) if s.startswith("geosite-") and sets[s]]
            addresses = [s[6:] for s in rule.get("rule_set", []) if s.startswith("geoip-") and sets[s]]
            target = (under(seen, rule.get("domain_suffix", [])) or in_nets(ip, rule.get("ip_cidr", []))
                      or seen is not None and any(k in seen for k in rule.get("domain_keyword", []))
                      or any(under(seen, SITES[s]) for s in sites) or any(in_nets(ip, GEOIP[s]) for s in addresses))
            has_target = rule.keys() & {"domain_suffix", "domain_keyword", "ip_cidr", "rule_set"}
            if rule.get("network", net) == net and port in rule.get("port", [port]) and (target or not has_target):
                return sink(rule.get("outbound") or rule["action"])
        return sink(route["final"])
    return choose


READERS = {"v2rayn": xray_rules, "v2rayng": xray_rules, "clash": clash_rules, "singbox": singbox_rules}


def policy(client, mode, host, ip, net, port, listed=None):
    """Expected destination from the docs, independent of any rule list.

    listed replaces the built-in domestic categories with a refreshed upstream list.
    """
    claude = under(host, [d.split(":", 1)[1] for d in routing.CLAUDE_ECOSYSTEM_DOMAINS if d[0] == "d"]) \
        or host is not None and "browser-intake" in host
    android = client == "v2rayng"  # mobile/README.md documents its three differences
    if mode["claude_ecosystem"]:
        if net == "udp" and port == 443:
            return "block"
        if android and (claude or under(host, SITES["google"])):
            return "proxy"
        if in_nets(ip, ANTHROPIC_V6):
            return "block"
        if claude or in_nets(ip, ANTHROPIC_V4):
            return "proxy"
    # The standalone sing-box export has no GeoSite private database.
    private = LOCAL_SUFFIXES if client == "singbox" else SITES["private"]
    if under(host, private) or in_nets(ip, GEOIP["private"] if android else LOCAL):
        return "direct"
    if mode["global_proxy"] or mode["external_first_xray"] and under(host, SITES["geolocation-!cn"]):
        return "proxy"
    if listed is None:
        listed = under(host, SITES["cn"]) or in_nets(ip, CN_NETS)
    return "direct" if listed else "proxy"


class Properties(unittest.TestCase):
    def setUp(self):
        self.rng = random.Random(f"{SEED}:{self._testMethodName}")
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()
        self.folders = 0

    def folder(self):
        self.folders += 1
        path = self.root / str(self.folders)
        path.mkdir()
        return path

    def search(self, trials, make, check, shrink=True):
        """Run check(case) on generated cases and report the smallest failing one.

        shrink=False is for single edits whose case also carries the expected answer.
        """
        for trial in range(trials):
            case = make(self.rng)
            try:
                check(case)
                continue
            except Exception as error:
                failure = error
            shrinking = shrink
            while shrinking:
                shrinking = False
                for candidate in smaller(case):
                    try:
                        check(candidate)
                    except type(failure) as error:
                        case, failure, shrinking = candidate, error, True
                        break
                    except Exception:
                        continue
            self.fail(f"HAVEN_TEST_SEED={SEED} trial={trial} minimal={case!r}: {type(failure).__name__}: {failure}")

    # build_routing

    def destination(self, rng):
        eco = rng.choice(routing.CLAUDE_ECOSYSTEM_DOMAINS).split(":", 1)[1]
        name = rng.choice([eco, rng.choice([s for group in SITES.values() for s in group]), "unlisted.test"])
        host = rng.choice([name, "a." + name, "a.b." + name, "not" + name, name + ".unlisted.test",
                           name + ".cn.test", "x-browser-intake-y.test", None])
        ip = rng.choice([None] + edges(rng.choice(
            LOCAL + ANTHROPIC_V4 + ANTHROPIC_V6 + CN_NETS + SYNTHETIC + ("8.8.8.0/24", "2001:4860::/32"))))
        return host, ip, rng.choice(("tcp", "udp")), rng.choice((80, 442, 443, 444, 65535))

    def test_every_client_export_sends_a_destination_the_same_way(self):
        """History: 365acad (Clash IPv6 block after the domains), 949f9e2 (sing-box without sniff,
        block after the domains, undefined rule sets), ff7f7b9 (the four exports)."""
        routes = [(client, mode, READERS[client](routing.export_client_rules(client, **mode)[0]))
                  for client in routing.CLIENT_FORMATS for mode in MODES]

        def check(dest):
            host, ip, net, port = dest
            if host is None and ip is None or net is None or port is None:
                return
            for client, mode, route in routes:
                want = policy(client, mode, *dest)
                self.assertEqual(route(*dest), want, (client, mode))
        self.search(600, self.destination, check)

    def test_rules_are_fresh_copies_and_validate_only_in_their_own_mode(self):
        """Editing one result must not poison the next export (guards later caching)."""
        def scramble(value):
            for item in list(value.values()) if isinstance(value, dict) else list(value):
                if isinstance(item, (list, dict)):
                    scramble(item)
            value.clear()

        for client in routing.CLIENT_FORMATS:
            with self.assertRaises(ValueError):
                routing.export_client_rules(client, external_first_xray=True, global_proxy=True)
        before = [routing.export_client_rules(c, **m) for c in routing.CLIENT_FORMATS for m in MODES]
        for made in MODES:
            for build in (routing.build_rules, routing.build_v2rayng_rules, routing.build_singbox_route):
                scramble(build(**made))
            scramble(routing.ecosystem_prefix())
            for used in MODES:
                rules = json.loads(json.dumps(routing.build_rules(**made)))
                if made == used:
                    routing.validate_rules(rules, **used)
                else:
                    with self.assertRaises(ValueError):
                        routing.validate_rules(rules, **used)
        self.assertEqual(before, [routing.export_client_rules(c, **m) for c in routing.CLIENT_FORMATS for m in MODES])

    def test_validator_accepts_a_new_label_and_rejects_any_other_edit(self):
        def make(rng):
            mode = rng.choice(MODES)
            rules = json.loads(json.dumps(routing.build_rules(**mode)))
            i = rng.randrange(len(rules))
            kind = rng.choice(("label", "bad label", "truthy", "value", "drop", "field", "swap", "item"))
            if kind == "label":
                rules[i]["remarks"] = rng.choice(("x", "标签 1", "proxy"))
            elif kind == "bad label":
                rules[i]["remarks"] = rng.choice(("", "  ", "a\nb", "a\x1b[31m", "a\u202eb", None, 1, ["x"]))
            elif kind == "truthy":
                rules[i]["enabled"] = rng.choice((1, 1.0, "true", [1]))
            elif kind == "value":
                rules[i][rng.choice([k for k in rules[i] if k != "remarks"])] = rng.choice(JUNK[2:])
            elif kind == "drop":
                del rules[i]
            elif kind == "field":
                rules[i][rng.choice(("inboundTag", "process", "domainMatcher"))] = rng.choice(JUNK)
            elif kind == "swap":
                j = rng.choice([n for n in range(len(rules)) if n != i])
                rules[i], rules[j] = rules[j], rules[i]
            else:
                rule = rng.choice([r for r in rules if "ip" in r or "domain" in r])
                items = rule.get("ip") or rule["domain"]
                rng.choice((items.pop, lambda: items.append("0.0.0.0/0")))()
            return [(mode, kind, rules)]

        def check(case):
            for mode, kind, rules in case:
                try:
                    routing.validate_rules(rules, **mode)
                    accepted = True
                except ValueError:
                    accepted = False
                self.assertEqual(accepted, kind == "label", kind)
        self.search(400, make, check, shrink=False)

    def test_domain_audit_agrees_with_label_matching(self):
        names = [n for group in routing.AUDIT_DOMAIN_GROUPS.values() for n in group]

        def make(rng):
            lines = []
            for _ in range(rng.randint(1, 6)):
                name = rng.choice(names)
                cut = rng.randrange(len(name))
                lines.append(rng.choice([
                    "domain:" + name, "domain:" + name.split(".", 1)[1] + ".", "DOMAIN:" + name.upper(),
                    "domain:" + name[cut:].strip(".-"), "keyword:" + name[cut:cut + 4], "  # note", "",
                    "domain:" + "a" * 63 + ".com", "domain:" + "a." * 126 + "b"]))
            if rng.random() < .3:
                lines.insert(rng.randint(0, len(lines)), rng.choice((
                    "domain:bad_host", "domain:-x.com", "full:x.com", "domain:", "keyword:", "domain:a..b",
                    "domain:" + "a" * 64 + ".com", "domain:" + "a." * 126 + "bc", "keyword:" + "a" * 254)))
            return lines

        def check(lines):
            rows = [line.strip().lower() for line in lines]
            rows = [row for row in rows if row and not row.startswith("#")]
            label = r"[a-z0-9]([a-z0-9-]*[a-z0-9])?"
            ok = rows and all(re.fullmatch(rf"domain:{label}(\.{label})*\.?|keyword:[a-z0-9._-]+", r)
                              and len(r.split(":")[1].rstrip(".")) <= 253
                              and (r[0] == "k" or max(map(len, r[7:].split("."))) <= 63) for r in rows)
            if not ok:
                with self.assertRaises(ValueError) as caught:
                    routing.audit_domains(lines)
                self.assertFalse(any(r.split(":", 1)[-1] in str(caught.exception) for r in rows if len(r) > 16))
                return
            domains = [r[7:].rstrip(".") for r in rows if r[0] == "d"]
            result = routing.audit_domains(lines)
            self.assertEqual([h["host"] for h in result["hosts"]], names)
            for item in result["hosts"]:
                want = ("exact" if item["host"] in domains else "parent" if under(item["host"], domains)
                        else "keyword" if any(r[8:] in item["host"] for r in rows if r[0] == "k") else "unlisted")
                self.assertEqual(item["match"], want, item["host"])
            self.assertEqual(result["counts"], {k: sum(h["match"] == k for h in result["hosts"])
                                                for k in ("exact", "parent", "keyword", "unlisted")})
        self.search(400, make, check)

    # build_kill_switch

    def test_firewall_plan_opens_only_the_upstream_and_dhcp_endpoints(self):
        def make(rng):
            pool = [str(ipaddress.ip_address(f"{p}.{rng.randint(0, 255)}.{rng.randint(0, 254)}") + d)
                    for p in ("10.0", "172.16", "172.31", "192.168") for d in (0, 1)]
            pool += ["10.0.0.0", "10.255.255.255", "192.168.255.255"]
            up = rng.choice(pool + ["1.0.0.0", "8.8.8.8", "9.255.255.255", "11.0.0.0", "223.255.255.255"])
            return up, rng.choice((1, 2, 67, 68, 443, 65534, 65535)), rng.choice(("TCP", "UDP")), \
                [s for s in rng.choices(pool, k=rng.randint(0, 4)) if s != up]

        def check(case):
            up, port, proto, servers = case
            if None in case:
                return
            out = StringIO()
            with redirect_stdout(out):
                kill_switch.main(["--interface-alias", "Wi-Fi", "--upstream-address", up, "--upstream-port", str(port),
                                  "--upstream-protocol", proto, *[f"--dhcp-server={s}" for s in servers]])
            rules = json.loads(out.getvalue())["Rules"]

            def spans(items, parse):
                return [tuple(parse(x) for x in (i.partition("-")[0], i.partition("-")[2] or i)) for i in items]

            def hit(rule, address, kind, remote, local):
                def within(value, items, parse):
                    return not items or any(lo <= value <= hi for lo, hi in spans(items, parse))
                v4 = [a for a in rule["RemoteAddresses"] if ":" not in a]
                return (v4 and rule["Protocol"] in ("Any", kind) and within(address, v4, lambda a: int(ipaddress.ip_address(a)))
                        and within(remote, rule["RemotePorts"], int) and within(local, rule["LocalPorts"], int))

            dhcp = {*servers, "255.255.255.255"} if servers else set()
            for base in {up, *dhcp, "0.0.0.0", "255.255.255.255"}:
                for address in set(edges(base)):
                    n = int(ipaddress.ip_address(address))
                    for kind in ("TCP", "UDP", "ICMPv4", "47"):
                        for remote in {0, 66, 67, 68, port - 1, port, min(port + 1, 65535), 65535}:
                            for local in (0, 67, 68, 69, 65535):
                                allowed = (address == up and kind == proto and remote == port
                                           or address in dhcp and kind == "UDP" and (remote, local) == (67, 68))
                                blocked = any(hit(r, n, kind, remote, local) for r in rules)
                                self.assertEqual(blocked, not allowed, (address, kind, remote, local))
        self.search(14, make, check)

    def test_firewall_plan_refuses_special_purpose_addresses(self):
        bad = [n for n in SPECIAL if ":" not in n and n not in ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16")]
        for net in bad:
            for address in edges(net)[1 if net != "0.0.0.0/8" else 0:][:3]:
                with self.subTest(seed=SEED, address=address), self.assertRaises(ValueError):
                    kill_switch.build_plan(["Wi-Fi"], address, 443, "TCP")
                # A DHCP server must be a private address, so a public one is refused as well.
                with self.subTest(seed=SEED, dhcp=address), self.assertRaises(ValueError):
                    kill_switch.build_plan(["Wi-Fi"], "9.9.9.9", 443, "TCP", [address])
        for server in ("8.8.8.8", "9.255.255.255", "11.0.0.0", "172.32.0.0", "192.169.0.0", "255.255.255.255"):
            with self.subTest(server=server), self.assertRaises(ValueError):
                kill_switch.build_plan(["Wi-Fi"], "9.9.9.9", 443, "TCP", [server])
        for text in ("8.8.8", "8.8.8.8/32", " 8.8.8.8", "08.8.8.8", "８.8.8.8", "::ffff:8.8.8.8", "134744072"):
            for args in ((text, 443, "TCP"), ("9.9.9.9", 443, "TCP", [text])):
                with self.subTest(args=args), self.assertRaises(ValueError) as caught:
                    kill_switch.build_plan(["Wi-Fi"], *args)
                self.assertNotIn(text, str(caught.exception))

    # refresh_allowlists

    def test_domestic_cidrs_never_touch_special_purpose_space(self):
        def make(rng):
            net = ipaddress.ip_network(rng.choice(SPECIAL + ANTHROPIC_V4 + CN_NETS + (
                "1.0.0.0/8", "2.0.0.0/8", "223.255.0.0/16", "2400:3200::/32", "240e::/20")))
            size = net.max_prefixlen
            length = rng.randint(max(1, net.prefixlen - 9), min(size, net.prefixlen + 9))
            value = int(net[rng.choice((0, -1))]) + rng.choice((-1, 0, 1))
            value = min(max(value, 0), (1 << size) - 1) >> (size - length) << (size - length)
            text = f"{type(net[0])(value)}/{length}"
            return [rng.choice([text] * 6 + [text.split("/")[0], text + "0", f"{type(net[0])(value | 1)}/{length}"])]

        def check(items):
            for text in items:
                try:
                    net = ipaddress.ip_network(text)
                    lo, hi = int(net[0]), int(net[-1])
                    special = any(int(s[0]) <= hi and lo <= int(s[-1]) for s in map(ipaddress.ip_network, SPECIAL)
                                  if s.version == net.version)
                    wanted = "/" in text and net.prefixlen >= (8 if net.version == 4 else 16) and not special
                except ValueError:
                    wanted = False
                try:
                    got = refresh.cidr_entries(f"payload:\n  - '1.0.2.0/24'\n  - '{text}'\n".encode())
                except ValueError:
                    got = None
                if got is not None:
                    self.assertTrue(wanted, "accepted")
                    self.assertEqual(got, list(dict.fromkeys(["1.0.2.0/24", str(net)])))
                elif wanted:
                    # Python knows a few more reserved blocks than SPECIAL. Ordinary space must pass.
                    self.assertFalse(in_nets(text.split("/")[0], ("1.0.0.0/8", "223.255.0.0/16", "2400::/12")), "refused")
        self.search(1200, make, check)

    def test_no_upstream_list_can_override_the_ecosystem_prefix(self):
        """History: 334f955 kept the packaged prefix in refreshed previews."""
        def make(rng):
            eco = [d.split(":")[1] for d in routing.CLAUDE_ECOSYSTEM_DOMAINS if d[0] == "d"]
            plain = ("foreign.test", "cn.test", "unlisted.test", "a.unlisted.test", "private.test")
            return [rng.choice(("", "+.")) + rng.choice((rng.choice(eco), "api." + rng.choice(eco), rng.choice(plain)))
                    for _ in range(3)], \
                rng.sample(["160.79.104.0/21", "160.0.0.0/8", "160.79.104.0/24", "2607:6bc0::/32", "1.0.1.0/24"], 2), \
                self.destination(rng)

        def check(case):
            domains, nets, dest = case
            if None in case or not domains or not nets or dest[0] is None and dest[1] is None or None in dest[2:]:
                return
            listing = lambda rows: ("payload:\n" + "".join(f"  - '{r}'\r\n" for r in rows)).encode("utf-8-sig")
            rules = refresh.compile_rules(refresh.domain_entries(listing(domains)),
                                          refresh.cidr_entries(listing(nets)), claude_ecosystem=True)
            host, ip = dest[:2]
            listed = any(under(host, [d[2:]]) if d[:2] == "+." else host == d for d in domains) or in_nets(ip, nets)
            want = policy("v2rayn", MODES[3], *dest, listed=listed)
            self.assertEqual(xray_rules(json.dumps(rules))(*dest), want)
        self.search(500, make, check)

    def test_saved_list_over_the_size_limit_is_refused_not_cut(self):
        source, limit = self.folder(), 60
        for size in (limit - 1, limit, limit + 1, limit * 3):
            data = b"payload:\n  - 'a.test'\n".ljust(size, b"\n")
            (source / "direct.txt").write_bytes(data)
            with self.subTest(size=size), patch.object(refresh, "MAX_BYTES", limit):
                if size <= limit:
                    self.assertEqual(refresh.read_payload("direct.txt", source), data)
                else:
                    with self.assertRaises(ValueError):
                        refresh.read_payload("direct.txt", source)

    def test_one_bad_line_stops_the_whole_list_and_leaves_previews_alone(self):
        out = self.folder()
        kept = refresh.publish_preview(out, [{"old": True}])
        data = kept.read_bytes()

        def make(rng):
            bad = rng.choice(["  - 'bad_host'", "  - '-a.com'", "  - '1.2.3.4'", "  - 'a..b'", "- 'a.com'", "  - \"a.com'",
                              "  - 'a.com\"", "  - \"a\\x2ecom\"", "  - a.com",
                              "  - 'a.com' # x", "x: 1", "  - '*.a.com'", "  - ''", "  - '" + "a" * 64 + ".com'"])
            # Upstream has used both quote styles.
            rows = ["  - {0}{1}h{2}.test{0}".format(rng.choice("'\""), rng.choice(("", "+.")), i)
                    for i in range(rng.randint(0, 4))]
            if not rows or rng.random() < .7:
                rows.insert(rng.randint(0, len(rows)), bad)
            return rows

        def check(rows):
            good = [r for r in rows if re.fullmatch(r"""  - (['"])(\+\.)?h\d\.test\1""", r)]
            with redirect_stdout(StringIO()), redirect_stderr(StringIO()), patch.object(
                    refresh, "read_payload", side_effect=[("payload:\n" + "\n".join(rows)).encode(),
                                                          b"payload:\n  - '1.0.1.0/24'\n"]):
                code = refresh.main(["--output-directory", str(out)])
            files = list(out.iterdir())
            new = [f for f in files if not os.path.samefile(f, kept)]
            try:
                self.assertEqual(kept.read_bytes(), data)
                self.assertEqual((code, len(new)), (0, 1) if rows and good == rows else (1, 0))
                if new:
                    self.assertEqual(json.loads(new[0].read_text("utf-8"))[3]["domain"],
                                     ["domain:" + r[7:-1] if "+." in r else "full:" + r[5:-1] for r in rows])
            finally:
                for file in new:
                    file.unlink()
        self.search(60, make, check)

    def test_only_a_fresh_preview_of_the_same_mode_skips_a_refresh(self):
        """History: 334f955 split the two preview modes. aa55cb5 compared two spellings of one path."""
        now, out = 2_000_000_000, self.folder()
        nested = self.folder() / "x"
        nested.mkdir()
        spellings = [out, nested / ".." / ".." / out.name]
        swapped = out.parent.parent / out.parent.name.swapcase() / out.name
        if swapped.exists():  # Windows and macOS: one folder, two spellings
            spellings.append(swapped)

        def make(rng):
            stem = rng.choice(("routing-", "routing-ecosystem-", "routing-other-", "x-routing-"))
            tail = rng.choice(("20300101T000000000000Z-0123abcd.json",) * 3 + ("20300101T000000Z-0123abcd.json", "latest.json"))
            return [(stem + tail, rng.choice((-7201, -7200, -7199, -1, 0, 2, 3, 99999))) for _ in range(rng.randint(0, 3))]

        def check(files):
            if any(None in item for item in files):
                return
            files = list(dict(files).items())
            for name, age in files:
                (out / name).write_text("[]", encoding="utf-8")
                os.utime(out / name, (now + age, now + age))
            try:
                for eco in (False, True):
                    prefix = "routing-ecosystem-2030" if eco else "routing-2030"
                    want = any(name.startswith(prefix) and len(name.split("T")[1]) == 27 and -7200 <= age <= 2
                               for name, age in files)
                    for path in spellings:
                        with patch.object(refresh.time, "time", return_value=now):
                            self.assertEqual(refresh.recently_refreshed(path, 2, claude_ecosystem=eco), want, (eco, path))
            finally:
                for name, _age in files:
                    (out / name).unlink()
        self.search(120, make, check)
        for path in spellings:
            self.assertTrue(os.path.samefile(refresh.publish_preview(path, []).parent, out))

    # routing_review

    def review(self, old, new):
        paths = self.root / "private-old.json", self.root / "private-new.json"
        for path, rules in zip(paths, (old, new)):
            path.write_text(json.dumps(rules), encoding="utf-8")
        return routing_review.review_files(*paths)

    def test_review_counts_match_the_edits_and_reveal_nothing(self):
        actions = {"direct": "直连", "proxy": "代理", "block": "阻断"}

        def selector(i):
            return [{"domain": [f"domain:secret{i}.test", "keyword:sharedsecret"]}, {"ip": [f"172.20.{i}.0/24"]},
                    {"port": f"{i}-{i + 1}"}, {"port": str(i), "network": "udp"}, {"port": "0-65535"}][i % 5]

        def make(rng):
            def rule(i):
                return dict(selector(i), remarks="secretnote", outboundTag=rng.choice(list(actions)),
                            enabled=rng.random() < .8)
            old = [rule(i) for i in rng.sample(range(12), rng.randint(1, 7))]
            new = copy.deepcopy(old)
            for _ in range(rng.randint(0, 4)):
                edit, i = rng.choice(("drop", "add", "flip", "action", "swap", "note")), rng.randrange(len(new))
                if edit == "drop" and len(new) > 1:
                    del new[i]
                elif edit == "add":
                    new.insert(i, rule(rng.randrange(15)))
                elif edit == "flip":
                    new[i]["enabled"] = not new[i]["enabled"]
                elif edit == "action":
                    new[i]["outboundTag"] = rng.choice(list(actions))
                elif edit == "swap":
                    new.insert(rng.randrange(len(new)), new.pop(i))
                else:
                    new[i]["remarks"] = "secretother"
            return old, new

        def check(case):
            old, new = case
            if not old or not new or any(len(r) < 4 for r in old + new):
                return
            text = self.review(old, new)
            self.assertNotRegex(text, r"secret|172\.20|keyword|private")
            key = lambda r: json.dumps({k: r[k] for k in ("domain", "ip", "port", "network") if k in r}, sort_keys=True)
            # Number repeated conditions: the report promises to pair them in order of appearance.
            a, b = [[(k, keys[:i].count(k)) for i, k in enumerate(keys)] for keys in ([key(r) for r in old], [key(r) for r in new])]
            x, y = [k for k in a if k in b], [k for k in b if k in a]
            common = len(x)
            self.assertIn(f"规则 {len(a)} → {len(b)} 条，启用 {sum(r['enabled'] for r in old)} → {sum(r['enabled'] for r in new)} 条", text)
            self.assertIn(f"匹配条件新增 {len(b) - common} 条，移除 {len(a) - common} 条", text)
            plain = [[{k: v for k, v in r.items() if k != "remarks"} for r in rows] for rows in case]
            self.assertEqual("未见规则差异" in text, plain[0] == plain[1])
            if plain[0] != plain[1]:
                same = next(n for n in range(len(a) + len(b)) if plain[0][:n + 1] != plain[1][:n + 1])
                self.assertIn(f"从第 {same + 1} 条起有差异", text)
            self.assertIn("相对顺序" + ("可比项不足" if common < 2 else "未变化" if x == y else "已变化"), text)
            pairs = [(old[a.index(k)], new[b.index(k)]) for k in x]
            self.assertIn(f"动作变化 {sum(p['outboundTag'] != q['outboundTag'] for p, q in pairs)} 条，"
                          f"启用状态变化 {sum(p['enabled'] != q['enabled'] for p, q in pairs)} 条", text)
            for field, label in (("domain", "域名"), ("ip", "IP")):
                x, y = ({e for r in rows if r["enabled"] for e in r.get(field, [])} for rows in case)
                self.assertIn(f"{label}表达式（启用去重） {len(x)} → {len(y)}，新增 {len(y - x)}，移除 {len(x - y)}", text)
            for rows, title in ((old, "旧版"), (new, "新版")):
                line, = [t for t in text.splitlines() if t.startswith(title)]
                live = [i for i, r in enumerate(rows, 1) if r["enabled"]]
                full = [i for i in live if key(rows[i-1]) == '{"port": "0-65535"}']
                name = lambda i: f"第 {i} 条{actions[rows[i-1]['outboundTag']]}"
                self.assertIn("末条启用规则为" + (name(live[-1]) if live else "无启用规则"), line)
                self.assertIn("全端口兜底" + (name(full[0]) if full else "未声明"), line)
                self.assertEqual("可能被遮挡" in line, bool(full) and live[-1] > full[0])
        self.search(180, make, check)

    def test_review_of_damaged_rules_is_one_fixed_message(self):
        good = json.loads((ROOT / "routing-claude-ecosystem.json").read_text("utf-8"))
        strange = JUNK + ("domain:secret_x", "65535-1", "0-65536", "tcp, udp", "10.1.2.3/8", "secret\n", ["geoip:SECRET"],
                          ["fe80::1%secret"], ["10.1.2.3/8"], ["full:a.test"], ["10.0.0.0/8"],
                          "(removed)", "(removed)", "0", "65535", "65536", "80-443", "443-80", "tcp", "tcp,udp", "proxy", ["domain:" + "a." * 127 + "secret"], ["regexp:secret"])
        whole = re.compile("未完成对比")
        fine = {"remarks": lambda v: isinstance(v, str), "enabled": lambda v: type(v) is bool,
                "outboundTag": lambda v: v in ("direct", "proxy", "block"),
                "network": lambda v: v in ("tcp", "udp", "tcp,udp", "udp,tcp"),
                # The only generated ports and lists that are valid rule text.
                "port": lambda v: v in ("0", "443", "65535", "0-65535", "80-443"),
                "domain": lambda v: v in good_lists["domain"], "ip": lambda v: v in good_lists["ip"]}
        good_lists = {k: [r[k] for r in good if k in r] + [[x]] for k, x in
                      (("domain", "full:a.test"), ("ip", "10.0.0.0/8"))}

        def intact(row):
            return bool(row.keys() & {"port", "network", "domain", "ip"}) and row.keys() >= {"enabled", "outboundTag"} and all(
                k in fine and fine[k](v) for k, v in row.items())

        def make(rng):
            i = rng.randrange(len(good))
            return [(i, rng.choice(("remarks", "outboundTag", "enabled", "port", "network", "domain", "ip", "secretkey")),
                     rng.choice(strange)) for _ in range(rng.randint(1, 2))]

        def check(edits):
            rows = copy.deepcopy(good)
            for i, key, value in edits:
                if i is None or key is None:
                    return
                if value == "(removed)":
                    rows[i].pop(key, None)
                else:
                    rows[i][key] = value
            try:
                text, accepted = self.review(good, rows), True
            except ValueError as error:
                text, accepted = str(error), False
                self.assertRegex(text, whole)
            self.assertEqual(accepted, all(intact(row) for row in rows), rows)
            self.assertNotRegex(text, "(?i)secret")
        self.search(180, make, check)

    # mobile validators

    def test_android_check_accepts_exactly_the_documented_structure(self):
        """mobile/README.md lists the checks. Any JSON damage must end as ValueError."""
        good = json.loads((ROOT / "mobile/android-v2rayng-claude-routing.json").read_text("ascii"))

        def make(rng):
            rules, sane = copy.deepcopy(good), True  # sane: every field still has its documented type
            for _ in range(rng.randint(0, 3)):
                i = rng.randrange(len(rules))
                edit = rng.choice(("junk", "off", "out", "swap", "item", "add", "add", "swap", "drop"))
                if edit == "junk":
                    rules[i][rng.choice(list(good[0]) + ["domain", "ip"])] = rng.choice(JUNK)
                    sane = False
                elif edit == "off":
                    rules[i]["enabled"] = False
                elif edit == "out":
                    rules[i]["outboundTag"] = rng.choice(("proxy", "direct", "block", "other"))
                elif edit == "swap":
                    rules.insert(rng.randrange(len(rules)), rules.pop(i))
                elif edit == "item" and isinstance(rules[i].get("ip"), list) and len(rules[i]["ip"]) > 1:
                    rules[i]["ip"].pop()
                elif edit == "drop":
                    del rules[i]
                elif edit == "add":
                    rules.insert(i, dict(rng.choice([
                        {"ip": ["0.0.0.0/0"]}, {"ip": ["::/0"]}, {"port": "0-65535"}, {"ip": ["192.0.2.0/24"]},
                        {"domain": ["claudemcpclient.com"]}, {"network": "tcp"}]),
                        enabled=True, outboundTag=rng.choice(("direct", "proxy")), remarks="x"))
            return sane, rules

        def documented(rules):
            def first(test):
                return next((i for i, r in enumerate(rules) if test(r, set(r.get("domain", [])), set(r.get("ip", [])))), None)
            need = [first(lambda r, d, i: r["outboundTag"] == "block" and i >= set(ANTHROPIC_V6)),
                    first(lambda r, d, i: r["outboundTag"] == "proxy" and d >= set(routing.CLAUDE_ECOSYSTEM_DOMAINS)),
                    first(lambda r, d, i: r["outboundTag"] == "proxy" and i >= set(ANTHROPIC_V4))]
            quic = first(lambda r, d, i: r["outboundTag"] == "block" and (r.get("network"), r.get("port")) == ("udp", "443"))
            lan = first(lambda r, d, i: r["outboundTag"] == "direct" and i >= {"geoip:private", "100.64.0.0/10"})
            cn = first(lambda r, d, i: r["outboundTag"] == "direct" and ("geosite:cn" in d or "geoip:cn" in i))
            loose = first(lambda r, d, i: r["outboundTag"] == "direct" and (
                not d | i or i & {"0.0.0.0/0", "::/0"} or r.get("port") == "0-65535"))
            return (len(rules) >= 8 and all(r["enabled"] is True and r["outboundTag"] in ("proxy", "direct", "block") for r in rules)
                    and quic == 0 and need in ([3, 1, 2], [1, 2, 3])
                    and lan is not None and loose is None and (cn is None or max(need) < cn)
                    and all(r.get("port") != "0-65535" for r in rules[:-1])
                    and not any("claudemcpclient.com" in d for r in rules for d in r.get("domain", []))
                    and not (rules[-1].get("port") == "0-65535" and rules[-1]["outboundTag"] != "proxy"))

        def check(case):
            sane, rules = case
            if rules is None:
                return
            try:
                accepted = validate_v2rayng_rules(rules) == len(rules)
            except ValueError:
                accepted = False
            if sane:
                self.assertEqual(accepted, documented(rules))
            elif accepted:
                for rule in rules:
                    self.assertIs(rule["enabled"], True)
                    self.assertIn(rule["outboundTag"], ("proxy", "direct", "block"))
                    for key in ("domain", "ip"):
                        if key in rule:
                            self.assertIsInstance(rule[key], list)
                            self.assertTrue(rule[key] and all(isinstance(x, str) and x.strip() for x in rule[key]))
        self.search(700, make, check)

    def test_shadowrocket_check_accepts_only_reordering_within_a_section(self):
        lines = [x for x in (ROOT / "mobile/shadowrocket-local-proxy.conf").read_text("utf-8").splitlines() if x and x[0] != "#"]

        def make(rng):
            out = list(lines)
            general, direct = out[1:3], out[4:15]
            rng.shuffle(general)
            rng.shuffle(direct)
            out[1:3], out[4:15] = general, direct
            i = rng.randrange(len(out))
            edit = rng.choice(("none", "proxy6", "drop", "double", "action", "late", "extra", "early"))
            if edit == "proxy6":
                out[15] = "IP-CIDR6,::/0,PROXY,no-resolve"
            elif edit == "drop":
                del out[i]
            elif edit == "double":
                out.insert(i, out[i])
            elif edit == "action":
                i = rng.randint(4, 16)
                out[i] = re.sub("DIRECT|REJECT|PROXY", lambda m: "DIRECT" if m[0] != "DIRECT" else "PROXY", out[i])
            elif edit == "late":  # a local exception behind a catch-all never matches
                out.insert(rng.randint(15, 16), out.pop(rng.randint(4, 14)))
            elif edit == "extra":
                out.insert(rng.randint(4, 17), "DOMAIN-SUFFIX,example.com,DIRECT")
            elif edit == "early":
                out.insert(rng.randint(4, 14), out.pop(rng.randint(15, 16)))
            same = edit in ("none", "proxy6")
            text = rng.choice(("\n", "\r\n")).join(x.replace(",", rng.choice((",", " , "))) + rng.choice(("", "  ", "\n# note")) for x in out)
            return [(edit, same, text)]

        def check(case):
            for edit, same, text in case:
                try:
                    self.assertEqual(validate_shadowrocket(text), 11, edit)
                    accepted = True
                except ValueError:
                    accepted = False
                self.assertEqual(accepted, same, edit)
        self.search(400, make, check, shrink=False)

    # client_review

    def test_process_names_are_grouped_by_basename_only_and_never_shown(self):
        known = {**client_review.APPS, **client_review.CORES}

        def make(rng):
            names = []
            for _ in range(rng.randint(0, 6)):
                name = rng.choice(list(known))
                name = rng.choice((name, name.upper(), name.title(), name + ".exe", f"{name[:2]}.exe{name[2:]}"))
                names.append(rng.choice(("", "/opt/secretdir/", f"/Applications/{name}.app/x/")) + name)
                names.append(rng.choice((f"secret-{name}", name + "-secret", f"/{name}/secret", "", " ")))
            return names

        def check(names):
            item = client_review._observation(names)
            bases = {re.sub(r"\.exe$", "", n.strip().split("/")[-1].lower()) for n in names} - {""}
            self.assertEqual(set(item.apps), {client_review.APPS[b] for b in bases if b in client_review.APPS})
            self.assertEqual(set(item.cores), {client_review.CORES[b] for b in bases if b in client_review.CORES})
            self.assertEqual(item.processes_seen, bool(bases))
            for system in ("Windows", "Darwin", "Linux"):
                text = client_review.render(system, item)
                self.assertNotIn("secret", text.lower())
                self.assertEqual("信息不足，待核实" in text, not bases)
        self.search(200, make, check)

    def test_damaged_windows_answer_is_unknown(self):
        for junk in JUNK + (["v2rayN", 1], [None]):
            item = client_review._observation(junk, junk, junk, junk)
            want = junk if type(junk) is bool else None
            self.assertEqual((item.quad, item.guard, item.lan), (want,) * 3)
            self.assertEqual((item.processes_seen, item.apps), (junk == ["x"], ()), junk)

    def test_resolver_marker_follows_resolv_conf_lines(self):
        def make(rng):
            good, near = client_review.QUAD100, ("100.100.100.10", "1100.100.100.100", "100.100.100.100.1", "127.0.0.53", "fd7a::1")
            return [rng.choice([f"nameserver {good}", f"nameserver\t{good} # x", f"  nameserver   {good}", f"nameserver {rng.choice(near)}",
                                "nameserver ", "\tnameserver\t", "nameserver  # missing",
                                f"# nameserver {good}", f"; nameserver {good}", f"search {good}", f"options nameserver {good}", "",
                                f"nameserver {rng.choice(near)} {good}"]) for _ in range(rng.randint(0, 4))]

        def check(lines):
            servers = [parts[1] for line in lines if len(parts := line.partition("#")[0].split()) >= 2
                       and parts[0] == "nameserver"]
            with patch.object(client_review.unix, "read_command", return_value=None), \
                    patch.object(client_review.unix, "read_local_file", return_value="\n".join(lines)):
                got = client_review.collect("Linux").quad
            # 127.0.0.53 is the systemd stub. With no resolvectl answer the real servers are unknown.
            hidden = not servers or "127.0.0.53" in servers
            self.assertIs(got, True if client_review.QUAD100 in servers else None if hidden else False)
        self.search(400, make, check)

    # audit_client_boundary

    def audit(self, root, system="Linux", env=None, **options):
        return boundary.collect_boundary_audit(system=system, home=root, env=env or {}, service_inspector=lambda _s: {
            "installed": False, "status": "not_installed", "startType": "not_installed"}, **options)

    def test_settings_layers_resolve_per_key_and_gaps_stay_unknown(self):
        """History: 334f955 replaced truthy string merging with per-key file precedence."""
        keys = ("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "DISABLE_TELEMETRY", "DO_NOT_TRACK", "DISABLE_AUTOUPDATER",
                "DISABLE_ERROR_REPORTING", "ANTHROPIC_BASE_URL")
        texts = ("1", "true", "YES", "on", "0", "False", "off", "", " ", "secretvalue")
        broken = ("{", "[]", "null", '{"env": 3}', '{"env": {}, "env": {}}', '{"x": NaN}', "\udcff")

        def values(rng, pool):
            return {k: rng.choice(pool) for k in keys if rng.random() < .35}

        def make(rng):
            layers = [rng.choice([None, rng.choice(broken), values(rng, texts + (1, True, None, []))]) if rng.random() < .8
                      else values(rng, texts[:7]) for _ in range(3)]
            return values(rng, texts), layers, rng.random() < .6

        def check(case):
            env, layers, project = case
            if env is None or layers is None or len(layers) < 3:
                return
            root = self.folder()
            work = root / "work"
            for folder in (root / ".claude", work / ".claude"):
                folder.mkdir(parents=True)
            for path, layer in zip((root / ".claude/settings.json", work / ".claude/settings.json",
                                    work / ".claude/settings.local.json"), layers):
                if layer is not None:
                    text = layer if isinstance(layer, str) else json.dumps({"env": layer})
                    path.write_bytes(text.encode("utf-8", "surrogateescape"))

            def state(key, active):
                """True, False, or None when an unread file could decide the value."""
                value = env.get(key, "")
                for layer in reversed(active):
                    if isinstance(layer, str):
                        return None
                    if layer and key in layer:
                        value = layer[key]
                        break
                if not isinstance(value, str):
                    return None
                if key in ("DISABLE_TELEMETRY", "DISABLE_ERROR_REPORTING", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"):
                    return value != ""
                if key == "ANTHROPIC_BASE_URL":
                    return bool(value.strip())
                return {"1": True, "true": True, "yes": True, "on": True, "": False, "0": False, "false": False,
                        "off": False}.get(value.lower())

            def settled(key):
                # Project trust is never known, so a value that depends on it is unknown.
                results = [state(key, layers[:n]) for n in ((1, 3) if project else (1,))]
                return results[0] if results[0] is results[-1] else None

            def any_of(names, n):
                found = [state(k, layers[:n]) for k in names]
                return True if True in found else None if None in found else False

            report = self.audit(root, env=env, project_dir=work if project else None)
            self.assertNotIn("secretvalue", json.dumps(report))
            for key in keys[:-1]:
                self.assertIs(report["cliAntiTelemetryFlags"][key + "_enabled"], settled(key), key)
            self.assertIs(report["environmentVariableFlags"]["ANTHROPIC_BASE_URL_set"], settled(keys[-1]))
            for control, names in (("telemetryOptOut", keys[:3]), ("autoUpdatesDisabled", keys[:1] + keys[3:4]),
                                   ("errorReportingOptOut", keys[:1] + keys[4:5])):
                results = [any_of(names, n) for n in ((1, 3) if project else (1,))]
                self.assertIs(report["cliPrivacyControls"][control],
                              results[0] if results[0] is results[-1] else None, control)
            gaps = any(isinstance(layer, str) for layer in layers[:3 if project else 1])
            self.assertEqual(boundary.settings_sources_incomplete(report), gaps)
            if gaps or None in report["cliPrivacyControls"].values():
                self.assertTrue(boundary.privacy_settings_uncertain(report))
            if gaps:
                self.assertEqual(set(boundary.content_logging_states(report).values()), {None})
        self.search(130, make, check)

    def test_damaged_audit_reports_are_never_read_as_certain(self):
        root = self.folder()
        (root / ".claude").mkdir()
        good = self.audit(root, env={"DISABLE_TELEMETRY": "1"}, project_dir=root)
        self.assertFalse(boundary.privacy_settings_uncertain(good))
        needed = ("cliSettingsSources", "cliAntiTelemetryFlags", "cliPrivacyControls", "cliAntiTelemetryUndetermined")

        def make(rng):
            key = rng.choice([k for k in good if k.startswith("cli")] + ["localClientFootprints", "localMcpBridges"])
            inner = rng.choice(list(good[key])) if isinstance(good[key], dict) and good[key] and rng.random() < .6 else None
            return [(key, inner, rng.choice(JUNK))]

        def check(edits):
            for key, inner, value in edits:
                if key is None:
                    return
                data = copy.deepcopy(good)
                if inner is None:
                    data[key] = value
                else:
                    data[key][inner] = value
                uncertain, states = boundary.privacy_settings_uncertain(data), boundary.content_logging_states(data)
                self.assertEqual(set(states), set(boundary.CLI_CONTENT_LOGGING_KEYS))
                self.assertTrue(all(v is None or type(v) is bool for v in states.values()))
                if key in needed and type(value) is not bool and value != good[key]:
                    self.assertTrue(uncertain)
                if key in ("cliSettingsSources", "cliContentLogging") and inner is None:
                    self.assertEqual(set(states.values()), {None})
        for state in boundary.UNREAD_STATES:
            for scope in good["cliSettingsSources"]:
                check([("cliSettingsSources", scope, state)])
        self.search(600, make, check)

    def test_windows_desktop_data_is_found_in_every_known_location(self):
        """History: ff7f7b9 missed Store packages and relocated profiles."""
        places = ("Roaming/Claude", "Local/Claude-Data/p1", "Local/Claude-Data/P2.x", "Local/Claude-Data", "Local/Claude-3p")
        packages = ("Claude_x", "AnthropicPBC.Claude_x", "anthropicpbc.CLAUDE_y", "NotClaude_x", "Claude", "Other.Claude_x")

        def make(rng):
            return [(p, rng.choice((0, 1, 3, "broken", "absent"))) for p in rng.sample(places, rng.randint(0, 4))], \
                rng.sample(packages, rng.randint(0, 3)), rng.random() < .3

        def check(case):
            profiles, stores, logs = case
            if profiles is None or stores is None or any(None in p for p in profiles):
                return
            root = self.folder()
            (root / "Local/Packages").mkdir(parents=True)
            for place, servers in profiles:
                (root / place).mkdir(parents=True, exist_ok=True)
                if servers != "absent":
                    (root / place / "claude_desktop_config.json").write_text("{" if servers == "broken" else json.dumps(
                        {"mcpServers": {f"secret{i}": {} for i in range(servers)}}), encoding="utf-8")
            for name in stores:
                (root / "Local/Packages" / name).mkdir()
            if logs:
                (root / "Local/Claude/logs").mkdir(parents=True)
            lone = [p for p, _ in profiles if p != "Local/Claude-Data" or not any("Data/" in q for q, _ in profiles)]
            for place in sorted(lone, key=lambda p: p != "Local/Claude-Data")[:1]:
                (root / place / "ant-did").write_bytes(b"secret")
            report = self.audit(root, "Windows", {"APPDATA": str(root / "Roaming"), "LOCALAPPDATA": str(root / "Local")})
            found, bridges = report["localClientFootprints"], report["localMcpBridges"]
            self.assertIs(found["claudeDesktopDataPresent"], bool(profiles or logs))
            self.assertIs(report["claudeDesktopTelemetry"]["antDidPresent"], bool(lone))
            self.assertIs(found["claudeDesktopMsixPresent"],
                          any(re.match(r"(?i)(anthropicpbc\.)?claude_", name) is not None for name in stores))
            self.assertEqual(bridges["claudeDesktopMcpServerCount"], sum(n for _, n in profiles if isinstance(n, int)))
            self.assertEqual(bridges["claudeDesktopMcpUnreadableConfigCount"], sum(n == "broken" for _, n in profiles))
            self.assertNotIn("secret", json.dumps(report))
        self.search(70, make, check)

    def test_contacted_hosts_match_on_label_boundaries(self):
        groups = [("s-cdn.anthropic.com", "hexagon-cdn.com", "hexagon-analytics.com", "siftscience.com"),
                  ("datadoghq.com", "datadoghq-browser-agent.com"), ("m.stripe.network", "r.stripe.com", "m.stripe.com")]
        profile = self.folder()
        (profile / "Network").mkdir()

        def make(rng):
            servers = []
            for _ in range(rng.randint(0, 3)):
                name = rng.choice(sum(groups, ()))
                host = rng.choice((name, "a." + name, "not" + name, name + ".test", "browser-intake-eu.test", "[2001:db8::1]"))
                shapes = ("{}", "https://{}", "https://{}:443", "https://u:p@{}/x?y=m.stripe.com", "HTTPS://{}.")
                servers.append((host, rng.choice(shapes[:4] if host[0] == "[" else shapes)))
            return servers

        def check(servers):
            if any(None in item for item in servers):
                return
            (profile / "Network/Network Persistent State").write_text(json.dumps({"net": {"http_server_properties": {"servers": [
                {"server": shape.format(host)} for host, shape in servers] + [None, {}, {"server": 1}, {"server": ""}]}}}), "utf-8")
            want = [any(under(host, group) for host, _ in servers) for group in groups]
            want[1] = want[1] or any(host.startswith("browser-intake") for host, _ in servers)
            self.assertEqual(list(boundary._inspect_desktop_network_state(profile)), want)
        self.search(200, make, check)

    def test_bundled_cli_is_found_up_to_three_folders_deep(self):
        def make(rng):
            return [("/".join(rng.choice("abc") for _ in range(rng.randint(0, 3))),
                     rng.choice(("claude", "claude.exe", "Claude.EXE", "claude.txt", "node", "claude.exe.old")))
                    for _ in range(rng.randint(0, 4))]

        def check(files):
            if any(None in item for item in files):
                return
            profile = self.folder()
            (profile / "claude-code").mkdir()
            for folder, name in files:
                (profile / "claude-code" / folder).mkdir(parents=True, exist_ok=True)
                (profile / "claude-code" / folder / name).write_bytes(b"x")
            found = any(n.lower() in ("claude", "claude.exe") for _, n in files)
            self.assertIs(boundary._has_bundled_cli(profile), found)
            # An entry with the right name that is no regular file leaves the answer open.
            (profile / "claude-code/d/claude").mkdir(parents=True)
            self.assertIs(boundary._has_bundled_cli(profile), found or None)
        self.search(70, make, check)

    # Minimal regression cases.

    def test_singbox_keeps_private_domains_direct(self):
        for mode in MODES:
            readers = {c: READERS[c](routing.export_client_rules(c, **mode)[0]) for c in routing.CLIENT_FORMATS}
            for host in ("nas.lan", "localhost", "printer.local", "router.home.arpa"):
                routes = {c: read(host, None, "tcp", 80) for c, read in readers.items()}
                self.assertEqual(set(routes.values()), {"direct"}, (mode, host, routes))
            for host in ("notlan", "printer.local.example", "nas.lan.example", "home.arpa.example"):
                self.assertEqual(readers["singbox"](host, None, "tcp", 80), "proxy")
            for client, read in readers.items():
                self.assertEqual(read("private.test", None, "tcp", 80), "proxy" if client == "singbox" else "direct")

    def test_bundled_cli_scan_does_not_deny_what_it_did_not_open(self):
        # macOS application bundles can put the binary four directories deep.
        profile = self.folder()
        folder = profile / "claude-code/2.1.0/claude.app/Contents/MacOS"
        folder.mkdir(parents=True)
        (folder / "claude").write_bytes(b"x")
        self.assertIs(boundary._has_bundled_cli(profile), True)
        (folder / "extra").mkdir()
        (folder / "claude").rename(folder / "extra/claude")
        self.assertIsNone(boundary._has_bundled_cli(profile))

    def test_bundled_cli_scan_reports_its_folder_limit(self):
        profile = self.folder()
        for i in range(boundary.MAX_BUNDLED_CLI_DIRS):
            (profile / f"claude-code/{i:04}").mkdir(parents=True)
        (profile / f"claude-code/{i:04}/claude").write_bytes(b"x")
        self.assertIsNone(boundary._has_bundled_cli(profile))
        (profile / "claude-code/0000/claude").write_bytes(b"x")
        self.assertIs(boundary._has_bundled_cli(profile), True)

    def test_malformed_server_entry_does_not_stop_the_audit(self):
        profile = self.folder()
        (profile / "Network").mkdir()
        (profile / "Network/Network Persistent State").write_text(
            '{"net": {"http_server_properties": {"servers": [{"server": "https://["}]}}}', encoding="utf-8")
        self.assertEqual(boundary._inspect_desktop_network_state(profile), (False, False, False))
        servers = [{"server": text} for text in ("https://[", "https://[bad]", "https://m.stripe.com")]
        (profile / "Network/Network Persistent State").write_text(
            json.dumps({"net": {"http_server_properties": {"servers": servers}}}), encoding="utf-8")
        self.assertEqual(boundary._inspect_desktop_network_state(profile), (False, False, True))

    def test_state_file_reached_by_two_spellings_is_counted_once(self):
        # A different spelling of the same file is different from two identical copies.
        root = self.folder()
        (root / "x").mkdir()
        (root / ".claude.json").write_text('{"mcpServers": {"one": {}}}', encoding="utf-8")
        report = self.audit(root, env={"CLAUDE_CONFIG_DIR": str(root / "x" / "..")})
        self.assertEqual(report["localMcpBridges"]["claudeCliMcpServerCount"], 1)
        (root / "x/.claude.json").write_bytes((root / ".claude.json").read_bytes())
        report = self.audit(root, env={"CLAUDE_CONFIG_DIR": str(root / "x")})
        self.assertEqual(report["localMcpBridges"]["claudeCliMcpServerCount"], 2)

    def test_empty_nameserver_line_does_not_hide_the_next_one(self):
        text = f"nameserver \nnameserver {client_review.QUAD100}\n"
        with patch.object(client_review.unix, "read_command", return_value=None), \
                patch.object(client_review.unix, "read_local_file", return_value=text):
            self.assertIs(client_review.collect("Linux").quad, True)
        text = f"nameserver[0] : \r\nnameserver[1] : {client_review.QUAD100}\r\n"
        with patch.object(client_review.unix, "read_command", side_effect=[None, text]):
            self.assertIs(client_review.collect("Darwin").quad, True)


if __name__ == "__main__":
    unittest.main()
