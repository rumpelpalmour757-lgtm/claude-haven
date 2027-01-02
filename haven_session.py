"""Boot checks can precede login. Forwarding always requires a dedicated client."""
import asyncio
import hmac
import platform
import re
from threading import Thread
import time

import haven_guard as relay
import taipei_time

POLICY_SECONDS = 18
CLIENT_SECONDS = 35
STUCK_SECONDS = 90
CONTROL = re.compile(rb"HAVEN/1 ([0-9a-f]{64}) ([0-9a-f]{64})\r\n\r\n")


def platform_filter():
    if platform.system() == "Windows":
        import windows_haven as rules
    elif platform.system() == "Darwin":
        import macos_haven as rules
    else:
        raise OSError("Windows or macOS required")
    return rules


def fixed_taipei():
    system = platform.system()
    if system not in ("Windows", "Darwin"):
        return False
    # The desktop health check can report unknown automatic mode. Never
    # accept an unknown lock state for a protected session.
    state = taipei_time._observe(system)
    return state.taipei is True and state.plus_eight is True and state.automatic is False


def _sign(key, payload):
    if len(key) != 32:
        raise ValueError("missing installation key")
    return hmac.digest(key, payload, "sha256").hex().encode("ascii")


def request(key, nonce):
    return b"HAVEN/1 " + nonce + b" " + _sign(key, b"open " + nonce) + b"\r\n\r\n"


def reply(key, nonce, allowed):
    state = b"ready" if allowed else b"closed"
    return state + b" " + _sign(key, state + b" " + nonce) + b"\r\n\r\n"


def ready(key, nonce, response):
    return hmac.compare_digest(response, reply(key, nonce, True))


class SessionGuard(relay.Guard):
    """A verified listener with two independent renewable prerequisites.

    Control requests share the only allowed port. No control message is
    forwarded. The regular Guard still owns the exit, expiry and relay checks.
    """
    # Full application capacity must not starve the local heartbeat.
    control_slots = 2

    def __init__(self, key, *, automatic=False, **options):
        super().__init__(**options)
        if len(key) != 32:
            raise ValueError("missing installation key")
        self.key = key
        self.automatic = automatic is True
        self.policy_at = self.client_at = None
        self.generation = 0
        self._wake = asyncio.Event()

    async def _wait_for_check(self, delay):
        # One waiter owns both timeout and wake-up. In 3.10, wait_for
        # could consume a simultaneous shutdown and keep the monitor alive.
        timer = asyncio.get_running_loop().call_later(delay, self._wake.set)
        try:
            await self._wake.wait()
        finally:
            timer.cancel()
            self._wake.clear()

    def _withdraw(self):
        # An unattended check may still be in flight without a client or
        # previous result. Never accept that result on a different network.
        if self.policy_at is not None or self._checked is not None or self.client_at is not None:
            self.generation += 1
            self.client_at = None
            self._block("专用账户、时区或启动窗口状态失效，已暂停。")

    def _live(self):
        now = time.monotonic()
        if self.policy_at is None or not 0 <= now - self.policy_at < POLICY_SECONDS:
            self._withdraw()
            self.policy_at = None
            return False
        if self.client_at is not None and not 0 <= now - self.client_at < CLIENT_SECONDS:
            self._withdraw()
        return self.automatic or self.client_at is not None

    def attest(self, ok):
        # Never allow a late success to bridge an unobserved gap.
        live = self._live()
        if ok is not True:
            self._withdraw()
            self.policy_at = None
            return
        self.policy_at = time.monotonic()
        if self.automatic and not live:
            self._wake.set()

    def _validated(self):
        return self._live() and super()._validated()

    def _allowed(self):
        return self._validated() and self.client_at is not None

    async def refresh(self):
        if not self._live():
            return False
        generation = self.generation
        ok = await super().refresh()
        if self.generation != generation:
            self._block("保护状态已变化，正在重新核验。")
            return False
        return ok

    async def _control(self, header, client):
        match = CONTROL.fullmatch(header)
        if not match:
            return False
        nonce = match[1]
        signed = hmac.compare_digest(header, request(self.key, nonce))
        self._live()
        now = time.monotonic()
        if signed and self.policy_at is not None and 0 <= now - self.policy_at < POLICY_SECONDS:
            if self.client_at is None and not self._validated():
                self._wake.set()
            self.client_at = now
        client.write(reply(self.key, nonce, signed and self._allowed()))
        await asyncio.wait_for(client.drain(), relay.TIMEOUT)
        return True


def _in_background(read):
    # A plain daemon thread. One that never returns must not block shutdown, and it must not use up
    # the shared worker threads that the exit check needs.
    loop = asyncio.get_running_loop()
    future = loop.create_future()

    def finish(result, error):
        if not future.done():
            future.set_result(result) if error is None else future.set_exception(error)

    def run():
        result = error = None
        try:
            result = read()
        except BaseException as exc:
            error = exc
        try:
            loop.call_soon_threadsafe(finish, result, error)
        except RuntimeError:
            pass  # The service has stopped in the meantime.

    Thread(target=run, daemon=True).start()
    return future


async def supervise(guard, policy_read, *, delay=4):
    # Keep native policy checks off the asyncio thread. A stalled OS query
    # must not interrupt good traffic or freeze the expiry clock indefinitely.
    async def check():
        while True:
            started = time.monotonic()
            reading = _in_background(policy_read)
            while not (await asyncio.wait({reading}, timeout=POLICY_SECONDS))[0]:
                guard.attest(False)
                # Windows or macOS is not answering at all. End the service, so that the system
                # starts a fresh one (RestartOnFailure, KeepAlive). Until then nothing is forwarded.
                if time.monotonic() - started > STUCK_SECONDS:
                    raise OSError("the system query does not return")
            try:
                ok = reading.result()
            except Exception:
                ok = False
            guard.attest(ok is True and 0 <= time.monotonic() - started < POLICY_SECONDS)
            if delay:
                await asyncio.sleep(delay)

    async with guard:
        task = asyncio.create_task(check())
        try:
            await asyncio.gather(task, *guard._background)
        finally:
            task.cancel()
            await asyncio.gather(task, return_exceptions=True)
