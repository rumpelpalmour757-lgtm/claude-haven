"""Who may open pages in an account Desktop's own browser.

The socket opens pages with that Desktop's cookies and on its exit. Like the
file channel, it admits the host controller, the Desktop's own processes and
the account's own commands, never another Desktop or another account's
command. The check itself is the file channel's (desktop-files.py)."""
import importlib.util
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import unittest

HERE = Path(__file__).resolve().parent
OWN, OTHER = "a" * 24, "b" * 24

spec = importlib.util.spec_from_file_location("desktop_auth_browser", HERE / "desktop-auth-browser.py")
browser = importlib.util.module_from_spec(spec)
spec.loader.exec_module(browser)

# Runs the Desktop's browser socket with the file channel's check over a
# made-up /proc, as the account's Desktop would.
SERVE = """
import importlib.util, sys
def load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module
browser = load("desktop_auth_browser", sys.argv[1])
files = load("desktop_files", sys.argv[2])
browser.peer_check = lambda: files.peer_checker(proc_root=sys.argv[3], account=sys.argv[4])
sys.exit(browser.serve_account_browser(False))
"""


@unittest.skipUnless(sys.platform == "linux" and hasattr(socket, "SO_PEERCRED"), "requires Linux SO_PEERCRED")
class AccountBrowserSocketTests(unittest.TestCase):
    def setUp(self):
        self.temp = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.temp, True)
        self.runtime = self.temp / "runtime"
        self.home = self.temp / "home"
        self.bin = self.temp / "bin"
        for path in (self.runtime, self.home, self.bin):
            path.mkdir(mode=0o700)
        self.opened = self.temp / "opened"
        chromium = self.bin / "chromium"
        chromium.write_text(f"#!/bin/sh\nprintf '%s\\n' \"$*\" >> '{self.opened}'\n")
        chromium.chmod(0o755)
        # This test process is the peer: an account terminal (an SSH session
        # scope) of another account at first.
        self.proc = self.temp / "proc"
        self.mark = self.proc / str(os.getpid()) / "root/run/account-confine/account"
        for pid, cgroup in (("self", "/system.slice/desktop-cccc.service"),
                            (str(os.getpid()), "/user.slice/user-1000.slice/session-7.scope")):
            (self.proc / pid / "ns").mkdir(parents=True)
            (self.proc / pid / "cgroup").write_text(f"0::{cgroup}\n")
            os.symlink("user:[4026531837]", self.proc / pid / "ns/user")
            (self.proc / pid / "root/run").mkdir(parents=True)
        self.mark.parent.mkdir()
        self.mark.write_text(OTHER + "\n")

    def serve(self, account):
        env = {"PATH": f"{self.bin}:/usr/bin:/bin", "HOME": str(self.home), "XDG_RUNTIME_DIR": str(self.runtime)}
        server = subprocess.Popen([sys.executable, "-I", "-c", SERVE, str(HERE / "desktop-auth-browser.py"),
                                   str(HERE / "desktop-files.py"), str(self.proc), account],
                                  env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)

        def stop():
            server.terminate()
            server.communicate(timeout=10)
        self.addCleanup(stop)
        sock = self.runtime / "account-browser.sock"
        deadline = time.monotonic() + 10
        while not sock.is_socket():
            if server.poll() is not None or time.monotonic() > deadline:
                self.fail("the browser socket did not start: " + server.stderr.read())
            time.sleep(0.05)
        return sock

    def open(self, sock, address):
        try:
            return browser.send_account_address(sock, address)
        except OSError:
            return 1

    def opened_pages(self):
        return self.opened.read_text().split() if self.opened.exists() else []

    def test_only_the_accounts_own_commands_open_pages(self):
        sock = self.serve(OWN)
        self.assertEqual(self.open(sock, "https://example.invalid/other"), 1)
        self.assertNotIn("https://example.invalid/other", self.opened_pages())
        # The account's own terminal.
        self.mark.write_text(OWN + "\n")
        self.assertEqual(self.open(sock, "https://example.invalid/own"), 0)
        self.assertIn("https://example.invalid/own", self.opened_pages())
        # The host controller: outside every account.
        self.mark.unlink()
        self.assertEqual(self.open(sock, "https://example.invalid/controller"), 0)
        self.assertIn("https://example.invalid/controller", self.opened_pages())
        # Another Desktop, even with no mark.
        (self.proc / str(os.getpid()) / "cgroup").write_text("0::/system.slice/desktop-dddd.service\n")
        self.assertEqual(self.open(sock, "https://example.invalid/desktop"), 1)
        self.assertNotIn("https://example.invalid/desktop", self.opened_pages())

    def test_without_the_check_no_one_opens_pages(self):
        self.assertIsNone(browser.peer_check(str(self.temp / "missing")))
        checker = browser.peer_check(str(HERE / "desktop-files.py"))
        self.assertTrue(callable(checker))


if __name__ == "__main__":
    unittest.main()
