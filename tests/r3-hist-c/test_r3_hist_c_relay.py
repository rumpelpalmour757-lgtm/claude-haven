"""Round-3 historical check F3: what the account relay presents upstream.

On Linux/macOS hosts the controller starts account-relay.py without
--stdin-auth (only Windows adds it). The relay runs here in a fresh, empty
network namespace (only loopback), talking to a stand-in upstream Unix
socket in a temporary directory. Nothing leaves the namespace and no
external address is contacted.
"""
import os
from pathlib import Path
import select
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import unittest

ROOT = Path(__file__).resolve().parents[2]
RELAY = ROOT / "internal/workbench/account-relay.py"
PORT = "18963"

BOOT = r"""
import fcntl, os, socket, struct, sys
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
flags = struct.unpack("16sH14s", fcntl.ioctl(s, 0x8913, struct.pack("16sH14s", b"lo", 0, b"")))[1]
fcntl.ioctl(s, 0x8914, struct.pack("16sH14s", b"lo", flags | 1, b""))
os.execv(sys.executable, [sys.executable, "-I", *sys.argv[1:]])
"""

QUERY = r"""
import socket, sys
c = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
c.settimeout(5)
c.sendto(bytes.fromhex("abcd01000001000000000000076578616d706c6507696e76616c69640000010001"), ("127.0.0.1", 53))
try:
    print(len(c.recvfrom(4096)[0]))
except OSError as e:
    print("no-reply", type(e).__name__)
"""


class Upstream:
    """Records the request header of each connection, then answers 200."""

    def __init__(self, path):
        self.headers = []
        self.server = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.server.bind(path)
        self.server.listen(8)
        self.thread = threading.Thread(target=self.serve, daemon=True)
        self.thread.start()

    def serve(self):
        while True:
            try:
                conn, _ = self.server.accept()
            except OSError:
                return
            with conn:
                conn.settimeout(5)
                data = b""
                try:
                    while b"\r\n\r\n" not in data:
                        part = conn.recv(4096)
                        if not part:
                            break
                        data += part
                    self.headers.append(data.split(b"\r\n\r\n", 1)[0].decode("latin-1"))
                    conn.sendall(b"HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n" + bytes.fromhex("abcd81800001000000000000"))
                except OSError:
                    pass

    def close(self):
        self.server.close()


@unittest.skipUnless(sys.platform == "linux" and os.geteuid() == 0 and shutil.which("unshare") and shutil.which("nsenter"),
                     "needs root, unshare and nsenter for an isolated loopback-only namespace")
class F3RelayUpstream(unittest.TestCase):
    def relay_request(self, flags, token=None):
        with tempfile.TemporaryDirectory(prefix="r3hc-relay-") as directory:
            upstream_path = os.path.join(directory, "socket-upstream")
            upstream = Upstream(upstream_path)
            self.addCleanup(upstream.close)
            command = ["unshare", "-n", sys.executable, "-I", "-c", BOOT, str(RELAY), upstream_path,
                       os.path.join(directory, "browser.sock"), os.path.join(directory, "tools.sock"), PORT, *flags]
            with subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE) as relay:
                try:
                    if token is not None:
                        relay.stdin.write(token.encode() + b"\n")
                        relay.stdin.flush()
                    ready = select.select([relay.stdout], [], [], 10)[0]
                    self.assertTrue(ready, "setup: relay did not start")
                    self.assertTrue(relay.stdout.readline().startswith(b"ready "), "setup: relay did not report ready")
                    query = subprocess.run(["nsenter", "-t", str(relay.pid), "-n", sys.executable, "-I", "-c", QUERY],
                                           capture_output=True, text=True, timeout=20)
                    reply = query.stdout.strip()
                finally:
                    relay.stdin.close()
                    try:
                        relay.wait(10)
                    except subprocess.TimeoutExpired:
                        relay.kill()
            return upstream.headers, reply

    def test_r3_hist_F3_linux_relay_presents_credentials_upstream(self):
        headers, reply = self.relay_request([])
        print(f"\n[F3] relay without --stdin-auth: dns_reply={reply} upstream_headers={headers}")
        self.assertTrue(headers, "setup: relay never reached the upstream socket")
        self.assertTrue(all("Proxy-Authorization:" in h for h in headers),
                        "CONFIRMED F3: on Linux/macOS hosts the relay sends no credential to the upstream socket; "
                        "any local client that can open that socket is served the same way")

    def test_r3_hist_F3_control_stdin_auth_adds_credential(self):
        headers, reply = self.relay_request(["--stdin-auth"], token="fixture-token")
        shown = [h.replace("fixture-token", "<token>") for h in headers]
        print(f"\n[F3 control] relay with --stdin-auth: dns_reply={reply} upstream_headers={shown}")
        self.assertTrue(headers and all("Proxy-Authorization: Bearer fixture-token" in h for h in headers))


if __name__ == "__main__":
    unittest.main()
