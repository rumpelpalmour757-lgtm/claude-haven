"""Real clocks + loopback for a reproducible 54-second check, with two slow local fixtures."""

import asyncio
from contextlib import suppress
import json
from pathlib import Path
import sys
import time
from unittest.mock import patch

if __name__ == "__main__":
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

import haven_guard as guard


async def run():
    checks = []
    events = []
    fixture = "8.8.8.8"  # Never dialled.

    def zone():
        checks.append(round(time.monotonic() - start, 3))
        time.sleep(5.5)
        return {"matched": True}

    async def probe(port):
        if port != proxy_port:
            raise AssertionError("unexpected proxy")
        await asyncio.sleep(5.5)
        return fixture

    async def echo(reader, writer):
        try:
            await reader.readuntil(b"\r\n\r\n")
            writer.write(b"HTTP/1.1 200 OK\r\n\r\n")
            while data := await reader.read(1024):
                writer.write(data)
                await writer.drain()
        finally:
            writer.close()

    server = await asyncio.start_server(echo, guard.LOOPBACK, 0)
    proxy_port = server.sockets[0].getsockname()[1]
    service = guard.Guard(proxy_port=proxy_port, expected_ip=fixture, listen_port=0,
                          notify=lambda status: events.append((round(time.monotonic() - start, 3), status)))
    dropped = None
    frames = 0
    start = time.monotonic()
    with patch.object(guard.taipei_time, "check", new=zone), patch.object(guard, "probe_exit", new=probe):
        async with server, service:
            reader, writer = await asyncio.open_connection(guard.LOOPBACK, service.port)
            try:
                writer.write(b"CONNECT claude.ai:443 HTTP/1.1\r\nHost: claude.ai:443\r\n\r\n")
                response = await asyncio.wait_for(reader.readuntil(b"\r\n\r\n"), 3)
                if not response.startswith(b"HTTP/1.1 200 "):
                    raise AssertionError("initial tunnel refused")
                while time.monotonic() - start < 54:
                    if dropped is None:
                        payload = frames.to_bytes(8, "big")
                        try:
                            writer.write(payload)
                            await writer.drain()
                            if await asyncio.wait_for(reader.readexactly(8), 2) != payload:
                                raise AssertionError("payload corrupted")
                            frames += 1
                        except (OSError, asyncio.IncompleteReadError, asyncio.TimeoutError):
                            dropped = round(time.monotonic() - start, 3)
                    await asyncio.sleep(.1)
                ok = dropped is None and len(checks) >= 2 and service._allowed() and not reader.at_eof()
            finally:
                writer.close()
                with suppress(OSError):
                    await writer.wait_closed()
    return dict(ok=ok, real_tun=False, check_start_s=checks, completed=frames,
                first_drop_s=dropped, changes=events, elapsed_s=round(time.monotonic() - start, 3))


if __name__ == "__main__":
    result = asyncio.run(asyncio.wait_for(run(), 75))
    print(json.dumps(result, sort_keys=True))
    sys.exit(0 if result["ok"] else 1)
