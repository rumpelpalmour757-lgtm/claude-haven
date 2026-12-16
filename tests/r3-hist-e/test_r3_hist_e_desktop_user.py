#!/usr/bin/env python3
"""Round-3 historical reproduction, group E: F4 at runtime.

linux-account-desktop.sh starts every account Desktop as a transient
systemd unit with User=$(id -un), so all account Desktops share one Linux
user. Each unit's RuntimeDirectory is 0700, but owned by that same user, so
one account Desktop's processes can read another's VNC password, Xauthority
and sockets. The fixed behaviour asserted here: two account Desktops run as
different users, and one cannot read the other's runtime or profile files.

What is real: the guest script itself, run twice as an unprivileged user,
and the processes that read the files (separate user IDs and network
namespaces, no new privileges, empty capability set). What stands in:
sudo, systemctl and systemd-run (systemd-run records its arguments; this
test then creates each RuntimeDirectory with the owner and mode systemd
would), and the desktop-start helper. Account IDs, passwords and file
contents are fictitious. Needs root, setpriv and unshare; skips otherwise.

Run: python3 -I tests/r3-hist-e/test_r3_hist_e_desktop_user.py <path to linux-account-desktop.sh>
"""
import json
import os
import pwd
import shutil
import stat
import subprocess
import sys
import tempfile
import unittest

SCRIPT = os.path.abspath(sys.argv.pop(1)) if len(sys.argv) > 1 and sys.argv[1].endswith(".sh") else None
ACCOUNT_A = "a" * 23 + "1"
ACCOUNT_B = "b" * 23 + "2"
WORKSPACE_USER = "nobody"
OTHER_UID = 61235

STUBS = {
    "sudo": '#!/bin/bash\nexec "$@"\n',
    "systemctl": '#!/bin/bash\ncase "$1" in\n  is-active) exit 3 ;;\n  show) echo inactive ;;\n  cat) exit 1 ;;\nesac\nexit 0\n',
    "systemd-run": '#!/bin/bash\nprintf "%s\\n" "$@" > "$R3HE_LOG/systemd-run-$(date +%s%N).args"\nexit 0\n',
}
START_HELPER = "desktop_start() { shift 2; \"$@\"; }\ndesktop_follow() { :; }\n"

READER = r"""
import json, os, sys
out = {"uid": os.getuid(), "reads": {}, "listing": None}
for path in sys.argv[2:]:
    try:
        with open(path, "rb") as f:
            out["reads"][os.path.basename(path)] = "read %d bytes" % len(f.read())
    except OSError as e:
        out["reads"][os.path.basename(path)] = e.__class__.__name__
try:
    out["listing"] = sorted(os.listdir(sys.argv[1]))
except OSError as e:
    out["listing"] = e.__class__.__name__
print(json.dumps(out))
"""


def have(tool):
    return shutil.which(tool) is not None


@unittest.skipUnless(SCRIPT and os.path.isfile(SCRIPT), "pass the path to linux-account-desktop.sh")
@unittest.skipUnless(os.geteuid() == 0 and have("setpriv") and have("unshare") and have("flock"), "needs root, setpriv, unshare and flock")
class AccountDesktopUser(unittest.TestCase):
    def setUp(self):
        self.root = tempfile.mkdtemp(prefix="r3he-f4-")
        os.chmod(self.root, 0o755)
        self.addCleanup(shutil.rmtree, self.root, True)
        self.work = pwd.getpwnam(WORKSPACE_USER)
        self.home = os.path.join(self.root, "home")
        self.log = os.path.join(self.root, "log")
        self.bin = os.path.join(self.root, "bin")
        self.lib = os.path.join(self.root, "lib")
        self.run = os.path.join(self.root, "run")
        for d in (self.home, self.log, self.bin, self.lib, self.run):
            os.mkdir(d)
        os.chown(self.home, self.work.pw_uid, self.work.pw_gid)
        os.chown(self.log, self.work.pw_uid, self.work.pw_gid)
        os.chmod(self.home, 0o700)
        for name, body in STUBS.items():
            p = os.path.join(self.bin, name)
            with open(p, "w") as f:
                f.write(body)
            os.chmod(p, 0o755)
        helper = os.path.join(self.lib, "desktop-start.sh")
        with open(helper, "w") as f:
            f.write(START_HELPER)
        os.chmod(helper, 0o644)
        with open(SCRIPT) as f:
            text = f.read()
        self.assertIn("/usr/local/lib/desktop-start.sh", text)
        self.script = os.path.join(self.lib, "linux-account-desktop.sh")
        with open(self.script, "w") as f:
            f.write(text.replace("/usr/local/lib/desktop-start.sh", helper))
        os.chmod(self.script, 0o755)

    def start(self, account):
        before = set(os.listdir(self.log))
        env = {"HOME": self.home, "PATH": self.bin + ":/usr/bin:/bin", "R3HE_LOG": self.log, "LANG": "C.UTF-8"}
        r = subprocess.run(
            ["setpriv", "--reuid=%d" % self.work.pw_uid, "--regid=%d" % self.work.pw_gid, "--clear-groups",
             "/bin/bash", self.script, account, "default", "shared", "persistent", "browser"],
            env=env, cwd="/", capture_output=True, text=True, timeout=60)
        self.assertEqual(r.returncode, 0, r.stderr[-500:])
        new = sorted(set(os.listdir(self.log)) - before)
        self.assertEqual(len(new), 1, "systemd-run was not called once")
        with open(os.path.join(self.log, new[0])) as f:
            args = f.read().splitlines()
        props = {}
        for a in args:
            if a.startswith("--property="):
                k, _, v = a[len("--property="):].partition("=")
                props.setdefault(k, v)
        return props

    def materialize(self, props, files):
        """Create RuntimeDirectory as systemd would: owned by User, given mode."""
        user = pwd.getpwnam(props["User"])
        d = os.path.join(self.run, props["RuntimeDirectory"])
        os.mkdir(d)
        os.chown(d, user.pw_uid, user.pw_gid)
        os.chmod(d, int(props["RuntimeDirectoryMode"], 8))
        paths = []
        for name, content in files.items():
            p = os.path.join(d, name)
            with open(p, "w") as f:
                f.write(content)
            os.chown(p, user.pw_uid, user.pw_gid)
            os.chmod(p, 0o600)
            paths.append(p)
        return d, user, paths

    def read_as(self, uid, gid, listing, paths):
        r = subprocess.run(
            ["unshare", "-n", "setpriv", "--reuid=%d" % uid, "--regid=%d" % gid, "--clear-groups",
             "--no-new-privs", "--bounding-set=-all", "--inh-caps=-all",
             "/usr/bin/python3", "-I", "-c", READER, listing] + paths,
            cwd="/", env={"PATH": "/usr/bin:/bin"}, capture_output=True, text=True, timeout=30)
        self.assertEqual(r.returncode, 0, r.stderr[-500:])
        return json.loads(r.stdout)

    def test_account_desktops_do_not_share_a_user(self):
        a = self.start(ACCOUNT_A)
        b = self.start(ACCOUNT_B)
        print("unit A: User=%s RuntimeDirectory=desktop-<A> Mode=%s PrivateTmp=%s NoNewPrivileges=%s" % (
            a.get("User"), a.get("RuntimeDirectoryMode"), a.get("PrivateTmp"), a.get("NoNewPrivileges")))
        print("unit B: User=%s RuntimeDirectory=desktop-<B> Mode=%s PrivateTmp=%s NoNewPrivileges=%s" % (
            b.get("User"), b.get("RuntimeDirectoryMode"), b.get("PrivateTmp"), b.get("NoNewPrivileges")))
        self.assertEqual(a.get("RuntimeDirectory"), "desktop-" + ACCOUNT_A)
        self.assertEqual(b.get("RuntimeDirectory"), "desktop-" + ACCOUNT_B)

        _, user_a, _ = self.materialize(a, {})
        run_b, user_b, files_b = self.materialize(b, {
            "vnc-password": "fixture-vnc-secret\n",
            "Xauthority": "fixture-xauth-cookie\n",
            "password": "fixture-desktop-password\n",
        })
        profile_b = os.path.join(self.home, ".local/share/desktop-profiles", ACCOUNT_B)
        self.assertTrue(os.path.isdir(profile_b), "the script did not create B's profile directory")
        info = os.stat(run_b)
        print("B runtime dir: owner=%s mode=%o; B profile dir owner=%s" % (
            pwd.getpwuid(info.st_uid).pw_name, stat.S_IMODE(info.st_mode), pwd.getpwuid(os.stat(profile_b).st_uid).pw_name))

        cross = self.read_as(user_a.pw_uid, user_a.pw_gid, profile_b, files_b)
        control = self.read_as(OTHER_UID, OTHER_UID, profile_b, files_b)
        print("A's process (uid %d) reading B: %s; listing B profile: %s" % (cross["uid"], cross["reads"], cross["listing"]))
        print("control (uid %d) reading B: %s; listing B profile: %s" % (control["uid"], control["reads"], control["listing"]))

        self.assertTrue(all(v == "PermissionError" for v in control["reads"].values()), "control: an unrelated user read B's files")
        problems = []
        if a.get("User") == b.get("User"):
            problems.append("both account Desktops run as User=%s" % a.get("User"))
        if any(v.startswith("read") for v in cross["reads"].values()):
            problems.append("A's Desktop user read B's runtime files: %s" % ", ".join(k for k, v in cross["reads"].items() if v.startswith("read")))
        if isinstance(cross["listing"], list):
            problems.append("A's Desktop user listed B's profile directory")
        if problems:
            self.fail("REPRODUCED F4: " + "; ".join(problems))


if __name__ == "__main__":
    unittest.main(verbosity=2)
