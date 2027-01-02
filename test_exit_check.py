"""exit_check.py: the verdicts, and how the adapter and the DNS reply are read. No real network use."""

import errno
import os
from pathlib import Path
import socket
import threading
import unittest
from unittest.mock import patch

import exit_check as check


def seen(v4="tunnel", v6="none", up=True, reply="answered", changed=False):
    return {"ipv4": v4, "ipv6": v6, "tunnelUp": up, "reply": reply, "changed": changed}


class VerdictTests(unittest.TestCase):
    def title(self, **values):
        return check.judge(seen(**values))[:2]

    def test_normal_disconnected_and_hung(self):
        self.assertEqual(self.title(), ("good", "连接从代理网卡出去，代理程序有回应"))
        self.assertEqual(self.title(v4="direct", up=False, reply=None), ("bad", "没有走代理网卡"))
        self.assertEqual(self.title(reply="silent"), ("bad", "代理网卡还在，但没有回应"))
        self.assertEqual(self.title(v4="direct", reply=None), ("bad", "代理网卡开着，但连接没走它"))

    def test_an_answer_is_not_called_a_working_node(self):
        # With fake-ip the proxy program answers by itself, also when the node is dead.
        self.assertTrue(check.judge(seen())[2].startswith("没有测节点通不通"))
        self.assertIn("节点", check.CONSENT)

    def test_blocked_by_the_local_firewall(self):
        blocked = ("warn", "直连被本机防火墙拦住了")
        for up in (True, False, None):
            self.assertEqual(self.title(v4="blocked", up=up, reply=None), blocked)
            self.assertEqual(self.title(v4="blocked", v6="blocked", up=up, reply=None), blocked)
        self.assertEqual(self.title(v4="blocked", v6="tunnel"), blocked)
        # IPv6 kept in by the proxy's own strict routing is neither a leak nor unclear.
        level, title, text = check.judge(seen(v6="blocked"))
        self.assertEqual((level, title), ("good", "连接从代理网卡出去，代理程序有回应"))
        self.assertIn("IPv6 被本机防火墙拦着", text)
        # Only this program was refused; a browser may have its own permission.
        self.assertIn("leak-check.html", text)
        self.assertEqual(self.title(v6="blocked", reply="silent")[1], "代理网卡还在，但没有回应")
        # A block on one family never hides a direct path on the other.
        for v4, v6 in (("direct", "blocked"), ("blocked", "direct")):
            self.assertEqual(self.title(v4=v4, v6=v6, up=False, reply=None), ("bad", "没有走代理网卡"))

    def test_a_direct_path_is_never_called_protected(self):
        for v4 in ("direct", "tunnel", "blocked", "none"):
            for v6 in ("direct", "tunnel", "blocked", "none"):
                for up in (True, False, None):
                    level, _, text = check.judge(seen(v4=v4, v6=v6, up=up, reply="answered" if "tunnel" in (v4, v6) else None))
                    if "direct" in (v4, v6):
                        self.assertEqual(level, "bad")
                        self.assertNotRegex(text, "会被拦住|没有看到直连泄漏|不会漏")
                    if "代理网卡没在用" in text:
                        self.assertFalse(up is True or "tunnel" in (v4, v6))

    def test_ipv4_only_is_fine_and_is_said(self):
        self.assertIn("没有 IPv6 出口", check.judge(seen())[2])
        self.assertIn("IPv4 和 IPv6 都走代理网卡", check.judge(seen(v6="tunnel"))[2])

    def test_one_family_around_the_proxy_is_a_leak(self):
        self.assertEqual(self.title(v6="direct"), ("bad", "IPv6 没走代理网卡"))
        self.assertEqual(self.title(v4="direct", v6="tunnel"), ("bad", "IPv4 没走代理网卡"))
        # The leak is named even when the proxy hangs as well.
        self.assertEqual(self.title(v6="direct", reply="silent")[1], "IPv6 没走代理网卡")

    def test_missing_evidence_is_never_good(self):
        for values in ({"reply": None}, {"reply": "blocked"}, {"v4": "unknown"}, {"v6": "unknown"}, {"v4": "other"},
                       {"v6": "other"}, {"changed": True}, {"v4": "none"}, {"v4": "blocked"}, {"v4": "unknown", "v6": "blocked"}, {"v4": "other", "v6": "blocked"}, {"v4": "direct", "up": None, "changed": True}):
            with self.subTest(values):
                self.assertEqual(self.title(**values)[0], "warn")

    def test_makes_no_promise_about_accounts_or_regions(self):
        text = Path(check.__file__).read_text(encoding="utf-8")
        for word in ("封号", "风控", "时区", "地区"):
            self.assertNotIn(word, text)


class CollectTests(unittest.TestCase):
    def collect(self, paths, servers=(), replies=(), up=True, refused=False):
        """paths: function from address to kind. replies: what each asked server does."""
        asked = []

        def ask(server):
            asked.append(server)
            return replies[len(asked) - 1]

        with patch.object(check, "path", paths), patch.object(check, "_servers", lambda: list(servers)), \
                patch.object(check, "_refused", lambda family: refused), patch.object(check, "_ask", ask), patch.object(check.link, "observe_tunnel", lambda: up):
            return check.collect(), asked

    def test_only_servers_behind_the_tunnel_are_asked(self):
        def paths(address):
            return "none" if ":" in address else "direct" if address.startswith("192.168.") else "tunnel"
        result, asked = self.collect(paths, ("192.168.1.1", "198.18.0.2"), ("answered",))
        self.assertEqual((result["reply"], asked), ("answered", ["198.18.0.2"]))
        result, asked = self.collect(paths, ("192.168.1.1",))
        self.assertEqual((result["reply"], asked), (None, []))

    def test_second_server_is_asked_before_calling_it_hung(self):
        paths = lambda address: "tunnel"
        self.assertEqual(self.collect(paths, ("198.18.0.2", "8.8.8.8"), ("silent", "answered"))[0]["reply"], "answered")
        self.assertEqual(self.collect(paths, ("198.18.0.2", "8.8.8.8", "9.9.9.9"), ("silent", "silent"))[0]["reply"], "silent")

    def test_nothing_is_sent_without_a_tunnel(self):
        result, asked = self.collect(lambda a: "none" if ":" in a else "direct", ("192.168.1.1", "8.8.8.8"), up=False)
        self.assertEqual((asked, result["reply"], check.judge(result)[0]), ([], None, "bad"))

    def test_half_covered_address_space_counts_as_direct(self):
        half = lambda a: "none" if ":" in a else "tunnel" if a == check.DESTINATIONS["ipv4"][0] else "direct"
        self.assertEqual(self.collect(half)[0]["ipv4"], "direct")

    def test_a_direct_way_out_that_the_firewall_refuses_is_blocked(self):
        # Windows accepts the UDP connect although every packet is dropped, so the adapter alone says "direct".
        def paths(address):
            return "direct" if ":" not in address or address in check.DESTINATIONS["ipv6"] else "none"
        result, _ = self.collect(paths, up=False, refused=True)
        self.assertEqual((result["ipv4"], result["ipv6"]), ("blocked", "blocked"))
        result, _ = self.collect(lambda a: "direct" if ":" in a else "tunnel", ("198.18.0.2",), ("answered",), refused=True)
        self.assertEqual((result["ipv6"], check.judge(result)[0]), ("blocked", "good"))

    def test_refused_reads_the_tcp_error_only(self):
        for code, blocked in ((errno.EACCES, True), (10013, True), (errno.ECONNREFUSED, False), (errno.ENETUNREACH, False)):
            for family in check.RESERVED:
                # A computer without IPv6 cannot even make that socket, so the whole socket is a stand-in.
                with self.subTest((code, family)), patch.object(check.socket, "socket") as made:
                    sock = made.return_value.__enter__.return_value
                    sock.connect.side_effect = OSError(code, "x")
                    self.assertEqual(check._refused(family), blocked)
                    self.assertEqual(made.call_args.args[1], socket.SOCK_STREAM)
                    self.assertEqual(sock.connect.call_args.args[0], (check.RESERVED[family], check.PROBE_PORT))
        with patch.object(check.socket.socket, "connect", side_effect=TimeoutError):
            self.assertFalse(check._refused("ipv4"))

    def test_half_blocked_address_space_is_not_hidden(self):
        first = check.DESTINATIONS["ipv4"][0]
        for a, b, kind in (("blocked", "direct", "direct"), ("blocked", "tunnel", "blocked"), ("blocked", "none", "blocked"),
                           ("blocked", "unknown", "unknown"), ("blocked", "blocked", "blocked")):
            for one, two in ((a, b), (b, a)):
                with self.subTest((one, two)):
                    self.assertEqual(self.collect(lambda x: "none" if ":" in x else one if x == first else two, ("198.18.0.2",),
                                                  ("answered",))[0]["ipv4"], kind)

    def test_a_change_during_the_check_is_noticed(self):
        calls = []

        def paths(address):
            calls.append(address)
            return "none" if ":" in address else "tunnel" if len(calls) <= 5 else "direct"
        result, _ = self.collect(paths, ("198.18.0.2",), ("silent",))
        self.assertEqual(check.judge(result)[1], "检查途中网络变了")


class PathTests(unittest.TestCase):
    def test_no_route_and_other_errors_are_told_apart(self):
        for code, kind in ((errno.ENETUNREACH, "none"), (10051, "none"), (10065, "none"), (errno.EACCES, "blocked"), (errno.EPERM, "blocked"),
                           (10013, "blocked"), (errno.ENOBUFS, "unknown")):
            with self.subTest(code), patch.object(check.socket.socket, "connect", side_effect=OSError(code, "x")):
                self.assertEqual(check.path("1.1.1.1"), kind)

    def test_rules_that_block_only_dns_or_quic_are_not_met(self):
        asked = []
        with patch.object(check.socket.socket, "connect", side_effect=lambda target: asked.append(target[1]) or (_ for _ in ()).throw(OSError(errno.EACCES, "x"))):
            check.path("1.1.1.1")
        self.assertEqual(len(asked), 1)
        self.assertNotIn(asked[0], (53, 80, 443, 853))

    @unittest.skipIf(os.name == "nt", "reads the Linux and macOS commands")
    def test_unix_adapter_kinds(self):
        for name, kind in (("tun0", "tunnel"), ("utun4", "tunnel"), ("wlan0", "direct"), ("eth0", "direct"), ("docker0", "other"), ("ppp0", "other")):
            for system, replies in (
                    ("Linux", [b'[{"dst":"1.1.1.1","dev":"%s"}]' % name.encode(), b'[{"ifname":"%s"}]' % name.encode()]),
                    ("Darwin", [b"   route to: 1.1.1.1\n  interface: %s\n" % name.encode()])):
                if (name, system) == ("wlan0", "Darwin") or (name, system) == ("eth0", "Darwin"):
                    continue
                with self.subTest((name, system)), patch.object(check.platform, "system", lambda: system), \
                        patch.object(check.link, "_read", side_effect=replies):
                    self.assertEqual(check._unix_kind("1.1.1.1"), kind)

    def test_windows_adapter_kinds(self):
        def row(alias, description, hardware=0):
            made = check.link._InterfaceRow(flags=hardware)
            for field, text in ((made.alias, alias), (made.description, description)):
                for i, char in enumerate(text):
                    field[i] = ord(char)
            return made
        for args, kind in ((("WLAN", "Intel Wi-Fi", 1), "direct"), (("singbox_tun", "sing-tun Tunnel"), "tunnel"),
                           (("xray_tun", "Xray Tunnel"), "tunnel"), (("以太网 3", "Wintun Userspace Tunnel"), "tunnel"),
                           (("vEthernet (外部)", "Hyper-V Virtual Ethernet Adapter #2"), "direct"),
                           (("NordLynx", "NordLynx Tunnel"), "other"), (("PPPoE", "WAN Miniport (PPPOE)"), "other"),
                           (("ppp0", "dial-up"), "other")):
            with self.subTest(args):
                self.assertEqual(check._windows_kind(row(*args)), kind)

    @unittest.skipUnless(os.name == "nt", "Windows routing table")
    def test_real_windows_reads_work_without_a_tunnel(self):
        self.assertIn(check.path("1.1.1.1"), ("direct", "tunnel", "other"))
        self.assertEqual(check._windows_kind(check._windows_row(check._windows_interface("1.1.1.1"))), check.path("1.1.1.1"))
        self.assertTrue(check._servers())


class QuestionTests(unittest.TestCase):
    def serve(self, answer):
        server = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        server.bind(("127.0.0.1", 0))
        server.settimeout(0.05)
        questions, done = [], threading.Event()

        def run():
            try:
                while not done.is_set():
                    try:
                        data, client = server.recvfrom(512)
                    except TimeoutError:
                        continue
                    questions.append(data)
                    for reply in answer(data):
                        server.sendto(reply, client)
            except OSError:
                pass
        thread = threading.Thread(target=run, daemon=True)
        thread.start()
        with patch.object(check, "WAIT", 0.2):
            state = check._ask("127.0.0.1", server.getsockname()[1])
        done.set()
        thread.join(6)
        server.close()
        return state, questions

    def test_any_reply_to_our_question_counts(self):
        # "No such name" (rcode 3) and a made-up fake-ip address both prove that someone answered.
        state, questions = self.serve(lambda q: [q[:2] + b"\x81\x83" + q[4:]])
        self.assertEqual(state, "answered")
        self.assertEqual(questions[0][12:13], b"\x10")
        self.assertTrue(questions[0].endswith(b"\x07example\x03com\x00\x00\x01\x00\x01"))

    def test_silence_and_foreign_packets_do_not_count(self):
        state, questions = self.serve(lambda q: [])
        self.assertEqual((state, len(questions)), ("silent", check.TRIES))
        # A new name each time a check runs, so no cache between can answer for the proxy.
        self.assertNotEqual(questions[0][12:29], self.serve(lambda q: [])[1][0][12:29])
        self.assertEqual(self.serve(lambda q: [bytes([q[0] ^ 1]) + q[1:2] + b"\x81\x80" + q[4:]])[0], "silent")
        self.assertEqual(self.serve(lambda q: [q])[0], "silent")

    def test_a_local_block_is_not_a_hang(self):
        with patch.object(check.socket.socket, "send", side_effect=OSError(errno.EACCES, "x")), patch.object(check, "WAIT", 0.1):
            self.assertEqual(check._ask("127.0.0.1", 9), "blocked")


if __name__ == "__main__":
    unittest.main()
