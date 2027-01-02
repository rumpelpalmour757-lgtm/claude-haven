"""Guard timing and stream regressions. No external connections, sleeps or OS changes."""

import asyncio
import unittest
from unittest.mock import AsyncMock, Mock, patch

import haven_guard as guard


EXPECTED = "8.8.8.8"  # A synthetic observation only.
CONNECT = b"CONNECT claude.ai:443 HTTP/1.1\r\nHost: claude.ai:443\r\n\r\n"


def writer():
    return Mock(drain=AsyncMock(), wait_closed=AsyncMock(), can_write_eof=Mock(return_value=True))


class GuardStabilityTests(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.guard = guard.Guard(proxy_port=10809, expected_ip=EXPECTED)
        self.now = 0.0
        clock = patch.object(guard, "time")
        self.addCleanup(clock.stop)
        virtual = clock.start()
        virtual.monotonic.side_effect = lambda: self.now
        boot = patch.object(guard, "_since_boot", lambda: self.now)
        self.addCleanup(boot.stop)
        boot.start()
        zone = patch.object(guard.taipei_time, "check", return_value={"matched": True})
        self.addCleanup(zone.stop)
        self.zone = zone.start()
        exit_check = patch.object(guard, "probe_exit", new_callable=AsyncMock, return_value=EXPECTED)
        self.addCleanup(exit_check.stop)
        self.exit_check = exit_check.start()

    async def test_two_slow_successful_checks_keep_the_tunnel_until_actual_expiry(self):
        # Each check takes 11 s (5.5 s per phase, both within their deadlines).
        # Waiting a further 30 s after completion puts the next result at 52 s.
        starts = []
        ticks = []

        def observe_zone():
            starts.append(self.now)
            self.now += 5.5
            return {"matched": True}

        async def observe_exit(_port):
            self.now += 5.5
            if len(starts) == 2:
                # The independent expiry check can run while this read is pending.
                ticks.append(self.guard._allowed())
            return EXPECTED

        class Finished(Exception):
            pass

        async def wait(delay):
            if len(starts) == 2:
                raise Finished
            self.now += delay

        self.zone.side_effect = observe_zone
        self.exit_check.side_effect = observe_exit
        self.assertTrue(await self.guard.refresh())
        tunnel = Mock()
        self.guard._sessions.add(tunnel)
        with patch.object(self.guard, "_wait_for_check", new=wait), self.assertRaises(Finished):
            await self.guard._monitor()
        self.assertEqual(ticks, [True], f"check starts {starts}, second result at {self.now}")
        tunnel.cancel.assert_not_called()
        self.now = starts[-1] + 50
        self.assertFalse(self.guard._allowed())
        tunnel.cancel.assert_called_once_with()

    async def monitor_until(self, end):
        class Finished(Exception):
            pass

        waits = []

        async def wait(delay):
            waits.append(delay)
            self.now += delay
            if self.now >= end or len(waits) > 200:
                raise Finished

        with patch.object(self.guard, "_wait_for_check", new=wait), self.assertRaises(Finished):
            await self.guard._monitor()
        return waits

    async def test_one_unanswered_check_is_retried_and_does_not_cut_the_tunnels(self):
        self.assertTrue(await self.guard.refresh())
        tunnel = Mock()
        self.guard._sessions.add(tunnel)
        for failure in (asyncio.TimeoutError, OSError, guard.ProbePending, ValueError):
            self.exit_check.reset_mock()
            self.exit_check.side_effect = [failure(), EXPECTED]
            start = self.now
            self.assertEqual(await self.monitor_until(start + 40), [guard.INTERVAL, 5, guard.INTERVAL])
            self.assertEqual(self.exit_check.await_count, 2)
            self.exit_check.side_effect = None
            self.assertTrue(await self.guard.refresh())
        tunnel.cancel.assert_not_called()

    async def test_lasting_silence_closes_at_the_old_deadline_without_hammering(self):
        self.assertTrue(await self.guard.refresh())
        tunnel = Mock()
        self.guard._sessions.add(tunnel)
        self.exit_check.side_effect = asyncio.TimeoutError
        waits = await self.monitor_until(guard.MAX_AGE - 1)
        self.assertEqual(waits, [guard.INTERVAL] + [5] * 4)
        tunnel.cancel.assert_not_called()
        self.assertEqual(self.now, guard.MAX_AGE)
        self.assertFalse(self.guard._allowed())
        tunnel.cancel.assert_called_once_with()

    async def test_a_different_exit_or_time_zone_still_blocks_at_once(self):
        for change in ("exit", "zone"):
            self.exit_check.side_effect, self.exit_check.return_value = None, EXPECTED
            self.zone.return_value = {"matched": True}
            self.assertTrue(await self.guard.refresh())
            self.exit_check.side_effect = asyncio.TimeoutError
            self.assertFalse(await self.guard.refresh())
            self.assertTrue(self.guard._allowed())
            self.exit_check.side_effect, self.exit_check.return_value = None, "1.1.1.1"
            if change == "zone":
                self.zone.return_value = {"matched": False}
            self.assertFalse(await self.guard.refresh())
            self.assertFalse(self.guard._allowed())

    async def test_zone_timeout_is_identified_before_an_exit_check_and_blocks_immediately(self):
        self.assertTrue(await self.guard.refresh())
        tunnel = Mock()
        self.guard._sessions.add(tunnel)
        self.zone.side_effect = asyncio.TimeoutError
        self.assertFalse(await self.guard.refresh())
        self.exit_check.assert_awaited_once()
        self.assertFalse(self.guard._allowed())
        tunnel.cancel.assert_called_once_with()
        self.assertIn("时区", self.guard.status)
        self.assertNotIn("代理", self.guard.status)

    async def test_waiting_for_upstream_connect_timeout_returns_504_before_any_200(self):
        self.assertTrue(await self.guard.refresh())
        local = asyncio.StreamReader()
        local.feed_data(CONNECT)
        client, upstream = writer(), writer()
        remote = Mock(readuntil=AsyncMock(side_effect=asyncio.TimeoutError))
        with patch.object(guard.asyncio, "open_connection", return_value=(remote, upstream)):
            await self.guard._serve(local, client)
        remote.readuntil.assert_awaited_once()
        reply = b"".join(call.args[0] for call in client.write.call_args_list)
        self.assertRegex(reply, rb"^HTTP/1\.[01] 504\b")
        self.assertNotIn(b" 200 ", reply)
        self.assertTrue(self.guard._allowed())

    async def test_client_half_close_still_delivers_the_pending_upstream_reply(self):
        self.assertTrue(await self.guard.refresh())
        local, remote = asyncio.StreamReader(), asyncio.StreamReader()
        client, upstream = writer(), writer()
        local.feed_data(b"request")
        local.feed_eof()  # No more requests. The client still waits for the response.

        def reply():
            remote.feed_data(b"last reply")
            remote.feed_eof()

        # A full request can be delimited by the upstream receiving a write EOF.
        upstream.write_eof.side_effect = lambda: asyncio.get_running_loop().call_soon(reply)
        await asyncio.wait_for(self.guard._relay(local, upstream, remote, client), 1)
        upstream.write.assert_called_once_with(b"request")
        client.write.assert_called_once_with(b"last reply")

    async def test_idle_deadline_tracks_last_reply_even_when_upstream_never_closes(self):
        self.assertTrue(await self.guard.refresh())
        local, remote = asyncio.StreamReader(), asyncio.StreamReader()
        local.feed_eof()
        client, upstream = writer(), writer()
        original_wait, waits = asyncio.wait, []
        sent = asyncio.Event()
        client.drain.side_effect = sent.set

        async def wait(tasks, **kwargs):
            if 'timeout' not in kwargs:
                return await original_wait(tasks, **kwargs)
            start = self.now
            waits.append(kwargs['timeout'])
            self.assertLessEqual(len(waits), 2)
            if len(waits) == 1:
                self.now = 1
                remote.feed_data(b"tail")
                await asyncio.wait_for(sent.wait(), 1)
            self.now = start + kwargs['timeout']
            return set(), set(tasks)

        with patch.object(guard, 'HALF_CLOSE_IDLE', 10), patch.object(guard.asyncio, 'wait', new=wait):
            await self.guard._relay(local, upstream, remote, client)
        self.assertEqual(waits, [10, 1])
        self.assertEqual(self.now, 11)
        client.write.assert_called_once_with(b"tail")

    async def test_tail_arriving_just_before_idle_timeout_survives_a_slow_drain(self):
        self.assertTrue(await self.guard.refresh())
        local, remote = asyncio.StreamReader(), asyncio.StreamReader()
        client, upstream = writer(), writer()
        remote.feed_eof()
        entered, release = asyncio.Event(), asyncio.Event()
        original_wait = asyncio.wait
        waits = []
        tail = b"z" * 70000

        async def slow_drain():
            entered.set()
            await release.wait()

        async def controlled_wait(tasks, **kwargs):
            if "timeout" not in kwargs:
                return await original_wait(tasks, **kwargs)
            waits.append(kwargs["timeout"])
            if len(waits) == 1:
                self.now = 9
                local.feed_data(tail)
                local.feed_eof()
                await asyncio.wait_for(entered.wait(), 1)
                self.now = 10
                return set(), set(tasks)
            self.now = 11
            release.set()
            return await original_wait(tasks, timeout=1)

        upstream.drain.side_effect = slow_drain
        with patch.object(guard, "HALF_CLOSE_IDLE", 10), patch.object(guard.asyncio, "wait", new=controlled_wait):
            await asyncio.wait_for(self.guard._relay(local, upstream, remote, client), 3)
        self.assertEqual(waits, [10, 9])
        self.assertEqual(b"".join(call.args[0] for call in upstream.write.call_args_list), tail)

    async def test_closing_gate_cancels_a_half_closed_tunnel_without_waiting_for_its_timeout(self):
        self.assertTrue(await self.guard.refresh())
        client, upstream = writer(), writer()
        local, remote = asyncio.StreamReader(), asyncio.StreamReader()
        eof = asyncio.Event()
        upstream.write_eof.side_effect = eof.set
        local.feed_eof()
        tunnel = asyncio.create_task(self.guard._relay(local, upstream, remote, client))
        self.guard._sessions.add(tunnel)
        try:
            await asyncio.wait_for(eof.wait(), 2)
            self.exit_check.return_value = "1.1.1.1"
            self.assertFalse(await self.guard.refresh())
            done, _ = await asyncio.wait([tunnel], timeout=2)
            self.assertIn(tunnel, done)
            self.assertTrue(tunnel.cancelled())
            client.write.assert_not_called()
        finally:
            tunnel.cancel()
            await asyncio.gather(tunnel, return_exceptions=True)

    async def test_failed_connection_is_502_and_an_unfinished_check_closes_at_the_deadline(self):
        self.assertTrue(await self.guard.refresh())
        client = writer()
        local = asyncio.StreamReader()
        local.feed_data(CONNECT)
        with patch.object(guard.asyncio, "open_connection", side_effect=ConnectionRefusedError):
            await self.guard._serve(local, client)
        self.assertTrue(client.write.call_args.args[0].startswith(b"HTTP/1.1 502 "))
        self.assertTrue(self.guard._allowed())
        self.exit_check.side_effect = guard.ProbePending("private-value")
        self.assertFalse(await self.guard.refresh())
        self.assertTrue(self.guard._allowed())
        self.now = guard.MAX_AGE
        self.assertFalse(await self.guard.refresh())
        self.assertFalse(self.guard._allowed())
        self.assertIn("上一次出口检查", self.guard.status)
        self.assertNotIn("private-value", self.guard.status)

    async def test_expired_close_wait_aborts_buffered_transport(self):
        local = asyncio.StreamReader()
        local.feed_data(CONNECT)
        client = writer()
        client.wait_closed.side_effect = asyncio.TimeoutError()
        await self.guard._serve(local, client)
        client.close.assert_called_once()
        client.transport.abort.assert_called_once()

    async def test_revoked_session_aborts_both_buffered_transports(self):
        self.assertTrue(await self.guard.refresh())
        local, remote = asyncio.StreamReader(), asyncio.StreamReader()
        local.feed_data(CONNECT)
        remote.feed_data(b"HTTP/1.1 200 OK\r\n\r\n")
        client, upstream = writer(), writer()
        active = asyncio.Event()
        # Signal from inside the relay, after the handshake has finished.
        local.feed_data(b"request")
        upstream.write.side_effect = lambda data: active.set() if data == b"request" else None
        with patch.object(guard.asyncio, "open_connection", return_value=(remote, upstream)):
            session = asyncio.create_task(self.guard._serve(local, client))
            try:
                await asyncio.wait_for(active.wait(), 2)
                self.guard._block("stop")
                await asyncio.wait_for(asyncio.gather(session, return_exceptions=True), 2)
                for peer in (client, upstream):
                    peer.transport.abort.assert_called_once()
                self.assertNotIn(session, self.guard._sessions)
            finally:
                session.cancel()
                await asyncio.gather(session, return_exceptions=True)

    async def test_full_house_only_gives_up_tunnels_silent_for_a_quarter_hour(self):
        self.assertTrue(await self.guard.refresh())
        def task():
            return Mock(spec=["cancel", "add_done_callback"])
        idle, older, thinking, busy = (task() for _ in range(4))
        self.now = 10000
        self.guard._checked = self.now, self.now
        # A reply that started and then went quiet for 14 minutes looks like any idle tunnel. Keep it.
        self.guard._quiet = {idle: self.now - guard.SPARE_SILENT, older: self.now - 3000,
                             thinking: self.now - 840, busy: self.now - 59}
        self.guard._sessions = set(self.guard._quiet)
        self.assertTrue(self.guard._make_room())
        self.assertEqual(self.guard._sessions, {idle, thinking, busy})  # One newcomer, one place.
        self.assertTrue(self.guard._make_room())
        self.assertEqual(self.guard._sessions, {thinking, busy})
        for gone in (idle, older):
            gone.cancel.assert_called_once_with()
        self.assertFalse(self.guard._make_room())
        thinking.cancel.assert_not_called()
        busy.cancel.assert_not_called()

    async def test_thousands_of_abandoned_tunnels_never_fill_the_guard(self):
        # Clients that connect, get an answer and then just sit there, far beyond the capacity.
        async def accept(reader, writer):
            try:
                await reader.readuntil(b"\r\n\r\n")
                writer.write(b"HTTP/1.1 200 OK\r\n\r\n")
                while data := await reader.read(65536):
                    writer.write(data)
                    await writer.drain()
            except (OSError, asyncio.IncompleteReadError):
                pass
            finally:
                writer.close()

        server = await asyncio.start_server(accept, guard.LOOPBACK, 0)
        port = server.sockets[0].getsockname()[1]
        kept = []
        with patch.object(guard, "MAX_TUNNELS", 16):
            async with server, guard.Guard(proxy_port=port, expected_ip=EXPECTED, listen_port=0) as service:
                async def ask():
                    remote, local = await asyncio.open_connection(guard.LOOPBACK, service.port)
                    kept.append(local)
                    local.write(CONNECT)
                    status = await asyncio.wait_for(remote.readuntil(b"\r\n\r\n"), 3)
                    self.assertIn(b" 200 ", status, f"request {len(kept)}")
                    local.write(b"hello")
                    self.assertEqual(await asyncio.wait_for(remote.readexactly(5), 3), b"hello")
                    return remote, local

                # One of them is in the middle of a long answer and must survive all of it.
                busy, writer_ = await ask()
                for i in range(600):
                    self.now += 100  # 16 abandoned tunnels take longer than SPARE_SILENT to pile up.
                    service._checked = self.now, self.now
                    writer_.write(b"x")
                    self.assertEqual(await asyncio.wait_for(busy.readexactly(1), 3), b"x")
                    await ask()
                    self.assertLessEqual(len(service._sessions), 17)
                self.assertLessEqual(len(service._quiet), 17)
            self.assertEqual((service._sessions, service._quiet, service._dropped), (set(), {}, set()))
        for local in kept:
            local.close()

    async def test_real_tcp_write_eof_propagates_and_tail_arrives_intact(self):
        async def accept(reader, writer):
            try:
                await reader.readuntil(b"\r\n\r\n")
                writer.write(b"HTTP/1.1 200 OK\r\n\r\n")
                await writer.drain()
                request = await reader.read()
                writer.write(b"response:" + request)
                await writer.drain()
            finally:
                writer.close()
                await writer.wait_closed()

        server = await asyncio.start_server(accept, guard.LOOPBACK, 0)
        port = server.sockets[0].getsockname()[1]
        async with server, guard.Guard(proxy_port=port, expected_ip=EXPECTED, listen_port=0) as service:
            remote, local = await asyncio.open_connection(guard.LOOPBACK, service.port)
            try:
                local.write(CONNECT)
                status = await asyncio.wait_for(remote.readuntil(b"\r\n\r\n"), 3)
                self.assertIn(b" 200 ", status)
                local.write(b"end")
                await local.drain()
                local.write_eof()
                self.assertEqual(await asyncio.wait_for(remote.read(), 3), b"response:end")
            finally:
                local.close()
                await local.wait_closed()


if __name__ == "__main__":
    unittest.main()
