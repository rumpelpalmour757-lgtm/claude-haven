"""Real mount and PID namespace checks of account-confine.py.

Run as root (also root in a container without CAP_SYS_ADMIN): each case
starts the helper in a new user and mount namespace that maps the first 65536
IDs to themselves, so file owners are real and nothing outside changes.
"""
import ctypes
import hashlib
import os
from pathlib import Path
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import time
import unittest

HELPER = str(Path(__file__).with_name("account-confine.py"))
OWN, OTHER = "a" * 24, "b" * 24
OWN_DESKTOP, OTHER_DESKTOP = "c" * 24, "d" * 24
USER, GROUP = 1000, 1000
SERVICE, OPEN_GROUP, ACCOUNT_GROUP = 1001, 1002, 1003
CLONE_NEWUSER, CLONE_NEWNS = 0x10000000, 0x00020000
MS_REC, MS_PRIVATE = 16384, 1 << 18
# Runs in the child: a new user and mount namespace, mapped by the parent.
NAMESPACE = """
import ctypes, os, sys
libc = ctypes.CDLL(None, use_errno=True)
ready, go = int(sys.argv[1]), int(sys.argv[2])
if libc.unshare(%d) != 0:
    sys.exit(90)
os.write(ready, b"1")
if os.read(go, 1) != b"1":
    sys.exit(91)
if libc.mount(None, b"/", None, ctypes.c_ulong(%d), None) != 0:
    sys.exit(92)
os.execv(sys.executable, [sys.executable, "-I", *sys.argv[3:]])
""" % (CLONE_NEWUSER | CLONE_NEWNS, MS_REC | MS_PRIVATE)


def confined(args, command, wait=True, script=HELPER):
    ready_r, ready_w = os.pipe()
    go_r, go_w = os.pipe()
    process = subprocess.Popen(
        [sys.executable, "-I", "-c", NAMESPACE, str(ready_w), str(go_r), script, *args, "--", *command],
        stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, pass_fds=(ready_w, go_r))
    os.close(ready_w)
    os.close(go_r)
    try:
        if os.read(ready_r, 1) != b"1":
            raise RuntimeError("the test namespace could not be made")
        for name in ("uid_map", "gid_map"):
            Path(f"/proc/{process.pid}/{name}").write_text("0 0 65536\n")
        os.write(go_w, b"1")
    finally:
        os.close(ready_r)
        os.close(go_w)
    if not wait:
        return process
    out, err = process.communicate(timeout=30)
    return process.returncode, out, err


# Runs in the test namespace, outside the confinement: a Desktop's file
# channel, then the helper with a client of it, then the same client
# unconfined. Prints what each client got.
FILE_CHANNEL = """
import importlib.util, os, subprocess, sys, tempfile
files_path, folder, account, mark, uid, helper, *rest = sys.argv[1:]
cut = rest.index("--")
helper_args, client = rest[:cut], rest[cut + 1:]
spec = importlib.util.spec_from_file_location("desktop_files", files_path)
files = importlib.util.module_from_spec(spec)
spec.loader.exec_module(files)
path = os.path.join(folder, "files.sock")
server = files.FileServer(path, files.Handler)
server.expected_uid = int(uid)
server.require_cgroup = True
server.own_cgroup = files.read_cgroup("self")
server.account = account
server.account_mark = mark
server.broker = files.Broker(tempfile.mkdtemp())
os.chmod(path, 0o666)
# The channel runs as the work user, as in its Desktop: it may read only
# what that user may of the connecting process.
serving = os.fork()
if serving == 0:
    os.setgroups([])
    os.setresgid(int(uid), int(uid), int(uid))
    os.setresuid(int(uid), int(uid), int(uid))
    server.serve_forever()
    os._exit(0)
# As the terminal wrapper starts it: in a mount namespace of its own.
inside = subprocess.run(["unshare", "-m", sys.executable, "-I", helper, *helper_args, "--", *client], capture_output=True, text=True)
outside = subprocess.run(client, capture_output=True, text=True)
os.kill(serving, 9)
os.waitpid(serving, 0)
print("confined", inside.stdout.strip() or "refused", "outside", outside.stdout.strip() or "refused")
sys.stderr.write(inside.stderr + outside.stderr)
"""
FILES = str(Path(__file__).resolve().parents[1] / "cage" / "desktop-files.py")


# CI sets ACCOUNT_CONFINE_REQUIRED=1 so that a runner that cannot run these
# cases fails instead of skipping them.
RUNNABLE = sys.platform == "linux" and os.geteuid() == 0
if os.environ.get("ACCOUNT_CONFINE_REQUIRED") == "1" and not RUNNABLE:
    raise SystemExit("account confinement tests need Linux and root")


@unittest.skipUnless(RUNNABLE, "maps a range of IDs into a user namespace: Linux, as root")
class AccountConfineTest(unittest.TestCase):
    def setUp(self):
        self.root = Path(tempfile.mkdtemp())
        os.chmod(self.root, 0o755)
        self.home = self.root / "home"
        self.run_dir = self.root / "run"
        self.data = self.home / ".local/share/workbench"
        self.accounts = self.data / "claude-accounts"
        self.write(f"claude-accounts/{OWN}/config/.credentials.json", "own-token")
        self.write(f"claude-accounts/{OTHER}/config/.credentials.json", "other-token")
        self.write(f"claude-accounts-removed/{OTHER}/config/.credentials.json", "removed-token")
        self.write("desktop-archives/default-x/.config/Claude/config.json", "archived")
        self.write(f"claude-shared/backups/{OTHER}/claude.json", "other-backup")
        self.write(f"claude-shared/backups/{OWN}/claude.json", "own-backup")
        self.write("claude-shared/backups/common/settings.json", "common-backup")
        self.write("claude-shared/resources.lock", "")
        self.write_home(f".local/share/desktop-profiles/{OWN_DESKTOP}/home/.config/chromium/Cookies", "own-cookies")
        self.write_home(f".local/share/desktop-profiles/{OTHER_DESKTOP}/home/.config/chromium/Cookies", "other-cookies")
        self.write_home(".claude/.credentials.json", "default-token")
        self.write_home(".claude/settings.json", "shared-settings")
        self.write_home(".config/Claude/config.json", "desktop-token")
        self.write_home(".local/share/keyrings/login.keyring", "keyring")
        self.write_home(".config/workbench/code-server.yaml", "password: editor")
        self.write_home(".config/workbench/theme-variant", "dark")
        self.chown_tree(self.root / "home")
        os.chown(self.root, 0, 0)
        # The runtime folder belongs to root, as /run does.
        (self.run_dir / f"desktop-{OTHER_DESKTOP}").mkdir(parents=True)
        (self.run_dir / f"desktop-{OTHER_DESKTOP}" / "password").write_text("viewer")
        (self.run_dir / f"desktop-{OWN_DESKTOP}").mkdir()
        (self.run_dir / f"desktop-{OWN_DESKTOP}" / "account-browser.sock").write_text("")
        (self.run_dir / "desktop-session").mkdir()
        (self.run_dir / "desktop-session" / "password").write_text("default-viewer")
        for name in (f"desktop-{OTHER_DESKTOP}", f"desktop-{OWN_DESKTOP}", "desktop-session"):
            self.chown_tree(self.run_dir / name)
            os.chmod(self.run_dir / name, 0o700)
        opener = self.run_dir / "workbench-browser"
        opener.mkdir()
        (opener / "open.sock").write_text("shared")
        os.chown(opener, SERVICE, OPEN_GROUP)
        os.chmod(opener, 0o2750)
        # /tmp belongs to root and is open to all, as on the guest: the
        # default Desktop's session bus, another account exit's upstream
        # socket and client_runtime's folder with a launcher and another
        # account's sign-in marker.
        self.tmp = self.root / "tmp"
        self.tmp.mkdir()
        os.chmod(self.tmp, 0o1777)
        (self.tmp / "dbus-Xq3wZ0aa").write_text("default desktop bus")
        (self.tmp / ("socket-" + "f" * 24)).write_text("other exit")
        self.runtime = self.tmp / ("runtime-" + hashlib.sha256(str(self.home).encode()).hexdigest()[:16])
        self.runtime.mkdir()
        os.chmod(self.runtime, 0o700)
        (self.runtime / "launcher.py").write_text("shared launcher")
        (self.runtime / self.marker(OTHER)).write_text("other sign-in")
        self.chown_tree(self.runtime)
        for name in ("dbus-Xq3wZ0aa", "socket-" + "f" * 24):
            os.chown(self.tmp / name, USER, GROUP)

    def tearDown(self):
        subprocess.run(["chmod", "-R", "u+rwX", str(self.root)], check=False)
        shutil.rmtree(self.root, ignore_errors=True)

    def write(self, relative, text):
        self.write_home(str((self.data / relative).relative_to(self.home)), text)

    def write_home(self, relative, text):
        path = self.home / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)

    def chown_tree(self, top):
        for path in [top, *top.rglob("*")]:
            os.chown(path, USER, GROUP, follow_symlinks=False)

    def marker(self, profile):
        """client_runtime's sign-in marker of a profile's configuration."""
        config = self.home / ".claude" if profile == "default" else self.accounts / profile / "config"
        return "auth-" + hashlib.sha256(os.path.realpath(config).encode()).hexdigest()

    def args(self, profile=OWN, desktop=OWN_DESKTOP, account=OWN, group=ACCOUNT_GROUP):
        args = ["--uid", str(USER), "--gid", str(GROUP), "--group", str(group), "--account", account, "--profile", profile,
                "--home", str(self.home), "--run", str(self.run_dir), "--tmp", str(self.tmp)]
        return args + (["--desktop", desktop] if desktop else [])

    def as_user(self, script):
        return ["setpriv", f"--reuid={USER}", f"--regid={GROUP}", f"--groups={OPEN_GROUP}", "--no-new-privs", "sh", "-c", script]

    def run_user(self, script, **options):
        code, out, err = confined(self.args(**options), self.as_user(script))
        self.assertEqual(code, 0, err)
        return out

    def test_only_the_accounts_own_profile_is_visible(self):
        out = self.run_user(
            f'ls "{self.accounts}"; cat "{self.accounts}/{OWN}/config/.credentials.json"; echo; '
            f'cat "{self.accounts}/{OTHER}/config/.credentials.json" 2>/dev/null || echo other-hidden; '
            f'echo new > "{self.accounts}/{OWN}/config/written" && echo own-writable; '
            f'mkdir "{self.accounts}/{OTHER}" 2>/dev/null || echo root-read-only')
        self.assertEqual(out.split(), [OWN, "own-token", "other-hidden", "own-writable", "root-read-only"])
        self.assertEqual((self.accounts / OWN / "config/written").read_text(), "new\n")
        self.assertEqual((self.accounts / OTHER / "config/.credentials.json").read_text(), "other-token")

    def test_a_new_login_gets_its_own_profile_folder(self):
        new = "e" * 24
        out = self.run_user(f'ls "{self.accounts}"; mkdir -p "{self.accounts}/{new}/config" && echo made',
                            profile=new, account=new)
        self.assertEqual(out.split(), [new, "made"])
        self.assertEqual((self.accounts / new).stat().st_uid, USER)
        self.assertTrue((self.accounts / new / "config").is_dir())

    def test_other_account_data_and_default_secrets_are_hidden(self):
        home, data = self.home, self.data
        out = self.run_user(
            "for f in "
            f'"{data}/claude-accounts-removed/{OTHER}/config/.credentials.json" '
            f'"{data}/desktop-archives/default-x/.config/Claude/config.json" '
            f'"{data}/claude-shared/backups/{OTHER}/claude.json" '
            f'"{home}/.local/share/desktop-profiles/{OTHER_DESKTOP}/home/.config/chromium/Cookies" '
            f'"{home}/.config/Claude/config.json" "{home}/.local/share/keyrings/login.keyring"; '
            'do test -e "$f" && echo "visible $f"; done; '
            f'printf "[%s]" "$(cat "{home}/.claude/.credentials.json")"; '
            f'printf "[%s]" "$(cat "{home}/.config/workbench/code-server.yaml")"; echo; '
            f'cat "{home}/.claude/settings.json" "{home}/.config/workbench/theme-variant"; echo; '
            f'cat "{data}/claude-shared/backups/{OWN}/claude.json" "{data}/claude-shared/backups/common/settings.json"; echo; '
            f'ls "{data}/claude-shared/backups"; '
            f'cat "{home}/.local/share/desktop-profiles/{OWN_DESKTOP}/home/.config/chromium/Cookies"; echo; '
            f'test -e "{data}/claude-shared/resources.lock" && echo lock-shared')
        self.assertNotIn("visible", out)
        self.assertEqual(out.split(), ["[][]", "shared-settingsdark", "own-backupcommon-backup",
                                       OWN, "common", "runtime-memory", "own-cookies", "lock-shared"])

    def test_the_default_account_keeps_its_own_login(self):
        out = self.run_user(f'cat "{self.home}/.claude/.credentials.json"; echo; ls "{self.accounts}"; '
                            f'test -e "{self.accounts}/{OWN}" || echo managed-hidden',
                            profile="default", desktop="")
        self.assertEqual(out.split(), ["default-token", "default", "managed-hidden"])

    def test_former_data_name_is_hidden_through_either_name(self):
        former = self.home / ".local/share/cage"
        self.data.rename(former)
        os.symlink("cage", self.data)
        os.chown(self.data, USER, GROUP, follow_symlinks=False)
        out = self.run_user(f'ls "{self.accounts}" "{former}/claude-accounts"')
        self.assertEqual(sorted(set(out.split()) - {f"{self.accounts}:", f"{former}/claude-accounts:"}), [OWN])

    def test_data_folders_made_later_stay_hidden(self):
        # Another account's removal or archive may be the first to make these
        # folders while the command runs; they are made before it starts.
        for name in ("claude-accounts-removed", "desktop-archives", "claude-shared"):
            shutil.rmtree(self.data / name)
        shutil.rmtree(self.home / ".local/share/desktop-profiles")
        go = self.root / "go"
        process = confined(self.args(), self.as_user(
            f'echo ready; while [ ! -e "{go}" ]; do sleep 0.05; done; '
            f'for f in "{self.data}/claude-accounts-removed/{OTHER}/config/.credentials.json" '
            f'"{self.data}/desktop-archives/default-y/config.json" '
            f'"{self.data}/claude-shared/backups/{OTHER}/claude.json" '
            f'"{self.home}/.local/share/desktop-profiles/{OTHER_DESKTOP}/home/Cookies"; '
            'do test -e "$f" && echo "visible $f"; done; echo checked'), wait=False)
        try:
            self.assertEqual(process.stdout.readline(), "ready\n")
            self.write(f"claude-accounts-removed/{OTHER}/config/.credentials.json", "removed-token")
            self.write("desktop-archives/default-y/config.json", "archived")
            self.write(f"claude-shared/backups/{OTHER}/claude.json", "other-backup")
            self.write_home(f".local/share/desktop-profiles/{OTHER_DESKTOP}/home/Cookies", "other-cookies")
            go.write_text("")
            out, err = process.communicate(timeout=15)
        finally:
            if process.poll() is None:
                process.kill()
                process.communicate()
        self.assertEqual((process.returncode, out), (0, "checked\n"), err)
        for name in ("claude-accounts-removed", "desktop-archives", "claude-shared/backups"):
            self.assertEqual((self.data / name).stat().st_uid, USER)

    def test_other_desktops_runtime_folders_are_hidden(self):
        out = self.run_user(
            f'cat "{self.run_dir}/desktop-{OTHER_DESKTOP}/password" 2>/dev/null || echo other-hidden; '
            f'cat "{self.run_dir}/desktop-session/password" 2>/dev/null || echo session-hidden; '
            f'ls "{self.run_dir}/desktop-{OWN_DESKTOP}"')
        self.assertEqual(out.split(), ["other-hidden", "session-hidden", "account-browser.sock"])

    def test_the_default_desktop_stays_reachable_for_its_own_account(self):
        scope = self.run_dir / "systemd/system/desktop-session.service.d/account-scope"
        scope.parent.mkdir(parents=True)
        scope.write_text(f"{OWN} shared {OWN} subject\n")
        out = self.run_user(f'cat "{self.run_dir}/desktop-session/password"')
        self.assertEqual(out.split(), ["default-viewer"])
        scope.write_text(f"{OTHER} shared {OTHER} subject\n")
        out = self.run_user(f'cat "{self.run_dir}/desktop-session/password" 2>/dev/null || echo session-hidden')
        self.assertEqual(out.split(), ["session-hidden"])

    def keep_groups(self, script):
        return ["setpriv", f"--reuid={USER}", f"--regid={GROUP}", "--keep-groups", "--no-new-privs", "sh", "-c", script]

    def test_the_opener_folder_is_the_accounts_own(self):
        code, out, err = confined(self.args(), self.keep_groups(
            f'id -G; ls -A "{self.run_dir}/workbench-browser"; echo end; '
            f'touch "{self.run_dir}/workbench-browser/open.sock" 2>/dev/null || echo cannot-place'))
        self.assertEqual(code, 0, err)
        groups, *rest = out.splitlines()
        self.assertIn(str(ACCOUNT_GROUP), groups.split())
        self.assertEqual(" ".join(rest).split(), ["end", "cannot-place"])
        accounts = self.run_dir / "workbench-browser/accounts"
        own = accounts / OWN
        for path, group in ((accounts, OPEN_GROUP), (own, ACCOUNT_GROUP)):
            info = path.stat()
            self.assertEqual((info.st_uid, info.st_gid, info.st_mode & 0o7777), (SERVICE, group, 0o2750))
        # A socket the browser service places there later appears inside.
        script = f'while ! test -e "{self.run_dir}/workbench-browser/open.sock"; do sleep 0.05; done; cat "{self.run_dir}/workbench-browser/open.sock"'
        process = confined(self.args(), self.keep_groups(script), wait=False)
        time.sleep(0.5)
        (own / "open.sock").write_text("account")
        out, err = process.communicate(timeout=10)
        self.assertEqual((process.returncode, out), (0, "account"), err)
        # Outside the account, the work user with the opener group cannot
        # enter the folder by its real path: only the account group may.
        outside = subprocess.run(self.as_user(f'cat "{own}/open.sock" 2>/dev/null || echo denied'),
                                 capture_output=True, text=True, timeout=10)
        self.assertEqual(outside.stdout.split(), ["denied"])

    def test_a_folder_left_with_another_group_is_set_right(self):
        own = self.run_dir / "workbench-browser/accounts" / OWN
        own.mkdir(parents=True)
        for path in (own.parent, own):
            os.chown(path, SERVICE, OPEN_GROUP)
            os.chmod(path, 0o2755)
        os.chmod(own.parent, 0o2750)
        self.run_user("true")
        info = own.stat()
        self.assertEqual((info.st_uid, info.st_gid, info.st_mode & 0o7777), (SERVICE, ACCOUNT_GROUP, 0o2750))
        # A folder that is not the browser service's own is never taken.
        os.chown(own, USER, GROUP)
        code, out, err = confined(self.args(), self.as_user("echo ran"))
        self.assertEqual((code, out), (1, ""), err)

    def test_a_desktop_file_channel_refuses_another_accounts_command(self):
        # The real helper and the real /proc: the channel reads the mark from
        # the connecting process's own mount view.
        folder = self.root / "channel"
        folder.mkdir()
        driver = self.root / "file-channel.py"
        driver.write_text(FILE_CHANNEL)
        mark = str((self.run_dir / "account-confine/account").relative_to("/"))
        client = self.as_user(
            f'exec python3 -I -c "import socket,sys; s=socket.socket(socket.AF_UNIX); s.settimeout(5); '
            f's.connect(\'{folder}/files.sock\'); s.sendall(b\'GET /requests HTTP/1.0\\r\\n\\r\\n\'); '
            f'print(s.recv(64).split()[1].decode())" 2>/dev/null')
        results = {}
        for account in (OWN, OTHER, ""):
            code, out, err = confined([FILES, str(folder), account, mark, str(USER), HELPER, *self.args()], client, script=str(driver))
            self.assertEqual(code, 0, err)
            results[account or "none"] = out.split()
            (folder / "files.sock").unlink()
        # The account's own command and the host controller's (outside every
        # account) reach the account's Desktop; another account's does not,
        # and a Desktop of no account admits no account's command.
        self.assertEqual(results, {OWN: ["confined", "200", "outside", "200"],
                                   OTHER: ["confined", "refused", "outside", "200"],
                                   "none": ["confined", "refused", "outside", "200"]})

    def test_marker_names_the_account_and_is_read_only(self):
        out = self.run_user(f'cat "{self.run_dir}/account-confine/account"; '
                            f'echo x > "{self.run_dir}/account-confine/account" 2>/dev/null || echo read-only')
        self.assertEqual(out.split(), [OWN, "read-only"])
        self.assertEqual(list((self.run_dir / "account-confine").iterdir()), [])

    def test_no_process_outside_the_account_is_visible(self):
        outside = subprocess.Popen(["sleep", "60"])
        try:
            out = self.run_user(f'test -e /proc/{outside.pid} && echo outside-visible; '
                                'ls /proc | grep -c "^[0-9]"; '
                                'grep -E "^(Uid|NoNewPrivs):" /proc/1/status | tr -s "\\t " " "')
        finally:
            outside.kill()
            outside.wait()
        lines = out.splitlines()
        self.assertNotIn("outside-visible", out)
        self.assertLessEqual(int(lines[0]), 4)
        self.assertIn(f"Uid: {USER} {USER} {USER} {USER}", lines)
        self.assertIn("NoNewPrivs: 1", lines)

    def test_status_signals_and_leftover_processes(self):
        code, _, err = confined(self.args(), self.as_user("exit 7"))
        self.assertEqual(code, 7, err)
        marker = self.root / "left"
        process = confined(self.args(), self.as_user(
            f'(trap "" HUP; sleep 30; touch "{marker}") & trap "echo term; exit 3" TERM; echo ready; while :; do sleep 0.05; done'), wait=False)
        self.assertEqual(process.stdout.readline(), "ready\n")
        process.send_signal(signal.SIGTERM)
        out, err = process.communicate(timeout=10)
        self.assertEqual((process.returncode, out), (3, "term\n"), err)
        time.sleep(0.2)
        # The namespace ended with the command; nothing of it keeps running.
        found = subprocess.run(["pgrep", "-f", f"touch {marker}"], capture_output=True, text=True).stdout
        self.assertEqual(found.strip(), "")

    def test_the_shared_temporary_folder_is_hidden(self):
        runtime = f"{self.tmp}/{self.runtime.name}"
        out = self.run_user(
            f'ls -A "{self.tmp}"; echo note > "{self.tmp}/own-note" && echo written; '
            f'cat "{runtime}/launcher.py" 2>/dev/null || echo launcher-hidden; '
            f'cat "{self.tmp}/dbus-Xq3wZ0aa" "{self.tmp}/socket-{"f" * 24}" 2>/dev/null || echo sockets-hidden')
        self.assertEqual(out.split(), [self.runtime.name, "written", "launcher-hidden", "sockets-hidden"])
        accounts = self.tmp / ".workbench-accounts"
        self.assertEqual((accounts / OWN / "own-note").read_text(), "note\n")
        self.assertFalse((self.tmp / "own-note").exists())
        self.assertEqual((accounts.stat().st_uid, stat.S_IMODE(accounts.stat().st_mode)), (0, 0o711))
        own = (accounts / OWN).stat()
        self.assertEqual((own.st_uid, stat.S_IMODE(own.st_mode)), (USER, 0o700))
        self.assertEqual((self.runtime / "launcher.py").read_text(), "shared launcher")

    def test_the_controller_still_reads_the_accounts_sign_in_marker(self):
        own, other = self.marker(OWN), self.marker(OTHER)
        runtime = f"{self.tmp}/{self.runtime.name}"
        out = self.run_user(
            f'ls -A "{runtime}"; echo started > "{runtime}/{own}" && echo recorded; '
            f'cat "{runtime}/{other}" 2>/dev/null || echo other-hidden')
        self.assertEqual(out.split(), [own, "recorded", "other-hidden"])
        # The controller reads the shared /tmp.
        self.assertEqual((self.runtime / own).read_text(), "started\n")
        self.assertEqual((self.runtime / other).read_text(), "other sign-in")
        self.assertEqual((self.runtime / own).stat().st_uid, USER)

    def test_the_default_login_keeps_its_own_sign_in_marker(self):
        own = self.marker("default")
        out = self.run_user(f'echo started > "{self.tmp}/{self.runtime.name}/{own}" && echo recorded', profile="default")
        self.assertEqual(out.split(), ["recorded"])
        self.assertEqual((self.runtime / own).read_text(), "started\n")

    def test_an_accounts_commands_share_their_temporary_folder(self):
        self.run_user(f'echo kept > "{self.tmp}/shared-note"')
        self.assertEqual(self.run_user(f'cat "{self.tmp}/shared-note"').strip(), "kept")
        out = self.run_user(f'ls -A "{self.tmp}"; cat "{self.tmp}/shared-note" 2>/dev/null || echo hidden',
                            profile=OTHER, account=OTHER, desktop=OTHER_DESKTOP)
        self.assertEqual(out.split(), [self.runtime.name, "hidden"])

    def test_what_the_user_could_have_planted_in_tmp_is_refused(self):
        # Each case starts again from a fresh setUp, so names are taken then.
        def taken_folder():
            accounts = self.tmp / ".workbench-accounts"
            accounts.mkdir()
            os.chown(accounts, USER, GROUP)

        def linked_folder():
            target = self.root / "elsewhere"
            target.mkdir()
            os.symlink(target, self.tmp / ".workbench-accounts")

        def linked_marker():
            marker = self.runtime / self.marker(OWN)
            os.symlink(self.accounts / OTHER / "config/.credentials.json", marker)
            os.chown(marker, USER, GROUP, follow_symlinks=False)

        def hard_linked_marker():
            (self.runtime / "copy").write_text("x")
            os.chown(self.runtime / "copy", USER, GROUP)
            os.link(self.runtime / "copy", self.runtime / self.marker(OWN))

        def open_runtime():
            os.chmod(self.runtime, 0o755)

        def open_tmp():
            os.chmod(self.tmp, 0o777)

        for plant in (taken_folder, linked_folder, linked_marker, hard_linked_marker, open_runtime, open_tmp):
            with self.subTest(plant.__name__):
                plant()
                code, out, err = confined(self.args(), self.as_user("echo ran"))
                self.assertEqual((code, out), (1, ""), err)
                self.assertIn("账号隔离未能建立", err)
            self.tearDown()
            self.setUp()

    def test_a_link_never_chooses_what_stays_visible(self):
        own = self.accounts / OWN
        shutil.rmtree(own)
        os.symlink(self.accounts / OTHER, own)
        os.chown(own, USER, GROUP, follow_symlinks=False)
        code, out, err = confined(self.args(), self.as_user("echo ran"))
        self.assertEqual((code, out), (1, ""))
        self.assertIn("账号隔离未能建立", err)

    def test_invalid_accounts_are_refused(self):
        for options in ({"account": "../" + OWN[3:]}, {"profile": "x"}, {"desktop": "g" * 24},
                        {"group": 0}, {"group": GROUP}, {"group": OPEN_GROUP}):
            with self.subTest(**options):
                code, out, err = confined(self.args(**options), self.as_user("echo ran"))
                self.assertEqual((code, out), (1, ""))


if __name__ == "__main__":
    unittest.main()
