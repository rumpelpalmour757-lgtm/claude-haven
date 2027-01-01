"""Offline client logs and socket doubles for the route-checking harness."""

from contextlib import redirect_stdout
import io
import unittest
from unittest.mock import Mock, patch

from test_routing_properties import FULL_REPO, line, load_ci


@unittest.skipUnless(FULL_REPO, "Release archives exclude tools/ci/routing_live.py")
class ProbeOrderTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.ci = load_ci()

    def test_first_verdict_wins_in_either_direction_for_all_clients(self):
        ci = self.ci
        # Start order: 22001 then 22002. The first verdict belongs to 22002.
        for first, later in (("direct", "proxy"), ("proxy", "direct")):
            logs = {
                ci.sing_box_verdict: (
                    "[1 0ms] inbound/direct[a]: inbound connection from 127.0.0.1:22001\n"
                    "[2 0ms] inbound/direct[a]: inbound connection from 127.0.0.1:22002\n"
                    "[9 0ms] inbound/direct[b]: inbound connection from 127.0.0.1:22003\n"
                    "[9 1ms] => reject\n"
                    f"[2 1ms] outbound/socks[{first}]: outbound connection\n"
                    f"[1 5ms] outbound/socks[{later}]: outbound connection\n"),
                ci.xray_verdict: (
                    "from tcp:127.0.0.1:22003 accepted tcp:fixture.test:443 [b >> block]\n"
                    f"from tcp:127.0.0.1:22002 accepted tcp:fixture.test:443 [a -> {first}]\n"
                    f"from tcp:127.0.0.1:22001 accepted tcp:fixture.test:443 [a >> {later}]\n"),
                ci.mihomo_verdict: line(22003, "REJECT") + line(22002, first.upper()) + line(22001, later.upper()),
            }
            for parser, log in logs.items():
                with self.subTest(parser=parser.__name__, first=first):
                    self.assertEqual(parser(log, {22001, 22002}), first)
                    self.assertEqual(parser(log, 22001), later)
                    self.assertEqual(parser(log, 22003), "reject")

    def test_socket_is_closed_on_early_exit_before_handoff(self):
        ci = self.ci
        for stage in ("settimeout", "allocate", "connect", "hello", "sendall"):
            sock = Mock()
            with self.subTest(stage=stage), patch.object(ci.socket, "socket", return_value=sock), \
                    patch.object(ci, "free_ports", return_value=[22001]) as allocate, \
                    patch.object(ci, "client_hello", return_value=b"hello") as hello:
                operation = {"allocate": allocate, "hello": hello, "settimeout": sock.settimeout,
                             "connect": sock.connect, "sendall": sock.sendall}[stage]
                operation.side_effect = TimeoutError("fixture")
                with self.assertRaises(TimeoutError):
                    ci.send("tcp", 21000, "fixture.test")
                sock.close.assert_called_once_with()

    def test_silent_timeout_closes_every_outstanding_attempt(self):
        ci = self.ci
        sockets = [Mock(), Mock()]
        now = 0

        def wait_for(find, _name):
            nonlocal now
            for now in (0, 0.5, 1, 1.5):
                self.assertIsNone(find(""))
            raise AssertionError("fixture timeout")

        row = ("fixture", "tcp", ci.OTHER_IP, "fixture.test", "proxy")
        with patch.object(ci.time, "monotonic", new=lambda: now), redirect_stdout(io.StringIO()), \
                patch.object(ci, "send", side_effect=list(zip(sockets, [22001, 22002]))), \
                self.assertRaisesRegex(AssertionError, "fixture timeout"):
            ci.check_probes(Mock(wait_for=wait_for), [row], [21000], ci.mihomo_verdict)
        for sock in sockets:
            sock.close.assert_called_once_with()


if __name__ == "__main__":
    unittest.main()
