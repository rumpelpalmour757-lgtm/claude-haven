"""Protection checks. No real exit, account, system settings or external connections."""
import asyncio
from contextlib import redirect_stderr, redirect_stdout
from io import StringIO
import json
from pathlib import Path
import random
import ssl
import tempfile
from threading import Event
import unittest
from unittest.mock import AsyncMock, MagicMock, patch

import haven_guard as h
import build_routing
from mobile.validate_android_v2rayng import validate_v2rayng_rules
import risk_model
import routing_validation
from test_routing_properties import SEED


IP = "8.8.8.8"


class ProtectionRules(unittest.TestCase):
    def test_dedicated_rules_include_both_paths_and_no_direct(self):
        before = build_routing.ecosystem_prefix()
        rules = h.guard_rules()
        self.assertEqual(rules[2]["domain"], before[2]["domain"] + ["full:" + h.PROBE_HOST])
        self.assertTrue(routing_validation.has_explicit_proxy_fallback(rules))
        routing_validation.validate_ecosystem_priority(rules)
        self.assertNotIn("direct", {r["outboundTag"] for r in rules})
        self.assertEqual(build_routing.ecosystem_prefix(), before)
        self.assertEqual(rules, h.guard_rules())
        with tempfile.TemporaryDirectory() as root:
            path = Path(root).resolve() / "guard.json"
            path.write_text(json.dumps(rules), encoding="utf8")
            result = risk_model.inspect_routing_file(path)
            self.assertTrue(result["valid"] and result["hasExplicitProxyFallback"])

    def test_mobile_rejects_early_direct_even_if_all_mandatory_rules_are_present(self):
        rules = json.loads((Path(__file__).parent / "mobile/android-v2rayng-claude-routing.json").read_bytes())
        self.assertEqual(validate_v2rayng_rules(rules), len(rules))
        for index in range(4):
            changed = rules.copy()
            changed.insert(index, {"enabled": True, "domain": ["domain:claude.ai"], "outboundTag": "direct"})
            with self.assertRaises(ValueError):
                validate_v2rayng_rules(changed)

    def test_domain_boundary_is_by_label_and_only_port_443(self):
        rng = random.Random(SEED)
        def request(host, port="443"):
            return h._destination(f"CONNECT {host}:{port} HTTP/1.1\r\nHost: ignored.test\r\n\r\n".encode())

        for domain in sorted(h.DOMAINS):
            prefix = f"app-{rng.randrange(10000)}"
            self.assertEqual(request(domain.upper()), domain)
            self.assertEqual(request(prefix + "." + domain), prefix + "." + domain)
            for other in (prefix + domain, domain + ".invalid", prefix + ".." + domain, "@" + domain,
                          "a" * 64 + "." + domain, "ü." + domain, domain + "/"):
                self.assertIsNone(request(other))
            self.assertIsNone(request(domain, str(rng.choice([0, 80, 8443, 65536]))))
        for other in ("browser-intake.invalid", "127.0.0.1", "[::1]", "localhost", h.PROBE_HOST):
            self.assertIsNone(request(other))

    def test_invalid_settings_never_start_a_listener(self):
        for bad in (IP + " ", None, True, 1, "10.0.0.1", "127.0.0.1", "224.0.0.1", "::1", "100.64.0.1"):
            with self.assertRaises(ValueError):
                h.Guard(proxy_port=10809, expected_ip=bad)
        for bad in (0, True, 3.14, "10809", None, 65536, h.DEFAULT_PORT):
            with self.assertRaises(ValueError):
                h.Guard(proxy_port=bad, expected_ip=IP)

    @patch.object(h.http.client, "HTTPSConnection")
    def test_probe_uses_only_the_selected_proxy_and_validates_server_tls(self, https):
        connection = https.return_value
        response = connection.getresponse.return_value.__enter__.return_value
        response.status = 200
        response.length = len(IP)
        response.read.return_value = IP.encode()
        self.assertEqual(h._read_exit(10809), IP)
        self.assertEqual(https.call_args.args, ("127.0.0.1", 10809))
        self.assertEqual(https.call_args.kwargs["timeout"], h.TIMEOUT)
        context = https.call_args.kwargs["context"]
        self.assertTrue(context.check_hostname)
        self.assertEqual(context.verify_mode, ssl.CERT_REQUIRED)
        connection.set_tunnel.assert_called_once_with(h.PROBE_HOST, 443)
        connection.request.assert_called_once_with("GET", "/", headers={"Host": h.PROBE_HOST, "Connection": "close"})
        connection.close.assert_called_once()
        for status, length, raw in ((302, 7, IP.encode()), (200, 9, IP.encode()), (200, None, b"1" * 65),
                                    (200, None, b"127.0.0.1"), (200, None, b"8.8.8.8\n1.1.1.1"), (200, 0, b"")):
            response.status, response.length, response.read.return_value = status, length, raw
            with self.assertRaises((ValueError, OSError)):
                h._read_exit(10809)
        with h._PROBE_SLOT, self.assertRaises(OSError):
            h._read_exit(10809)
        self.assertEqual(https.call_count, 7)

    def test_cli_no_implicit_network_no_implicit_apply_and_no_ip_in_output(self):
        output = StringIO()
        argv = ["--expected-ip", IP, "--proxy-port", "10809"]
        with redirect_stdout(output), redirect_stderr(output), \
                patch.object(h.taipei_time, "check", return_value={"matched": True, "message": "ok"}), \
                patch.object(h.taipei_time, "apply") as apply, \
                patch.object(h, "probe_exit", new_callable=AsyncMock, return_value="1.1.1.1") as probe, \
                patch.object(h.asyncio, "start_server") as listener:
            self.assertEqual(h.main(argv), 0)
            for bad in (["--serv"], ["--check-ex"], ["--serve", "--listen-port", "0"]):
                with self.assertRaises(SystemExit):
                    h.main(bad + argv)
            probe.assert_not_called()
            self.assertEqual(h.main(["--check-exit"] + argv), 2)
            probe.assert_awaited_once_with(10809)
            listener.assert_not_called()
            apply.assert_not_called()
        self.assertNotIn(IP, output.getvalue())
        self.assertNotIn("1.1.1.1", output.getvalue())


class GuardState(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.guard = h.Guard(proxy_port=10809, expected_ip=IP)
        for name, owner, value in (("probe_exit", h, IP), ("check", h.taipei_time, {"matched": True})):
            obj = patch.object(owner, name, return_value=value)
            setattr(self, name, obj.start())
            self.addCleanup(obj.stop)

    async def test_stale_and_suspended_samples_fail_closed_until_fresh(self):
        with patch.object(h, "time") as clock, patch.object(h, "_since_boot") as boot:
            for elapsed, age in ((0, -1), (-1, 0), (3, 0), (4, 20), (h.MAX_AGE, h.MAX_AGE)):
                clock.monotonic.return_value = boot.return_value = 0
                self.assertTrue(await self.guard.refresh())
                clock.monotonic.return_value = age
                boot.return_value = elapsed
                self.assertFalse(self.guard._allowed())
                clock.monotonic.return_value = boot.return_value = 1
                self.assertFalse(self.guard._allowed())
                self.assertTrue(await self.guard.refresh())

    async def test_corrected_wall_clock_does_not_cut_anything(self):
        # On main a correction of more than two seconds stopped everything for about 27 seconds.
        self.assertTrue(await self.guard.refresh())
        now = h.time.time()
        for jump in (-7200, -3, 3, 7200):
            with patch.object(h.time, "time", return_value=now + jump):
                self.assertTrue(self.guard._allowed())

    async def test_waking_up_checks_again_at_once(self):
        # The old schedule would have slept on for up to half a minute.
        self.assertTrue(await self.guard.refresh())
        monitor = asyncio.create_task(self.guard._monitor())
        try:
            await asyncio.sleep(.05)
            calls = self.probe_exit.await_count
            with patch.object(h, "_since_boot", return_value=h._since_boot() + 600):
                self.assertFalse(self.guard._allowed())
            for _ in range(100):
                await asyncio.sleep(.02)
                if self.guard._allowed():
                    break
            self.assertTrue(self.guard._allowed())
            self.assertEqual(self.probe_exit.await_count, calls + 1)
        finally:
            monitor.cancel()
            await asyncio.gather(monitor, return_exceptions=True)

    async def test_an_answer_that_is_no_public_ipv4_cuts_at_once_but_no_answer_does_not(self):
        for text, error in ((b"2606:4700::1", h.WrongExit), (b"10.1.2.3", h.WrongExit), (b"<html>", ValueError)):
            response = MagicMock(status=200, length=len(text))
            response.read.return_value = text
            with patch.object(h.http.client, "HTTPSConnection") as conn, self.assertRaises(error):
                conn.return_value.getresponse.return_value.__enter__.return_value = response
                h._query_exit(10809)
            self.probe_exit.side_effect = None
            self.assertTrue(await self.guard.refresh())
            self.probe_exit.side_effect = error
            self.assertFalse(await self.guard.refresh())
            self.assertEqual(self.guard._allowed(), error is ValueError)

    async def test_wrong_time_zone_blocks_before_any_exit_probe(self):
        self.assertTrue(await self.guard.refresh())
        for unavailable in (None, {"matched": 1}, {"matched": False}, {}):
            self.check.return_value = unavailable
            self.assertFalse(await self.guard.refresh())
            self.assertFalse(self.guard._allowed())
        self.probe_exit.assert_awaited_once()

    async def test_interrupted_check_invalidates_last_success_and_a_timeout_does_not(self):
        for issue in (asyncio.TimeoutError, asyncio.CancelledError):
            self.probe_exit.side_effect = None
            self.assertTrue(await self.guard.refresh())
            self.probe_exit.side_effect = issue
            if issue == asyncio.CancelledError:
                with self.assertRaises(issue):
                    await self.guard.refresh()
            else:
                self.assertFalse(await self.guard.refresh())
            self.assertEqual(self.guard._allowed(), issue == asyncio.TimeoutError)

    async def test_stop_while_first_check_is_pending_closes_listener(self):
        stop = Event()
        started = asyncio.Event()

        async def stall(port):
            started.set()
            await asyncio.Event().wait()

        self.probe_exit.side_effect = stall
        guard = h.Guard(proxy_port=10809, expected_ip=IP, listen_port=0)
        task = asyncio.create_task(h.run(guard, stop))
        try:
            await asyncio.wait_for(started.wait(), 3)
        finally:
            stop.set()
            await asyncio.wait_for(task, 3)
        self.assertFalse(guard._server.is_serving())
        self.assertFalse(guard._allowed())
