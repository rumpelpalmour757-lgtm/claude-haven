"""Boot and uplink changes on an unattended machine. Loopback traffic only."""
import asyncio
import os
import threading
import time
import unittest
from unittest.mock import AsyncMock, Mock, patch

import haven_guard as relay
import haven_service as service
import haven_session as session
import haven_start as start


class NetworkApproval(unittest.TestCase):
    def test_boot_offline_wifi_mobile_handover_and_reconnect(self):
        with patch.object(service, "platform_filter") as driver, patch.object(service, "approved", return_value=True):
            driver.return_value.network_token.side_effect = [
                None, b"", False, OSError(), b"wifi", b"wifi", b"mobile", b"mobile", None,
                b"mobile", b"ethernet", b"ethernet", "unknown", b"wifi",
            ]
            approve = service.NetworkApproval()
            self.assertEqual([approve() for _ in range(14)], [
                False, False, False, False, True, True, False, True, False,
                True, False, True, False, True,
            ])

    def test_a_late_stuck_query_neither_hides_a_network_change_nor_invents_one(self):
        # The query given up as stuck returns after newer ones, with the new or with the old network.
        for late in (b"mobile", b"wifi"):
            with self.subTest(late=late), patch.object(service, "approved", return_value=True), \
                    patch.object(service, "platform_filter") as driver:
                reading, release = threading.Event(), threading.Event()
                self.addCleanup(release.set)
                token = driver.return_value.network_token
                approve = service.NetworkApproval()
                token.return_value = b"wifi"
                self.assertTrue(approve())

                def stuck():
                    reading.set()
                    release.wait(10)
                    return late

                token.side_effect = stuck
                answers = []
                old = threading.Thread(target=lambda: answers.append(approve()))
                old.start()
                self.assertTrue(reading.wait(5))
                entered, go = threading.Event(), threading.Event()

                def fresh():
                    entered.set()
                    go.wait(10)
                    return b"mobile"

                token.side_effect = fresh
                new = threading.Thread(target=lambda: answers.append(approve()))
                new.start()
                self.assertTrue(entered.wait(5))
                release.set()
                old.join(5)
                self.assertEqual(answers, [False])
                go.set()
                new.join(5)
                self.assertEqual(answers, [False, False])  # wifi to mobile: seen exactly once
                token.side_effect = None
                token.return_value = b"mobile"
                self.assertTrue(approve())

    def test_connection_cannot_override_timezone_or_account_policy(self):
        with patch.object(service, "platform_filter") as driver, patch.object(service, "fixed_taipei") as zone:
            driver.return_value.network_token.return_value = b"wifi"
            driver.return_value.verify.return_value = False
            zone.return_value = True
            approve = service.NetworkApproval()
            self.assertFalse(approve())
            driver.return_value.verify.return_value = True
            for state in (False, None, 1, "yes", True):
                zone.return_value = state
                self.assertEqual(approve(), state is True)
            driver.return_value.network_token.side_effect = TimeoutError
            self.assertFalse(approve())

    def test_both_services_are_started_by_the_machine_not_a_user(self):
        import plistlib
        from pathlib import Path
        from xml.etree import ElementTree as ET
        args = (Path("python"), Path("guard"))
        xml = ET.fromstring(service.task_xml(*args))
        self.assertIsNotNone(xml.find(".//{*}BootTrigger"))
        self.assertIsNone(xml.find(".//{*}LogonTrigger"))
        self.assertEqual(xml.findtext(".//{*}DisallowStartIfOnBatteries"), "false")
        self.assertEqual(xml.findtext(".//{*}StopIfGoingOnBatteries"), "false")
        job = plistlib.loads(service.mac_job(*args))
        self.assertTrue(job["KeepAlive"])
        self.assertNotIn("LimitLoadToSessionType", job)
        self.assertTrue(job["ProgramArguments"][-1] == "--supervise")


class BootTests(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.key = os.urandom(32)
        self.expected = "8.8.8.8"
        self.guard = session.SessionGuard(self.key, proxy_port=8080, expected_ip=self.expected,
                                          listen_port=0, automatic=True)
        probe = patch.object(relay, "probe_exit", new_callable=AsyncMock, return_value=self.expected)
        self.probe = probe.start()
        self.addCleanup(probe.stop)
        zone = patch.object(relay.taipei_time, "check", return_value={"matched": True})
        zone.start()
        self.addCleanup(zone.stop)

    async def wait_ready(self):
        async def wait():
            while not self.guard._validated():
                await asyncio.sleep(.01)
        await asyncio.wait_for(wait(), 2)

    async def authorize(self):
        return await asyncio.to_thread(start.contact, self.key, self.guard.port)

    async def test_network_up_checks_before_login_but_never_forwards_ordinary_clients(self):
        async with self.guard as g:
            g.attest(False)
            self.assertFalse(await g.refresh())
            self.probe.assert_not_awaited()
            g.attest(True)
            await self.wait_ready()
            self.probe.assert_awaited_once()
            self.assertIsNone(g.client_at)
            self.assertFalse(g._allowed())
            reader, writer = await asyncio.open_connection(relay.LOOPBACK, g.port)
            try:
                writer.write(b"CONNECT claude.ai:443 HTTP/1.1\r\n\r\n")
                await writer.drain()
                self.assertIn(b"503", await asyncio.wait_for(relay._header(reader), 2))
            finally:
                writer.close()
            self.assertTrue(await self.authorize())
            self.probe.assert_awaited_once()
            self.assertTrue(g._allowed())

    async def test_stable_wifi_does_not_revoke_and_handover_rechecks_before_reopening(self):
        async with self.guard as g:
            g.attest(True)
            await self.wait_ready()
            self.assertTrue(await self.authorize())
            active = Mock()
            g._sessions.add(active)
            try:
                for _ in range(100):
                    g.attest(True)
                    self.assertTrue(g._allowed())
                active.cancel.assert_not_called()
                g.attest(False)
                active.cancel.assert_called_once_with()
            finally:
                g._sessions.remove(active)
            self.assertFalse(g._allowed())
            self.assertIsNone(g._checked)
            g.attest(True)
            await self.wait_ready()
            self.assertFalse(g._allowed())
            self.assertTrue(await self.authorize())
            self.assertEqual(self.probe.await_count, 2)
            g.client_at = time.monotonic() - 100
            self.assertFalse(g._allowed())
            self.assertIsNone(g.client_at)

    async def test_offline_during_unattended_probe_invalidates_even_a_late_success(self):
        async def switch(_):
            self.guard.attest(False)
            self.guard.attest(True)
            return self.expected
        self.probe.side_effect = switch
        self.guard.attest(True)
        self.assertFalse(await self.guard.refresh())
        self.assertIsNone(self.guard._checked)
        self.assertFalse(self.guard._allowed())

    async def test_expired_policy_during_boot_never_reuses_a_good_exit(self):
        self.guard.attest(True)
        self.assertTrue(await self.guard.refresh())
        self.guard.policy_at -= 120
        self.guard.attest(True)
        self.assertIsNone(self.guard._checked)
        self.assertFalse(self.guard._allowed())

    async def test_boot_supervisor_observes_network_without_a_window(self):
        live = False
        g = self.guard
        job = asyncio.create_task(session.supervise(g, lambda: live, delay=.04))
        try:
            await asyncio.sleep(.1)
            self.probe.assert_not_called()
            live = True
            await self.wait_ready()
            self.assertIsNone(g.client_at)
            self.assertFalse(g._allowed())
            live = False
            async def wait_offline():
                while g._checked is not None:
                    await asyncio.sleep(.01)
            await asyncio.wait_for(wait_offline(), 2)
        finally:
            job.cancel()
            await asyncio.wait_for(asyncio.gather(job, return_exceptions=True), 3)
