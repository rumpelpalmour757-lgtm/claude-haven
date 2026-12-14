"""Run on Linux with permission to create a temporary network namespace."""
import os
from pathlib import Path
import runpy
import select
import shutil
import socket
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch


class DestinationPolicyTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        script = Path(__file__).with_name("account-relay.py")
        with patch.object(sys, "argv", [str(script), "unused", "unused", "unused", "18962"]):
            cls.allowed = staticmethod(runpy.run_path(str(script))["allowed_destination"])

    def test_public_unicast_only(self):
        self.assertTrue(self.allowed("1.1.1.1", 443))
        for address in ("0.0.0.0", "0.1.2.3", "127.0.0.1", "127.0.0.2",
                        "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.1.1",
                        "100.64.0.1", "192.0.2.1", "224.0.0.1", "255.255.255.255",
                        "::1", "invalid"):
            with self.subTest(address=address):
                self.assertFalse(self.allowed(address, 443))

    def test_only_explicit_loopback_callbacks(self):
        self.assertTrue(self.allowed("127.0.0.1", 5000, local_callback=True))
        self.assertFalse(self.allowed("127.0.0.1", 5000))
        for address in ("127.0.0.2", "0.0.0.0", "0.1.2.3"):
            self.assertFalse(self.allowed(address, 5000, local_callback=True))
        self.assertFalse(self.allowed("127.0.0.1", 80, local_callback=True))

    def test_never_admit_internal_ports(self):
        for port in (0, 53, 15301, 18962, 65536):
            for address in ("1.1.1.1", "127.0.0.1"):
                self.assertFalse(self.allowed(address, port, local_callback=True))


@unittest.skipUnless(sys.platform == "linux" and os.geteuid() == 0 and shutil.which("ip"),
                     "requires Linux network namespaces and iproute2")
class AccountHostToolsTest(unittest.TestCase):
    def test_existing_account_reconnects_when_host_tools_restart(self):
        relay = Path(__file__).with_name("account-relay.py")
        with tempfile.TemporaryDirectory() as directory:
            endpoint = Path(directory) / "tools.sock"
            # The relay starts before host tools, in its own network namespace.
            command = ["unshare", "-n", "sh", "-ec", 'ip link set lo up; exec "$@"', "--",
                       sys.executable, str(relay), directory + "/unused-egress",
                       directory + "/browser.sock", str(endpoint), "18962"]
            with subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE) as process:
                try:
                    self.assertTrue(select.select([process.stdout], [], [], 5)[0], "relay startup timed out")
                    self.assertTrue(process.stdout.readline().startswith(b"ready "))
                    client = ["nsenter", "-t", str(process.pid), "-n", sys.executable, "-c",
                              "import socket; s = socket.create_connection(('127.0.0.1', 18962), 3); "
                              "s.sendall(b'authenticated request'); print(s.recv(100).decode())"]
                    for response in (b"first server", b"restarted server"):
                        with socket.socket(socket.AF_UNIX) as server:
                            server.settimeout(3)
                            server.bind(str(endpoint))
                            server.listen()
                            with subprocess.Popen(client, stdout=subprocess.PIPE) as caller:
                                conn, _ = server.accept()
                                with conn, conn.makefile("rb") as request:
                                    self.assertEqual(request.read(len(b"authenticated request")),
                                                     b"authenticated request")
                                    conn.sendall(response)
                                self.assertEqual(caller.communicate(timeout=5)[0].strip(), response)
                        endpoint.unlink()
                finally:
                    process.stdin.close()
                    process.wait(timeout=5)


if __name__ == "__main__":
    unittest.main()
