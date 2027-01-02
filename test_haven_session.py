"""Dedicated launcher regression tests. All network traffic stays on loopback."""
import asyncio
import os
import threading
import time
import unittest
from unittest.mock import patch, AsyncMock

import haven_guard as relay
import haven_session as hs
import haven_start as start
import taipei_time as tz


class ClientTests(unittest.TestCase):
    def test_daily_account_or_missing_policy_never_even_contacts_the_listener(self):
        with patch.object(start, "platform_filter") as rules, patch.object(start, "contact") as call:
            for bad in (False, None, 1, "true"):
                rules.return_value.check.return_value = bad
                self.assertFalse(start.renew())
            rules.return_value.check.side_effect = OSError
            self.assertFalse(start.renew())
            call.assert_not_called()

    def test_launch_rechecks_even_when_previously_allowed(self):
        with patch.object(start, "renew", side_effect=[True, False]), patch.object(start, "launch") as launch:
            self.assertTrue(start.renew())
            with self.assertRaises(start.StartError):
                start.start_app("browser")
            launch.assert_not_called()

    def test_only_explicit_taipei_with_automatic_off_passes(self):
        with patch.object(tz, "apply") as apply:
            for name in ("Darwin", "Windows", "Linux"):
                for zone in (True, False):
                    for offset in (True, False):
                        for automatic in (True, False, None):
                            with patch.object(tz.platform, "system", return_value=name), \
                                    patch.object(tz, "_observe", return_value=tz._State(zone, offset, automatic)):
                                self.assertEqual(hs.fixed_taipei(), name != "Linux" and zone and offset and automatic is False)
            apply.assert_not_called()

    def test_no_plain_http_success_or_replayed_response(self):
        key, nonce = os.urandom(32), os.urandom(32).hex().encode("ascii")
        response = hs.reply(key, nonce, True)
        self.assertTrue(hs.ready(key, nonce, response))
        self.assertNotIn(key, response)
        for message in (response[:-1], response + b"x", hs.reply(key, nonce, False),
                        hs.reply(os.urandom(32), nonce, True), hs.reply(key, nonce[::-1], True),
                        b"HTTP/1.1 200 OK\r\n\r\n"):
            self.assertFalse(hs.ready(key, nonce, message))


class BrokerTests(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.key = os.urandom(32)
        self.upstream = await asyncio.start_server(self.echo, relay.LOOPBACK, 0)
        self.addAsyncCleanup(self.close_upstream)
        self.count = 0
        self.port = self.upstream.sockets[0].getsockname()[1]
        self.guard = hs.SessionGuard(self.key, proxy_port=self.port, expected_ip="8.8.8.8", listen_port=0)
        probe = patch.object(relay, "probe_exit", new_callable=AsyncMock, return_value="8.8.8.8")
        self.probe = probe.start()
        self.addCleanup(probe.stop)
        zone = patch.object(tz, "check", return_value={"matched": True})
        zone.start()
        self.addCleanup(zone.stop)

    async def close_upstream(self):
        self.upstream.close()
        await self.upstream.wait_closed()

    async def echo(self, reader, writer):
        self.count += 1
        try:
            await relay._header(reader)
            await relay._reply(writer, b"200 OK")
            while chunk := await reader.read(65536):
                writer.write(chunk)
                await writer.drain()
        finally:
            writer.close()

    async def connect(self):
        reader, writer = await asyncio.open_connection(relay.LOOPBACK, self.guard.port)
        writer.write(b"CONNECT claude.ai:443 HTTP/1.1\r\n\r\n")
        await writer.drain()
        self.addCleanup(writer.close)
        return reader, writer, await relay._header(reader)

    async def request(self, key=None):
        return await asyncio.to_thread(start.contact, self.key if key is None else key, self.guard.port)

    async def test_no_exit_probe_before_authenticated_lease_or_policy(self):
        async with self.guard as g:
            self.assertFalse(await self.request())
            self.assertIn(b"503", (await self.connect())[2])
            g.attest(True)
            self.assertFalse(await self.request(os.urandom(32)))
            await g.refresh()
            self.probe.assert_not_called()
            self.assertEqual(self.count, 0)

    async def test_revoke_between_success_and_expiry_closes_active_sessions(self):
        async with self.guard as g:
            g.attest(True)
            self.assertFalse(await self.request())
            await g.refresh()
            self.assertTrue(await self.request())
            reader, writer, status = await self.connect()
            self.assertIn(b"200", status)
            writer.write(b"active")
            await writer.drain()
            self.assertEqual(await reader.readexactly(6), b"active")
            g.attest(False)
            self.assertFalse(await self.request())
            self.assertEqual(await asyncio.wait_for(reader.read(), 2), b"")
            self.assertIn(b"503", (await self.connect())[2])

    async def test_stale_lease_no_silent_resume_or_freshening_by_control_request(self):
        async with self.guard as g:
            for attr in ("policy_at", "client_at"):
                g.attest(True)
                await self.request()
                await g.refresh()
                self.assertTrue(await self.request())
                # A signed heartbeat can start a NEW check. While that
                # check is outstanding the prior result must be unusable.
                resume = asyncio.Event()
                async def pending(_):
                    await resume.wait()
                    return "8.8.8.8"
                self.probe.side_effect = pending
                setattr(g, attr, time.monotonic() - 120)
                try:
                    self.assertFalse(await self.request())
                    self.assertIn(b"503", (await self.connect())[2])
                    self.assertFalse(g._allowed())
                finally:
                    resume.set()
                    self.probe.side_effect = None
            self.assertEqual(self.count, 0)

    async def test_early_and_late_policy_events_cannot_authorize_an_old_probe(self):
        async with self.guard as g:
            g.attest(True)
            await self.request()
            async def slow(_):
                g.attest(False)
                g.attest(True)
                return "8.8.8.8"
            self.probe.side_effect = slow
            self.assertFalse(await g.refresh())
            self.assertFalse(await self.request())


    async def test_full_tunnel_capacity_cannot_starve_the_heartbeat(self):
        async with self.guard as g:
            g.attest(True)
            await self.request()
            await g.refresh()
            with patch.object(relay, "MAX_TUNNELS", 1):
                reader, writer, status = await self.connect()
                self.assertIn(b"200", status)
                await asyncio.sleep(.02)
                self.assertTrue(await self.request())
                self.assertIn(b"503", (await self.connect())[2])
                writer.write(b"alive")
                await writer.drain()
                self.assertEqual(await asyncio.wait_for(reader.readexactly(5), 2), b"alive")
                self.assertEqual(self.count, 1)

    async def test_new_lease_wakes_monitor_even_after_an_outage_during_good_interval(self):
        async with self.guard as g:
            for _ in range(2):
                g.attest(True)
                self.assertFalse(await self.request())
                async def wait():
                    while not g._allowed():
                        await asyncio.sleep(.01)
                await asyncio.wait_for(wait(), 2)
                self.assertTrue(await self.request())
                g.attest(False)
            self.assertEqual(self.probe.await_count, 2)

    async def test_installer_checks_real_broker_without_starting_an_exit_probe(self):
        from pathlib import Path
        import tempfile
        import haven_service
        async with self.guard as g:
            g.attest(True)
            with tempfile.TemporaryDirectory() as d, patch.object(relay, "DEFAULT_PORT", g.port):
                folder = Path(d)
                (folder / "launch.key").write_bytes(self.key)
                await asyncio.wait_for(asyncio.to_thread(haven_service._wait_listener, folder), 4)
            self.assertIsNone(g.client_at)
            self.assertFalse(g._allowed())
            self.probe.assert_not_called()


    async def test_hanging_system_query_is_asked_again_without_ending_the_service(self):
        release = threading.Event()
        self.addCleanup(release.set)
        calls = []

        def query():
            calls.append(1)
            if 2 < len(calls) < 5:
                release.wait(30)
            return True

        with patch.object(hs, "POLICY_SECONDS", .2), patch.object(hs, "STUCK_SECONDS", .5):
            task = asyncio.create_task(hs.supervise(self.guard, query, delay=.01))
            try:
                await asyncio.sleep(.4)
                self.assertIsNone(self.guard.policy_at)  # Closed while nobody answers.
                for _ in range(200):
                    await asyncio.sleep(.02)
                    if len(calls) > 6:
                        break
                self.assertIsNotNone(self.guard.policy_at)
                self.assertFalse(task.done())
            finally:
                task.cancel()
                await asyncio.gather(task, return_exceptions=True)

    async def test_stuck_queries_are_limited_and_the_old_one_may_still_answer(self):
        release = threading.Event()
        self.addCleanup(release.set)
        calls = []

        def query():
            calls.append(1)
            release.wait(30)
            return True

        with patch.object(hs, "POLICY_SECONDS", .05), patch.object(hs, "STUCK_SECONDS", .1):
            task = asyncio.create_task(hs.supervise(self.guard, query, delay=.01, spare=3))
            try:
                await asyncio.sleep(1.5)
                self.assertEqual(len(calls), 4)
                self.assertIsNone(self.guard.policy_at)
                release.set()
                await asyncio.sleep(.3)
                self.assertIsNotNone(self.guard.policy_at)
            finally:
                task.cancel()
                await asyncio.gather(task, return_exceptions=True)

    async def test_late_system_answer_is_dropped_and_the_next_one_counts(self):
        calls = []

        def query():
            calls.append(1)
            time.sleep(.5 if len(calls) == 1 else 0)
            return True

        with patch.object(hs, "POLICY_SECONDS", .2):
            task = asyncio.create_task(hs.supervise(self.guard, query, delay=.01))
            try:
                await asyncio.sleep(.35)
                self.assertIsNone(self.guard.policy_at)
                await asyncio.sleep(.4)
                self.assertIsNotNone(self.guard.policy_at)
            finally:
                task.cancel()
                await asyncio.gather(task, return_exceptions=True)

    async def test_shutdown_during_wakeup_does_not_lose_cancellation(self):
        # In Python 3.10, if the inner wait is ready but the outer wait
        # has not resumed, wait_for can accidentally swallow cancellation.
        g = self.guard
        async with g:
            monitor = g._background[0]
            await asyncio.sleep(0)
            await asyncio.sleep(0)
            g._wake.set()
            asyncio.get_running_loop().call_soon(monitor.cancel)
            done, _ = await asyncio.wait({monitor}, timeout=.5)
            self.assertIn(monitor, done)
