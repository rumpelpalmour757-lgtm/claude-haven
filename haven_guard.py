"""Opt-in, loopback-only, fail-closed HTTPS proxy for the kit's explicit domains.

There is no route from this listener to a destination socket. Both the exit
check and client tunnels require the same, user-supplied local HTTP proxy.
Only the check makes an HTTP request. Client TLS stays end-to-end.
"""
import argparse
import asyncio
import contextlib
import http.client
import ipaddress
import re
import ssl
import sys
import threading
import time

from build_routing import CLAUDE_ECOSYSTEM_DOMAINS, DOMAIN_LABEL, ecosystem_prefix
from config_snapshot import tolerate_unencodable_output
import taipei_time


LOOPBACK = "127.0.0.1"
PROBE_HOST = "api.ipify.org"
DEFAULT_PORT = 17991
INTERVAL = 30
MAX_AGE = 50
TIMEOUT = 6
MAX_HEADER = 16384
MAX_TUNNELS = 128
HALF_CLOSE_IDLE = 60
# Only when every place is taken: how long a tunnel must have been silent both ways to give up its
# place. Who spoke last proves nothing: a reply can start, then stay quiet for minutes before it goes on.
SPARE_SILENT = 900
DOMAINS = frozenset(item.split(":", 1)[1] for item in CLAUDE_ECOSYSTEM_DOMAINS if item.startswith("domain:"))
_PROBE_SLOT = threading.Lock()


class ProbePending(OSError):
    """The previous blocking read has not released its slot yet."""


def guard_rules():
    """For a dedicated upstream profile only. No direct route, even as fallback."""
    rules = ecosystem_prefix()
    rules[2]["domain"].append("full:" + PROBE_HOST)
    return rules + [
        {"remarks": "Block remaining UDP", "network": "udp", "outboundTag": "block", "enabled": True},
        {"remarks": "Block remaining IPv6 and LAN IPs", "ip": ["::/0", "geoip:private", "100.64.0.0/10"],
         "outboundTag": "block", "enabled": True},
        {"remarks": "Remaining traffic", "port": "0-65535", "outboundTag": "proxy", "enabled": True},
    ]


def _public_v4(value):
    if not isinstance(value, str):
        raise ValueError("需要明确的 IPv4 地址。")
    address = ipaddress.IPv4Address(value)
    if not address.is_global or address.is_multicast or address.is_reserved:
        raise ValueError("需要公网单播 IPv4 地址。")
    return str(address)


class WrongExit(ValueError):
    """The test site did answer, and the answer cannot be the expected exit."""


def _port(value, minimum=1):
    if type(value) is not int or not minimum <= value <= 65535:
        raise ValueError("端口无效。")
    return value


def _read_exit(proxy_port):
    # Cancelling an asyncio waiter does not stop a blocking socket read. Never
    # pile up probe threads if an unresponsive upstream outlives the deadline.
    if not _PROBE_SLOT.acquire(blocking=False):
        raise ProbePending("previous check still pending")
    try:
        return _query_exit(proxy_port)
    finally:
        _PROBE_SLOT.release()


def _query_exit(proxy_port):
    # Do not use system HTTP proxy settings, redirects, browser cookies or key logs.
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.load_default_certs()
    with contextlib.closing(http.client.HTTPSConnection(
            LOOPBACK, _port(proxy_port), timeout=TIMEOUT, context=context)) as conn:
        conn.set_tunnel(PROBE_HOST, 443)
        conn.request("GET", "/", headers={"Host": PROBE_HOST, "Connection": "close"})
        with conn.getresponse() as response:
            if response.status != 200:
                raise OSError("exit check did not return an address")
            length = response.length
            if length is not None and not 1 <= length <= 64:
                raise ValueError("invalid exit check length")
            raw = response.read(65)
            if len(raw) > 64 or (length is not None and length != len(raw)):
                raise ValueError("invalid exit check response")
            text = raw.decode("ascii").strip()
            try:
                return _public_v4(text)
            except ValueError:
                ipaddress.ip_address(text)  # Not an address at all is no answer.
                raise WrongExit("the exit is not a public IPv4 address") from None


def _since_boot():
    """Counts time asleep as well, and does not move when the wall clock is corrected."""
    for name in ("CLOCK_BOOTTIME", "CLOCK_MONOTONIC_RAW") if sys.platform != "win32" else ():
        if hasattr(time, name):  # Linux, then macOS, whose monotonic() stops during sleep.
            return time.clock_gettime(getattr(time, name))
    return time.monotonic()  # Windows includes sleep.


async def probe_exit(proxy_port):
    return await asyncio.wait_for(asyncio.to_thread(_read_exit, proxy_port), TIMEOUT + 2)


def _destination(header):
    # Rebuild the upstream CONNECT from a strict authority. Never forward local
    # Proxy-Authorization, Host, or other client-controlled request headers.
    line = header.split(b"\r\n", 1)[0]
    match = re.fullmatch(rb"CONNECT ([a-zA-Z0-9.-]{1,253}):443 HTTP/1\.[01]", line)
    if not match:
        return None
    host = match[1].decode("ascii").lower()
    if not all(DOMAIN_LABEL.fullmatch(label) for label in host.split(".")):
        return None
    if not any(host == suffix or host.endswith("." + suffix) for suffix in DOMAINS):
        return None
    return host


async def _header(reader):
    return await asyncio.wait_for(reader.readuntil(b"\r\n\r\n"), TIMEOUT)


async def _reply(writer, status):
    writer.write(b"HTTP/1.1 " + status + b"\r\n\r\n")
    await asyncio.wait_for(writer.drain(), TIMEOUT)


class Guard:
    control_slots = 1  # So that a request at full capacity is read and can take a silent tunnel's place.

    def __init__(self, *, proxy_port, expected_ip, listen_port=DEFAULT_PORT, notify=None):
        self.proxy_port = _port(proxy_port)
        self.port = _port(listen_port, 0)
        if self.port == self.proxy_port:
            raise ValueError("上游代理端口和保护端口不能相同。")
        self.expected_ip = _public_v4(expected_ip)
        self.notify = notify
        self.status = "等待核验"
        self._checked = None
        self._lock = asyncio.Lock()
        self._sessions = set()
        self._quiet = {}  # session: time of its last data, either way
        self._dropped = set()
        self._background = []
        self._closing = False
        self._wake = asyncio.Event()

    def _change(self, status):
        if self.status != status:
            self.status = status
            if self.notify is not None:
                with contextlib.suppress(Exception):
                    self.notify(status)

    def _block(self, reason):
        self._checked = None
        for task in self._sessions:
            if task is not asyncio.current_task():
                task.cancel()
        self._change(reason)

    def _allowed(self):
        return self._validated()

    def _validated(self):
        """An up-to-date exit check alone may not authorize client traffic."""
        if self._closing or self._checked is None:
            return False
        mono, boot = self._checked
        age = time.monotonic() - mono
        elapsed = _since_boot() - boot
        if not 0 <= age < MAX_AGE or not 0 <= elapsed < MAX_AGE or abs(age - elapsed) > 2:
            self._block("保护暂停放行，采样已过期或设备刚唤醒。")
            self._wake.set()  # Check again now, not when the old schedule says so.
            return False
        return True

    def _unanswered(self, reason):
        # No answer from the test site says nothing about the exit. The last confirmed result keeps
        # its own deadline, which is never extended. A different address blocks at once, as before.
        if self._validated():
            self._change("这次没有查到出口，上一次核对仍在有效期内，正在重试。")
        else:
            self._block(reason)
        return False

    async def refresh(self):
        async with self._lock:
            if self._closing:
                return False
            start = time.monotonic(), _since_boot()
            failure = "已阻断，系统时区检查未完成。"
            asked = False
            try:
                zone = await asyncio.wait_for(asyncio.to_thread(taipei_time.check), TIMEOUT + 2)
                if not isinstance(zone, dict) or zone.get("matched") is not True:
                    self._block("已阻断，系统未确认固定为台北时区。")
                    return False
                failure, asked = "已阻断，无法通过指定代理核验出口。", True
                actual = await probe_exit(self.proxy_port)
                if _public_v4(actual) != self.expected_ip:
                    self._block("已阻断，代理出口与指定 IPv4 不同。")
                    return False
            except asyncio.CancelledError:
                self._block("核验中断，已停止放行。")
                raise
            except WrongExit:
                self._block("已阻断，代理出口与指定 IPv4 不同。")
                return False
            except ProbePending:
                return self._unanswered("已阻断，上一次出口检查仍未结束。")
            except Exception:
                if asked:
                    return self._unanswered(failure)
                self._block(failure)
                return False
            if self._closing:
                return False
            self._checked = start
            if not self._validated():
                return False
            self._change("台北时区和代理测试出口已核对，允许指定域名的 HTTPS 连接。"
                         if self._allowed() else "后台核对通过，等待专用客户端。")
            return True

    async def _wait_for_check(self, delay):
        # One waiter owns both timeout and wake-up. In 3.10, wait_for
        # could consume a simultaneous shutdown and keep the monitor alive.
        timer = asyncio.get_running_loop().call_later(delay, self._wake.set)
        try:
            await self._wake.wait()
        finally:
            timer.cancel()
            self._wake.clear()

    async def _monitor(self):
        ok = True
        while not self._closing:
            # Freshness is measured from the START of each check. Scheduling
            # from its end spends the same slow check's time twice.
            delay = 5
            if ok and self._validated():
                delay = max(0, self._checked[0] + INTERVAL - time.monotonic())
            await self._wait_for_check(delay)
            ok = await self.refresh()

    async def _expire(self):
        # Expiry must also run while a slow probe or an idle tunnel is waiting.
        while True:
            await asyncio.sleep(1)
            self._allowed()

    async def __aenter__(self):
        self._server = await asyncio.start_server(self._serve, LOOPBACK, self.port, limit=MAX_HEADER)
        try:
            self.port = self._server.sockets[0].getsockname()[1]
            if self.port == self.proxy_port:
                raise ValueError("端口冲突。")
            await self.refresh()
            self._background = [asyncio.create_task(self._monitor()), asyncio.create_task(self._expire())]
        except BaseException:
            await self.__aexit__(None, None, None)
            raise
        return self

    async def __aexit__(self, *_):
        self._closing = True
        self._server.close()
        self._block("保护入口已停止。")
        for task in self._background:
            task.cancel()
        await asyncio.gather(*self._background, *self._sessions, *self._dropped, return_exceptions=True)
        await self._server.wait_closed()

    def _make_room(self):
        """End the one tunnel that has been silent the longest. False if all of them are in use."""
        now = time.monotonic()
        silent = sorted((since, id(task), task) for task, since in self._quiet.items()
                        if task in self._sessions and now - since >= SPARE_SILENT)
        for *_, task in silent[:1]:
            self._sessions.discard(task)
            self._dropped.add(task)
            task.add_done_callback(self._dropped.discard)
            task.cancel()
        return bool(silent)

    async def _pipe(self, reader, writer, on_progress=None):
        while data := await reader.read(65536):
            if not self._allowed():
                return False
            writer.write(data)
            # A fresh chunk counts even while the transport is waiting for space.
            if on_progress is not None:
                on_progress()
            await writer.drain()
            if on_progress is not None:
                on_progress()
        return True

    async def _relay(self, local, upstream, remote, client):
        last_progress = None
        session = asyncio.current_task()

        def progress():
            nonlocal last_progress
            self._quiet[session] = time.monotonic()
            if last_progress is not None:
                last_progress = time.monotonic()

        progress()
        sending = asyncio.create_task(self._pipe(local, upstream, progress))
        receiving = asyncio.create_task(self._pipe(remote, client, progress))
        pumps = (sending, receiving)
        try:
            done, pending = await asyncio.wait(pumps, return_when=asyncio.FIRST_COMPLETED)
            if not pending:
                return
            # A clean FIN in either direction leaves the reverse stream usable.
            # Never extend the session on an error or a guard revocation.
            finished = done.pop()
            writer = upstream if finished is sending else client
            if not finished.result() or not self._allowed() or not writer.can_write_eof():
                return
            writer.write_eof()
            last_progress = time.monotonic()
            while pending:
                remaining = last_progress + HALF_CLOSE_IDLE - time.monotonic()
                if remaining <= 0:
                    break
                _, pending = await asyncio.wait(pending, timeout=remaining)
        finally:
            self._quiet.pop(session, None)
            for pump in pumps:
                pump.cancel()
            await asyncio.gather(*pumps, return_exceptions=True)

    async def _control(self, header, client):
        return False

    async def _serve(self, local, client):
        task = asyncio.current_task()
        upstream = None
        try:
            control_only = len(self._sessions) >= MAX_TUNNELS
            if self._closing or len(self._sessions) >= MAX_TUNNELS + self.control_slots:
                return
            self._sessions.add(task)
            header = await _header(local)
            if await self._control(header, client):
                return
            host = _destination(header)
            if host is None:
                await _reply(client, b"403 Forbidden")
                return
            if not self._allowed() or (control_only and not self._make_room()):
                await _reply(client, b"503 Service Unavailable")
                return
            try:
                remote, upstream = await asyncio.wait_for(
                    asyncio.open_connection(LOOPBACK, self.proxy_port, limit=MAX_HEADER), TIMEOUT)
                if not self._allowed():
                    return
                upstream.write(f"CONNECT {host}:443 HTTP/1.1\r\nHost: {host}:443\r\n\r\n".encode("ascii"))
                await asyncio.wait_for(upstream.drain(), TIMEOUT)
                status = (await _header(remote)).split(b"\r\n", 1)[0]
            except asyncio.TimeoutError:
                await _reply(client, b"504 Gateway Timeout")
                return
            except (OSError, asyncio.IncompleteReadError, asyncio.LimitOverrunError):
                await _reply(client, b"502 Bad Gateway")
                return
            if not re.fullmatch(rb"HTTP/1\.[01] 200(?: [^\r\n]*)?", status) or not self._allowed():
                await _reply(client, b"502 Bad Gateway")
                return
            await _reply(client, b"200 Connection Established")
            await self._relay(local, upstream, remote, client)
        except asyncio.CancelledError:
            # A revoked tunnel must not keep draining queued bytes to a
            # stalled peer while the server waits for every transport to close.
            client.transport.abort()
            if upstream is not None:
                upstream.transport.abort()
            raise
        except (OSError, asyncio.IncompleteReadError, asyncio.LimitOverrunError, asyncio.TimeoutError):
            # EOF or rejection closes this tunnel. Never fall back to another connection.
            pass
        finally:
            self._sessions.discard(task)
            for writer in (client, upstream):
                if writer is not None:
                    writer.close()
            for writer in (client, upstream):
                if writer is not None:
                    try:
                        await asyncio.wait_for(writer.wait_closed(), 1)
                    except (OSError, asyncio.TimeoutError):
                        writer.transport.abort()


async def _listen(guard):
    async with guard:
        await asyncio.gather(*guard._background)


async def run(guard, stop=None):
    if stop is None:
        await _listen(guard)
        return
    if stop.is_set():
        return
    listener = asyncio.create_task(_listen(guard))
    try:
        while not stop.is_set():
            done, _ = await asyncio.wait([listener], timeout=0.2)
            if done:
                return listener.result()
    finally:
        if not listener.done():
            listener.cancel()
            await asyncio.gather(listener, return_exceptions=True)


def main(argv=None):
    tolerate_unencodable_output()
    parser = argparse.ArgumentParser(description="台北时区与本地代理出口保护。默认只检查时区，不联网。",
                                     allow_abbrev=False)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--serve", action="store_true", help="持续向 api.ipify.org 核对出口并提供本机保护端口")
    mode.add_argument("--check-exit", action="store_true", help="通过本机代理向 api.ipify.org 核对一次出口")
    parser.add_argument("--proxy-port", type=int, help="已有本机 HTTP 代理的端口")
    parser.add_argument("--listen-port", type=int, default=DEFAULT_PORT)
    parser.add_argument("--expected-ip", help="指定预期的公网 IPv4，不写入报告")
    args = parser.parse_args(argv)
    if not (args.serve or args.check_exit):
        zone = taipei_time.check()
        print(zone["message"])
        return 0 if zone["matched"] else 2
    try:
        guard = Guard(proxy_port=args.proxy_port, expected_ip=args.expected_ip, listen_port=_port(args.listen_port),
                      notify=lambda text: print(text, flush=True))
    except ValueError:
        parser.error("请填写有效的本机代理端口和预期的公网 IPv4，保护端口必须与代理端口不同。")
    try:
        if args.check_exit:
            return 0 if asyncio.run(guard.refresh()) else 2
        print(f"本机 HTTPS 代理入口 http://127.0.0.1:{guard.port}，Ctrl+C 停止。仅覆盖明确接入的客户端。")
        asyncio.run(run(guard))
    except KeyboardInterrupt:
        return 130
    except OSError:
        print("保护端口不可用，未切换到其他端口。", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
