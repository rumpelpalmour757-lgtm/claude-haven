"""Exercise both ends of CONNECT on loopback only, with synthetic exit and zone checks."""

import asyncio
import unittest
from unittest.mock import AsyncMock, patch

import haven_guard


HOST = "127.0.0.1"
EXPECTED = "8.8.8.8"  # A probe result only. No connection is made to this address.
CONNECT = b"CONNECT claude.ai:443 HTTP/1.1\r\nHost: claude.ai:443\r\n\r\n"
OK = b"HTTP/1.1 200 Connection Established\r\n\r\n"


async def bounded(operation):
    return await asyncio.wait_for(operation, timeout=3)


class GuardTransportTests(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.writers = []
        self.arrivals = asyncio.Queue()
        self.accepted = 0

        def accept(reader, writer):
            # The test plays the upstream explicitly. It never dials the requested target.
            self.accepted += 1
            self.writers.append(writer)
            self.arrivals.put_nowait((reader, writer))

        self.server = await asyncio.start_server(accept, HOST, 0)
        self.proxy_port = self.server.sockets[0].getsockname()[1]
        self.ports = {self.proxy_port}
        self.addAsyncCleanup(self.shutdown)
        clock = patch.object(haven_guard.taipei_time, "check", return_value={"matched": True, "message": "ok"})
        self.clock = clock.start()
        self.addCleanup(clock.stop)
        probe = patch.object(haven_guard, "probe_exit", new_callable=AsyncMock, return_value=EXPECTED)
        self.probe = probe.start()
        self.addCleanup(probe.stop)

        # Stop accidental non-local connections before asyncio could resolve a host.
        loop = asyncio.get_running_loop()
        connect = loop.create_connection

        async def local_only(factory, host=None, port=None, **options):
            self.assertEqual(host, HOST)
            self.assertIn(port, self.ports)
            return await connect(factory, host, port, **options)

        local = patch.object(loop, "create_connection", new=local_only)
        local.start()
        self.addCleanup(local.stop)

    async def shutdown(self):
        self.server.close()
        for writer in self.writers:
            writer.close()
        for writer in self.writers:
            try:
                await bounded(writer.wait_closed())
            except ConnectionError:
                pass
        await bounded(self.server.wait_closed())

    def guard(self):
        return haven_guard.Guard(proxy_port=self.proxy_port, expected_ip=EXPECTED, listen_port=0)

    async def request(self, guard, header=CONNECT):
        self.ports.add(guard.port)
        reader, writer = await bounded(asyncio.open_connection(HOST, guard.port))
        self.writers.append(writer)
        writer.write(header)
        await bounded(writer.drain())
        return reader, writer

    async def assert_not_accepted(self, reader):
        try:
            status = await bounded(reader.readline())
        except ConnectionError:
            return
        if status:
            self.assertRegex(status, rb"^HTTP/1\.[01] [45]\d\d\b")

    async def assert_local_refusal(self, guard, header=CONNECT):
        before = self.accepted
        reader, _ = await self.request(guard, header)
        await self.assert_not_accepted(reader)
        self.assertEqual(self.accepted, before)

    async def tunnel(self, guard, header=CONNECT, *, with_writers=False):
        client, sender = await self.request(guard, header)
        upstream, responder = await bounded(self.arrivals.get())
        request = await bounded(upstream.readuntil(b"\r\n\r\n"))
        self.assertEqual(request.split()[:2], header.split()[:2])
        responder.write(OK)
        await bounded(responder.drain())
        response = await bounded(client.readuntil(b"\r\n\r\n"))
        self.assertRegex(response, rb"^HTTP/\S+\s+200\b")
        for writer, reader, data in ((sender, upstream, b"\x00client\xff"), (responder, client, b"\xffserver\x00")):
            writer.write(data)
            await bounded(writer.drain())
            self.assertEqual(await bounded(reader.readexactly(len(data))), data)
        if with_writers:
            return client, upstream, sender, responder
        return client, upstream

    async def assert_disconnected(self, readers):
        for reader in readers:
            try:
                self.assertEqual(await bounded(reader.read(1)), b"")
            except ConnectionError:
                pass  # Both a reset and an orderly EOF end the tunnel.

    async def test_upstream_fin_preserves_the_last_client_upload(self):
        # The peer has finished replying, but is still waiting for the last client bytes.
        async with self.guard() as guard:
            client, upstream, sender, responder = await self.tunnel(guard, with_writers=True)
            responder.write_eof()
            self.assertEqual(await bounded(client.read()), b"")
            tail = bytes(range(256)) * 513
            sender.write(tail)
            await bounded(sender.drain())
            received = await bounded(upstream.readexactly(len(tail)))
            sender.write_eof()
            self.assertEqual(await bounded(upstream.read()), b"")
            self.assertEqual(len(received), len(tail))
            self.assertEqual(received, tail)

    async def test_upstream_fin_cannot_keep_a_revoked_upload_alive(self):
        async with self.guard() as guard:
            client, upstream, _, responder = await self.tunnel(guard, with_writers=True)
            responder.write_eof()
            self.assertEqual(await bounded(client.read()), b"")
            self.probe.side_effect = OSError("fixture unavailable")
            self.assertFalse(await bounded(guard.refresh()))
            await self.assert_disconnected((upstream,))
            await self.assert_local_refusal(guard)

    async def test_only_approved_connect_reaches_the_local_proxy(self):
        async with self.guard() as guard:
            self.clock.assert_called_once_with()
            self.probe.assert_awaited_once_with(self.proxy_port)
            for request in (
                b"GET / HTTP/1.1\r\nHost: claude.ai\r\n\r\n",
                b"CONNECT unrelated.test:443 HTTP/1.1\r\nHost: unrelated.test:443\r\n\r\n",
                b"CONNECT claude.ai:80 HTTP/1.1\r\nHost: claude.ai:80\r\n\r\n",
            ):
                with self.subTest(request=request):
                    await self.assert_local_refusal(guard, request)
            first = await self.tunnel(guard)
            second = await self.tunnel(guard, CONNECT.replace(b"claude.ai", b"api.anthropic.com"))
            self.assertEqual(self.accepted, 2)
        await self.assert_disconnected(first + second)

    async def test_initial_mismatch_refuses_until_a_successful_refresh(self):
        self.probe.return_value = "1.1.1.1"
        async with self.guard() as guard:
            await self.assert_local_refusal(guard)
            self.probe.return_value = EXPECTED
            await bounded(guard.refresh())
            await self.tunnel(guard)

    async def test_regional_listener_drops_both_clients_on_ip_or_zone_change(self):
        import exit_policy
        rule = exit_policy.select("SG")
        guard = exit_policy.RegionalGuard(rule, proxy_port=self.proxy_port, expected_ip=EXPECTED, listen_port=0)
        with patch.object(exit_policy, "check_zone", return_value={"matched": True}) as zone:
            async with guard:
                for change in ("address", "zone"):
                    first = await self.tunnel(guard)
                    second = await self.tunnel(guard, CONNECT.replace(b"claude.ai", b"api.anthropic.com"))
                    self.probe.return_value = "1.1.1.1" if change == "address" else EXPECTED
                    zone.return_value = {"matched": change != "zone"}
                    self.assertFalse(await bounded(guard.refresh()))
                    await self.assert_disconnected(first + second)
                    await self.assert_local_refusal(guard)
                    self.probe.return_value = EXPECTED
                    zone.return_value = {"matched": True}
                    self.assertTrue(await bounded(guard.refresh()))
                self.assertTrue(all(c.args == (self.proxy_port,) for c in self.probe.await_args_list))
                self.clock.assert_not_called()

    async def test_refresh_failure_closes_every_tunnel_and_recovery_allows_a_new_one(self):
        async with self.guard() as guard:
            for issue in ("changed address", "unavailable"):
                with self.subTest(issue=issue):
                    active = [await self.tunnel(guard) for _ in range(2)]
                    if issue == "changed address":
                        self.probe.return_value = "1.1.1.1"
                    else:
                        self.probe.side_effect = OSError("fixture unavailable")
                    await bounded(guard.refresh())
                    for readers in active:
                        await self.assert_disconnected(readers)
                    await self.assert_local_refusal(guard)
                    self.probe.side_effect = None
                    self.probe.return_value = EXPECTED
                    await bounded(guard.refresh())
            await self.tunnel(guard)

    async def test_upstream_refusal_is_not_reported_as_a_tunnel(self):
        async with self.guard() as guard:
            client, _ = await self.request(guard)
            upstream, responder = await bounded(self.arrivals.get())
            await bounded(upstream.readuntil(b"\r\n\r\n"))
            responder.write(b"HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
            await bounded(responder.drain())
            responder.close()
            await self.assert_not_accepted(client)

    async def test_failed_refresh_while_awaiting_the_upstream_response(self):
        async with self.guard() as guard:
            client, _ = await self.request(guard)
            upstream, _ = await bounded(self.arrivals.get())
            await bounded(upstream.readuntil(b"\r\n\r\n"))
            self.probe.side_effect = OSError("fixture unavailable")
            await bounded(guard.refresh())
            await self.assert_not_accepted(client)
            await self.assert_disconnected((upstream,))
            await self.assert_local_refusal(guard)


if __name__ == "__main__":
    unittest.main()
