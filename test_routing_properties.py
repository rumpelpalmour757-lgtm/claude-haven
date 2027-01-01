"""Offline routing properties. No listeners, processes, lookups or downloads.

Run python -B -m unittest test_routing_properties. HAVEN_TEST_SEED accepts
decimal and hexadecimal integers. CI-only tools are absent from release ZIPs.
"""
from contextlib import redirect_stdout
import importlib.util
import io
import json
import os
from pathlib import Path
import random
import sys
import unittest
from unittest.mock import Mock, patch

import build_routing as routing
import refresh_allowlists as refresh


SEED = int(os.environ.get("HAVEN_TEST_SEED", "1729"), 0)
ROOT = Path(__file__).resolve().parent
TRIALS = 48
FULL_REPO = any((ROOT / marker).exists() for marker in ("tools", ".git", ".github", ".gitattributes"))


def load_ci():
    """Load only the local CI module without keeping its path or RNG changes."""
    path = ROOT / "tools" / "ci" / "routing_live.py"
    spec = importlib.util.spec_from_file_location("routing_live", path)
    module = importlib.util.module_from_spec(spec)
    with patch.object(sys, "path", sys.path.copy()), patch.object(random, "sample", random.Random(SEED).sample):
        spec.loader.exec_module(module)
    return module


def replay(ci, log_timeline, ports):
    """One logical probe, possibly retried before routing starts."""
    attempts = []
    now = 0.0

    def send(*_):
        sock = Mock()
        attempts.append(sock)
        return sock, ports[len(attempts) - 1]

    def wait_for(find, _name):
        nonlocal now
        for now, text in log_timeline:
            verdict = find(text)
            if verdict:
                return verdict
        raise AssertionError("missing route verdict")

    row = ("fixture", "tcp", ci.OTHER_IP, "fixture.test", "proxy")
    client = Mock(wait_for=wait_for)
    with patch.object(ci.time, "monotonic", new=lambda: now), patch.object(ci, "send", new=send), \
            patch.object(ci.socket, "socket", side_effect=AssertionError("unexpected socket")), \
            redirect_stdout(io.StringIO()):
        problems = ci.check_probes(client, [row], [21000], ci.mihomo_verdict)
    for sock in attempts:
        sock.close.assert_called_once_with()
    return problems, len(attempts)


def line(source, target):
    return f"[TCP] 127.0.0.1:{source} --> fixture.test:443 match Match using {target}\n"


@unittest.skipUnless(FULL_REPO, "Release archives exclude tools/ci/routing_live.py")
class ClientHarnessProperties(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.ci = load_ci()

    def setUp(self):
        self.rng = random.Random(SEED)

    def test_no_reused_ports_or_tcp_udp_conflicts_across_allocations(self):
        # 2471e5b, 6270d1b. A free TCP port alone is not sufficient.
        ci = self.ci
        self.assertEqual(sorted(ci.PORT_POOL), list(range(20000, 30000)))
        for trial in range(TRIALS):
            pool = self.rng.sample(ci.PORT_POOL, 32)
            tcp = set(self.rng.sample(pool, 5))
            udp = set(self.rng.sample(pool, 5))
            expected = [p for p in reversed(pool) if p not in (tcp | udp)]
            opened, closed = [], []

            class FakeSocket:
                def __init__(self, family, kind):
                    self.kind = kind
                    opened.append(self)

                def __enter__(self):
                    return self

                def __exit__(self, *_):
                    closed.append(self)

                def bind(self, address):
                    host, port = address
                    if host != "127.0.0.1":
                        raise AssertionError("unexpected bind address")
                    if port in (tcp if self.kind == ci.socket.SOCK_STREAM else udp):
                        raise OSError("busy")

            counts = self.rng.choices(range(1, 8), k=3)
            with self.subTest(seed=SEED, trial=trial, batches=counts), \
                    patch.object(ci, "PORT_POOL", pool), patch.object(ci.socket, "socket", new=FakeSocket):
                ports = [p for count in counts for p in ci.free_ports(count)]
                self.assertEqual(ports, expected[:sum(counts)])
                self.assertEqual(len(ports), len(set(ports)))
                self.assertCountEqual(opened, closed)

    def test_known_source_survives_early_reset(self):
        # 6270d1b. A reset at connect or write still has a usable log key.
        ci = self.ci
        for trial in range(TRIALS):
            protocol = self.rng.choice(("tcp", "udp"))
            at = self.rng.choice(("connect", "sendall"))
            local, target = self.rng.sample(ci.PORT_POOL, 2)
            sock = Mock()
            getattr(sock, at).side_effect = ConnectionResetError()
            with self.subTest(seed=SEED, trial=trial, protocol=protocol, reset=at), \
                    patch.object(ci.socket, "socket", return_value=sock), \
                    patch.object(ci, "client_hello", return_value=b"fixture"), \
                    patch.object(ci, "free_ports", return_value=[local]):
                returned, source = ci.send(protocol, target, None if protocol == "udp" else "fixture.test")
                self.assertIs(returned, sock)
                self.assertEqual(source, local)
                sock.bind.assert_called_once_with(("127.0.0.1", local))
                sock.connect.assert_called_once_with(("127.0.0.1", target))
                self.assertEqual(sock.sendall.call_count, int(at == "sendall"))
                returned.close()

    def test_interleaved_logs_are_matched_to_their_own_sources(self):
        # 365acad, 949f9e2: each parser must ignore unrelated connections.
        ci = self.ci
        for trial in range(TRIALS):
            ports = self.rng.sample(ci.PORT_POOL, 4)
            query, other, third, absent = ports
            target = self.rng.choice(("proxy", "direct", "reject"))
            packet = self.rng.choice(("", "packet "))
            mode = "udp" if packet else "tcp"
            action = "block" if target == "reject" else target
            logs = {
                ci.mihomo_verdict: line(other, "IGNORED") + line(query, target.upper()),
                ci.xray_verdict: (f"from tcp:127.0.0.1:{third} accepted tcp:fixture.test:443 [a -> wrong]\n"
                                  f"from {mode}:127.0.0.1:{query} accepted {mode}:fixture.test:443 [b >> {action}]"),
                ci.sing_box_verdict: (
                    f"[7 0ms] inbound/direct[a]: inbound {packet}connection from 127.0.0.1:{query}\n"
                    f"[8 0ms] inbound/direct[b]: inbound connection from 127.0.0.1:{other}\n"
                    "[8 1ms] outbound/socks[wrong]: outbound connection\n" +
                    ("[7 3ms] => reject" if target == "reject"
                     else f"[7 3ms] outbound/socks[{target}]: outbound {packet}connection")),
            }
            for parser, log in logs.items():
                with self.subTest(seed=SEED, trial=trial, parser=parser.__name__, target=target):
                    self.assertEqual(parser(log, query), target)
                    self.assertIsNone(parser(log, absent))

    def test_silent_startup_retries_but_wrong_route_fails(self):
        # 4cfc69f. With no prior verdict, retry at most once per second.
        for trial in range(TRIALS):
            count = self.rng.randint(1, 6)
            ports = self.rng.sample(range(22000, 30000), count)
            route = self.rng.choice(("DIRECT", "REJECT", "PROXY"))
            timeline = [(i / 4, "") for i in range(4 * count - 3)]
            timeline.append((count - 0.5, line(ports[-1], route)))
            with self.subTest(seed=SEED, trial=trial, attempts=count, route=route):
                problems, sent = replay(self.ci, timeline, ports)
                self.assertEqual(sent, count)
                self.assertEqual(bool(problems), route != "PROXY")


def payload(items):
    return ("payload:\n" + "".join(f"  - '{s}'\n" for s in items)).encode()


class ExportProperties(unittest.TestCase):
    def setUp(self):
        self.rng = random.Random(SEED)

    def presets(self):
        # Include every supported combination even for a single seed.
        for trial in range(TRIALS):
            yield trial, dict(claude_ecosystem=bool(trial % 2), global_proxy=trial % 3 == 1,
                              external_first_xray=trial % 3 == 2)

    def test_client_precedence_with_varied_domain_lists(self):
        # 365acad, 949f9e2: Android deliberately places domains ahead of IPs.
        for trial, flags in self.presets():
            names = [f"domain:s{i}.example" for i in self.rng.sample(range(100), self.rng.randint(1, 12))]
            names.append("keyword:sample")
            self.rng.shuffle(names)
            with self.subTest(seed=SEED, trial=trial, flags=flags), \
                    patch.multiple(routing, CLAUDE_ECOSYSTEM_DOMAINS=names, CLAUDE_KEYWORDS=("sample",),
                                   CLAUDE_DOMAIN_NAMES=tuple(n[7:] for n in names if n.startswith("domain:"))):
                exports = {fmt: routing.export_client_rules(fmt, **flags)[0] for fmt in routing.CLIENT_FORMATS}
                clash = exports["clash"].splitlines()
                self.assertEqual(clash[-1], "  - MATCH,PROXY")
                route = json.loads(exports["singbox"])["route"]
                self.assertEqual(route["final"], "proxy")
                rules = route["rules"]
                sniff = rules.index({"action": "sniff"})
                prefix = [r for r in rules if r.get("action") == "reject"]
                self.assertEqual(sniff, 2 if flags["claude_ecosystem"] else 0)
                self.assertEqual(rules[:sniff], prefix)
                if flags["claude_ecosystem"]:
                    self.assertEqual(prefix[1]["ip_cidr"], routing.ANTHROPIC_IPV6_BLOCK)
                    self.assertEqual(prefix[0]["port"], [443])
                    self.assertEqual(rules[sniff + 1]["domain_keyword"], ["sample"])
                    self.assertEqual(rules[sniff + 1]["domain_suffix"], [
                        item.split(":")[1] for item in names if item.startswith("domain:")])
                    first_domain = min(i for i, text in enumerate(clash) if "DOMAIN-" in text)
                    for cidr in routing.ANTHROPIC_IPV6_BLOCK:
                        self.assertLess(clash.index(f"  - IP-CIDR6,{cidr},REJECT,no-resolve"), first_domain)
                else:
                    self.assertFalse(any("DOMAIN-" in text or "REJECT" in text for text in clash))
                for fmt in ("v2rayn", "v2rayng"):
                    rows = json.loads(exports[fmt], object_pairs_hook=routing.unique_json_object)
                    self.assertEqual((rows[-1]["outboundTag"], rows[-1]["port"]), ("proxy", "0-65535"))
                    self.assertTrue(all(r["enabled"] is True for r in rows))
                    if flags["claude_ecosystem"]:
                        block = next(i for i, r in enumerate(rows) if r.get("ip") == routing.ANTHROPIC_IPV6_BLOCK)
                        domains = next(i for i, r in enumerate(rows) if names[0] in r.get("domain", ()))
                        self.assertEqual(block < domains, fmt == "v2rayn")

    def test_rule_set_references_always_resolve_locally(self):
        # 949f9e2. The split presets must carry their own rule-set definitions.
        for trial, flags in self.presets():
            with self.subTest(seed=SEED, trial=trial, flags=flags):
                route = json.loads(routing.export_client_rules("singbox", **flags)[0])["route"]
                expected = [] if flags["global_proxy"] else ["geosite-cn", "geoip-cn"]
                if flags["external_first_xray"]:
                    expected.insert(0, "geosite-geolocation-!cn")
                self.assertEqual([tag for r in route["rules"] for tag in r.get("rule_set", [])], expected)
                self.assertEqual(route.get("rule_set", []), [
                    {"type": "local", "format": "binary", "tag": tag, "path": tag + ".srs"} for tag in expected])

    def test_refresh_preserves_prefix_and_deduplicates_in_input_order(self):
        # 334f955: a refreshed list must preserve the selected preset.
        for trial in range(TRIALS):
            eco = bool(trial % 2)
            names = [f"n{i}.example" for i in self.rng.sample(range(1000), 10)]
            items = self.rng.choices(names + ["+." + n.upper() for n in names], k=30)
            prefixes = [f"8.{i}.0.0/16" for i in self.rng.choices(range(20), k=20)]
            with self.subTest(seed=SEED, trial=trial, ecosystem=eco):
                domains = refresh.domain_entries(payload(items))
                networks = refresh.cidr_entries(payload(prefixes))
                expected = [("domain:" + s[2:].lower() if s.startswith("+.") else "full:" + s) for s in items]
                self.assertEqual(domains, list(dict.fromkeys(expected)))
                self.assertEqual(networks, list(dict.fromkeys(prefixes)))
                rows = refresh.compile_rules(domains, networks, claude_ecosystem=eco)
                self.assertEqual(rows[:-6], routing.ecosystem_prefix() if eco else [])
                self.assertEqual(rows[-3]["domain"], domains)
                self.assertEqual(rows[-2]["ip"], networks)
                self.assertEqual((rows[-1]["port"], rows[-1]["outboundTag"]), ("0-65535", "proxy"))

    def test_validate_rejects_type_order_and_duplicate_field_mutations(self):
        for trial, flags in self.presets():
            rows = routing.build_rules(**flags)
            i, j = self.rng.sample(range(len(rows)), 2)
            with self.subTest(seed=SEED, trial=trial, flags=flags, positions=(i, j)):
                rows[i]["remarks"] = f"fixture {self.rng.randint(0, 9999)}"
                routing.validate_rules(rows, **flags)
                mutated = rows.copy()
                mutated[i], mutated[j] = rows[j], rows[i]
                with self.assertRaises(ValueError):
                    routing.validate_rules(mutated, **flags)
                mutated[i] = dict(rows[i], enabled=self.rng.choice([1, 0, None, "true", [], {}]))
                mutated[j] = rows[j]
                with self.assertRaises(ValueError):
                    routing.validate_rules(mutated, **flags)
                field = self.rng.choice(sorted(rows[i]))
                body = json.dumps(rows[i])[:-1] + ", " + json.dumps(field) + ": null}"
                with self.assertRaises(ValueError):
                    json.loads("[" + body + "]", object_pairs_hook=routing.unique_json_object)


if __name__ == "__main__":
    unittest.main()
