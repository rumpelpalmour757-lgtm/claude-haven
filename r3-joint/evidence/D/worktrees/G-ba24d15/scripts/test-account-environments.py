"""Run two real, loopback-only NativeCage controllers with disposable local data.

Usage: python3 scripts/test-account-environments.py /absolute/path/to/ncage
No VM, external account, proxy, model request, or user configuration is needed.
"""
import contextlib
import http.cookiejar
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
import time
from urllib.error import HTTPError
from urllib.parse import urlsplit
from urllib.request import build_opener, HTTPCookieProcessor, ProxyHandler, Request


class Profile:
    def __init__(self, exe, home, name):
        self.exe, self.home, self.name = exe, home, name
        self.id = secrets.token_hex(6)
        self.root = home / ".nativecage" / "a" / self.id
        self.root.mkdir(parents=True, mode=0o700)
        self.password = secrets.token_urlsafe(24)
        (self.root / "account-environment.json").write_text(
            json.dumps(dict(id=self.id, name=name, version=1)), encoding="utf-8")

    @contextlib.contextmanager
    def running(self):
        env = os.environ.copy()
        env.update(HOME=str(self.home), USERPROFILE=str(self.home),
                   NATIVECAGE_CONFIG=str(self.root / "config.json"))
        for key in ("AGENT_VM_STATE_DIR", "LIMA_HOME", "CAGE_DESKTOP_OWNER_PID", "CAGE_DESKTOP_START_ID"):
            env.pop(key, None)
        proc = subprocess.Popen([self.exe, "serve"], env=env, cwd=self.home,
                                stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL)
        try:
            record = self.root / "control.json"
            for _ in range(400):
                if proc.poll() is not None:
                    raise RuntimeError(f"{self.name} stopped ({proc.returncode})")
                if record.exists():
                    control = json.loads(record.read_bytes())
                    if control["pid"] == proc.pid:
                        break
                time.sleep(.05)
            else:
                raise TimeoutError(self.name)
            self.origin = "http://127.0.0.1:" + str(control["port"])
            self._token = control["token"]
            self.cookies = http.cookiejar.CookieJar()
            self.client = build_opener(ProxyHandler({}), HTTPCookieProcessor(self.cookies))
            self.call("/session", dict(token=urlsplit(self.launch()).fragment))
            yield self
        finally:
            if proc.poll() is None:
                proc.terminate()
            try:
                proc.wait(timeout=8)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()

    def launch(self):
        return self.call("/launch", dict(token=self._token))["url"]

    def call(self, path, body=None, expected=200, client=None):
        req = Request(self.origin + "/api" + path, headers={
            "Origin": self.origin, "Content-Type": "application/json"},
            data=None if body is None else json.dumps(body).encode())
        try:
            result = (client or self.client).open(req, timeout=15)
        except HTTPError as exc:
            result = exc
        with result:
            if result.code != expected:
                raise AssertionError(f"{self.name} {path}: expected {expected}, received {result.code}")
            if expected == 200:
                return json.load(result)

    def register(self):
        self.call("/account/create", dict(username=self.name, password=self.password,
                                          confirm_password=self.password))
        assert self.call("/account")["username"] == self.name
        assert self.call("/<wsl-user>-accounts")["isolated"] is True


def test_pair(exe):
    with tempfile.TemporaryDirectory(prefix="nc-test-") as directory:
        home = Path(directory)
        a, b = (Profile(exe, home, name) for name in ("Work-A", "Personal-B"))
        with b.running():
            b.register()
            with a.running():
                a.register()
                assert a.origin != b.origin
                for own, other in ((a, b), (b, a)):
                    own.call("/account", client=other.client, expected=401)
                    own.call("/clipboard", expected=403)
                    own.call("/browser-profiles", expected=403)
                    own.call("/browser-profiles", {}, expected=403)
                    assert own.call("/account")["username"] == own.name
                print("PASS two active control services, separate accounts, sessions and clipboard")
                a.call("/account/lock", {})
                a.call("/<wsl-user>-accounts", expected=423)
                assert b.call("/<wsl-user>-accounts")["isolated"]
                old_client = a.client
            assert b.call("/account")["username"] == b.name
            with a.running():
                a.call("/account", client=old_client, expected=401)
                a.call("/account/unlock", dict(password=a.password))
                assert a.call("/account")["username"] == a.name
                assert b.call("/account")["username"] == b.name
                assert a.call("/<wsl-user>-accounts")["accounts"] == []
                assert b.call("/<wsl-user>-accounts")["accounts"] == []
            print("PASS A lock, stop, restart and session expiration with B still active")
            assert not (home / ".nativecage" / "account.json").exists()


if __name__ == "__main__":
    if len(sys.argv) != 2 or not __debug__:
        raise SystemExit("Use python3 scripts/test-account-environments.py /path/to/ncage")
    test_pair(Path(sys.argv[1]).resolve(strict=True))
