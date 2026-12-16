"""Confine one Claude account's command to that account's own data.

Runs as root inside the account's fresh private mount namespace, after the
service sockets are masked and before the command drops to the work user.
Every account runs as the same Linux user, so the hiding below is what keeps
an account's terminal, Claude CLI and jobs away from the others:

- Claude account data: of claude-accounts and claude-shared/backups only this
  account's profile (and the common backups) stay; removed profiles, other
  desktops' profiles and archived default Desktop data are hidden. These
  folders are made first when missing, so data that moves in later is hidden
  too.
- The default login's credentials and the default Desktop's data under the
  home folder, and the workbench secrets of the editor and browser services.
- Other desktops' runtime folders (sockets, passwords, display keys).
- The link opener: /run/workbench-browser becomes this account's own opener
  folder, so the browser service knows the account from the socket a link
  arrives on rather than from what the caller claims. That folder belongs to
  the account's own group, which only this account's commands and Desktops
  carry: no other process of the work user may enter it, whatever path it
  takes.
- A read-only marker, /run/account-confine/account, names the account for
  services that check who connects to them.
- The account's own /tmp. The shared one holds the session buses of the
  default and application Desktops (with their unlocked keyrings), each
  account exit's upstream socket and every account's temporary files,
  launchers and path aliases. Of it only the sign-in markers of the account's
  own Claude configuration stay, which the controller reads to learn which
  terminal started a sign-in.
- A private PID namespace with its own /proc, so no process of another account
  (nor its environment, nor its mount view through /proc/<pid>/root) is
  visible. A small init forwards signals and reaps orphans; the namespace ends
  with the command.

A path that is a symbolic link or belongs to another user is never followed
while root: every directory is opened without following links and mounted
through its descriptor. Anything unexpected stops the command; it never runs
without the confinement.

Usage: account-confine.py --uid N --gid N --group N --account ID --profile ID
       [--desktop ID] [--home DIR] [--run DIR] [--tmp DIR] -- command...

--group is the account's own group (wbacct-<account>); the command starts
with it among its supplementary groups.
"""
import ctypes
import errno
import hashlib
import os
import pwd
import re
import signal
import stat
import sys

ID = re.compile(r"[0-9a-f]{24}")
MS_RDONLY, MS_NOSUID, MS_NODEV, MS_NOEXEC = 1, 2, 4, 8
MS_REMOUNT, MS_BIND, MS_REC = 32, 4096, 16384
CLONE_NEWPID = 0x20000000
PR_SET_NO_NEW_PRIVS = 38
O_PATH = getattr(os, "O_PATH", 0o10000000)
FORWARDED = ("SIGHUP", "SIGINT", "SIGQUIT", "SIGTERM", "SIGUSR1", "SIGUSR2", "SIGWINCH", "SIGCONT")

libc = ctypes.CDLL(None, use_errno=True)


class Refused(Exception):
    pass


def check(result, what):
    if result != 0:
        number = ctypes.get_errno()
        raise OSError(number, os.strerror(number), what)


def mount(source, target_fd, fstype, flags, data=None):
    encode = lambda value: None if value is None else os.fsencode(value)
    check(libc.mount(encode(source), encode(f"/proc/self/fd/{target_fd}"), encode(fstype),
                     ctypes.c_ulong(flags), encode(data)), "mount")


def open_dir(name, parent=None, uid=None):
    """Open a directory without following links; check its owner."""
    fd = os.open(name, O_PATH | os.O_NOFOLLOW | os.O_DIRECTORY | os.O_CLOEXEC, dir_fd=parent)
    if uid is not None and os.fstat(fd).st_uid != uid:
        os.close(fd)
        raise Refused(f"{name} does not belong to the work user")
    return fd


def open_owned(path, uid=None):
    """Open an absolute path one component at a time, following no link."""
    fd = os.open("/", O_PATH | os.O_DIRECTORY | os.O_CLOEXEC)
    try:
        for part in [part for part in path.split("/") if part]:
            child = open_dir(part, fd)
            os.close(fd)
            fd = child
        if uid is not None and os.fstat(fd).st_uid != uid:
            raise Refused(f"{path} does not belong to the work user")
        return fd
    except BaseException:
        os.close(fd)
        raise


def lookup(parent, name):
    try:
        return os.lstat(name, dir_fd=parent)
    except FileNotFoundError:
        return None


class Confinement:
    def __init__(self, uid, gid):
        self.uid, self.gid = uid, gid

    def blank(self, parent, name, keep=(), mode=0o700, owner=None, create=()):
        """Cover parent/name with a read-only tmpfs that shows only `keep`.

        Kept entries must be directories of the work user; those listed in
        `create` are made first when missing. Nothing happens when parent/name
        is missing, and a link there is refused.
        """
        info = lookup(parent, name)
        if info is None:
            return
        if not stat.S_ISDIR(info.st_mode):
            raise Refused(f"{name} is not a directory")
        target = open_dir(name, parent, owner)
        kept = {}
        try:
            for entry in keep:
                if entry in create and lookup(target, entry) is None:
                    os.mkdir(entry, 0o700, dir_fd=target)
                    os.chown(entry, self.uid, self.gid, dir_fd=target, follow_symlinks=False)
                if lookup(target, entry) is not None:
                    kept[entry] = open_dir(entry, target, self.uid)
            uid, gid = (self.uid, self.gid) if owner is None else (0, 0)
            mount("tmpfs", target, "tmpfs", MS_NOSUID | MS_NODEV,
                  f"mode={mode:o},uid={uid},gid={gid},size=64k,nr_inodes=256")
            # The tmpfs root is reached by walking into the mount point again.
            root = open_dir(name, parent)
            try:
                if os.fstat(root).st_dev == os.fstat(target).st_dev:
                    raise Refused(f"{name} was replaced while it was hidden")
                for entry, source in kept.items():
                    os.mkdir(entry, 0o700, dir_fd=root)
                    point = open_dir(entry, root)
                    try:
                        mount(f"/proc/self/fd/{source}", point, None, MS_BIND | MS_REC)
                    finally:
                        os.close(point)
                mount(None, root, None, MS_REMOUNT | MS_BIND | MS_RDONLY | MS_NOSUID | MS_NODEV)
            finally:
                os.close(root)
        finally:
            os.close(target)
            for source in kept.values():
                os.close(source)

    def ensure(self, parent, name):
        """Make parent/name, a folder of the work user, when it is missing.

        A folder made after the command starts would not be covered, so
        those that other accounts' data may later move into are made first."""
        if lookup(parent, name) is not None:
            return
        try:
            os.mkdir(name, 0o700, dir_fd=parent)
        except FileExistsError:
            return
        os.chown(name, self.uid, self.gid, dir_fd=parent, follow_symlinks=False)

    def mask_file(self, parent, name):
        info = lookup(parent, name)
        if info is None:
            return
        if not stat.S_ISREG(info.st_mode) or info.st_uid != self.uid:
            raise Refused(f"{name} is not a file of the work user")
        fd = os.open(name, O_PATH | os.O_NOFOLLOW | os.O_CLOEXEC, dir_fd=parent)
        try:
            if os.fstat(fd).st_ino != info.st_ino:
                raise Refused(f"{name} was replaced while it was hidden")
            mount("/dev/null", fd, None, MS_BIND)
        finally:
            os.close(fd)


def resolved(path):
    """Where a folder of the work user really is; links are resolved here only
    to find what to hide, never to choose what stays visible."""
    real = os.path.realpath(path)
    return real if os.path.lexists(real) else None


def at_parent(confine, path, action, **options):
    real = resolved(path)
    if real is None:
        return
    parent = open_owned(os.path.dirname(real), confine.uid)
    try:
        action(parent, os.path.basename(real), **options)
    finally:
        os.close(parent)


def make_folders(confine, top, relative):
    """Make each missing folder of top/relative; top must exist."""
    fd = open_owned(top, confine.uid)
    try:
        for part in relative.split("/"):
            confine.ensure(fd, part)
            child = open_dir(part, fd, confine.uid)
            os.close(fd)
            fd = child
    finally:
        os.close(fd)


def hide_home(confine, home, profile, desktop):
    share = os.path.join(home, ".local/share")
    # Data of earlier versions keeps its former name until an update moves it;
    # either name may be a link to the other.
    roots = []
    for name in ("workbench", "cage"):
        real = resolved(os.path.join(share, name))
        if real is not None and real not in roots:
            roots.append(real)
    own_backups = (profile, "common", "runtime-memory")
    for data in roots:
        for relative in ("claude-accounts", "claude-accounts-removed", "desktop-archives", "claude-shared/backups"):
            make_folders(confine, data, relative)
        at_parent(confine, os.path.join(data, "claude-accounts"), confine.blank, keep=(profile,), create=(profile,))
        at_parent(confine, os.path.join(data, "claude-accounts-removed"), confine.blank)
        at_parent(confine, os.path.join(data, "desktop-archives"), confine.blank)
        at_parent(confine, os.path.join(data, "claude-shared/backups"), confine.blank, keep=own_backups, create=own_backups)
    if roots:
        make_folders(confine, share, "desktop-profiles")
    at_parent(confine, os.path.join(share, "desktop-profiles"), confine.blank, keep=(desktop,) if desktop else ())
    # The default Desktop's Electron profile and keyring.
    for relative in (".local/share/Claude", ".local/share/keyrings", ".config/Claude", ".cache/Claude"):
        at_parent(confine, os.path.join(home, relative), confine.blank)
    if profile != "default":
        at_parent(confine, os.path.join(home, ".claude/.credentials.json"), confine.mask_file)
    # The editor's password opens a shell outside every account.
    for name in ("code-server.yaml", "browser-password", "desktop-password"):
        at_parent(confine, os.path.join(home, ".config/workbench", name), confine.mask_file)


# The account folders in the shared /tmp, under a folder only root may change.
TMP_ACCOUNTS = ".workbench-accounts"


def config_paths(home, profile):
    """Where the account's Claude configuration really is, as client_runtime
    names its sign-in marker after it."""
    if profile == "default":
        return [os.path.realpath(os.path.join(home, ".claude"))]
    share = os.path.join(home, ".local/share")
    roots = [real for real in (resolved(os.path.join(share, name)) for name in ("workbench", "cage")) if real is not None]
    found = []
    for data in roots or [os.path.join(share, "workbench")]:
        path = os.path.realpath(os.path.join(data, "claude-accounts", profile, "config"))
        if path not in found:
            found.append(path)
    return found


def root_folder(parent, name):
    """parent/name, a folder of root that no one else may change."""
    try:
        os.mkdir(name, 0o711, dir_fd=parent)
    except FileExistsError:
        pass
    fd = os.open(name, O_PATH | os.O_NOFOLLOW | os.O_DIRECTORY | os.O_CLOEXEC, dir_fd=parent)
    info = os.fstat(fd)
    if info.st_uid != 0 or info.st_mode & 0o022:
        os.close(fd)
        raise Refused(f"{name} does not belong to root alone")
    return fd


def user_file(confine, parent, name):
    """parent/name, an empty file of the work user when it is missing."""
    try:
        fd = os.open(name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_CLOEXEC, 0o600, dir_fd=parent)
    except FileExistsError:
        pass
    else:
        try:
            os.fchown(fd, confine.uid, confine.gid)
        finally:
            os.close(fd)
    fd = os.open(name, O_PATH | os.O_NOFOLLOW | os.O_CLOEXEC, dir_fd=parent)
    info = os.fstat(fd)
    if not stat.S_ISREG(info.st_mode) or info.st_uid != confine.uid or info.st_nlink != 1:
        os.close(fd)
        raise Refused(f"{name} is not a file of the work user")
    return fd


def private_tmp(confine, tmp, home, account, configs):
    """Give the command its account's own /tmp, shared by the account's
    commands: tmp/.workbench-accounts/<account>."""
    tmp_fd = open_owned(tmp, 0)
    opened = []
    try:
        mode = os.fstat(tmp_fd).st_mode
        if mode & 0o022 and not mode & stat.S_ISVTX:
            raise Refused("the temporary folder is open to everyone but not sticky")
        base = root_folder(tmp_fd, TMP_ACCOUNTS)
        try:
            confine.ensure(base, account)
            own = open_dir(account, base, confine.uid)
        finally:
            os.close(base)
        opened.append(own)
        # client_runtime's folder, by the home folder it is named after. The
        # account's commands get their own; only the sign-in markers of the
        # account's own configuration are the shared ones.
        runtime = "runtime-" + hashlib.sha256(home.encode()).hexdigest()[:16]
        confine.ensure(tmp_fd, runtime)
        shared = open_dir(runtime, tmp_fd, confine.uid)
        opened.append(shared)
        if os.fstat(shared).st_mode & 0o077:
            raise Refused(f"{runtime} is open to others")
        confine.ensure(own, runtime)
        private = open_dir(runtime, own, confine.uid)
        opened.append(private)
        for config in configs:
            name = "auth-" + hashlib.sha256(config.encode()).hexdigest()
            source = user_file(confine, shared, name)
            opened.append(source)
            point = user_file(confine, private, name)
            opened.append(point)
            mount(f"/proc/self/fd/{source}", point, None, MS_BIND)
        mount(f"/proc/self/fd/{own}", tmp_fd, None, MS_BIND | MS_REC)
        # The new /tmp is reached by walking into the mount point again.
        now = open_owned(tmp)
        try:
            if (os.fstat(now).st_dev, os.fstat(now).st_ino) != (os.fstat(own).st_dev, os.fstat(own).st_ino):
                raise Refused("the temporary folder was replaced while it was hidden")
        finally:
            os.close(now)
    finally:
        os.close(tmp_fd)
        for fd in opened:
            os.close(fd)


def bound_default_desktop(run_fd):
    """The account the default Desktop runs for, from the root-owned marker."""
    try:
        fd = os.open("systemd/system/desktop-session.service.d/account-scope",
                     os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC, dir_fd=run_fd)
    except OSError:
        return None
    try:
        info = os.fstat(fd)
        if info.st_uid != 0 or info.st_mode & 0o022:
            return None
        words = os.read(fd, 512).decode("ascii", "replace").split()
    finally:
        os.close(fd)
    return words[0] if words and ID.fullmatch(words[0]) else None


def hide_run(confine, run, account, desktop, group):
    run_fd = os.open(run, O_PATH | os.O_DIRECTORY | os.O_CLOEXEC)
    try:
        if os.fstat(run_fd).st_uid != 0:
            raise Refused("the runtime folder does not belong to root")
        # Each Desktop's runtime folder holds its display key, viewer password
        # and the sockets of its file channel and browser. Folders of Desktops
        # started later are not covered; see the remaining risks.
        default_owner = bound_default_desktop(run_fd)
        listing = os.open(".", os.O_RDONLY | os.O_DIRECTORY | os.O_CLOEXEC, dir_fd=run_fd)
        try:
            names = sorted(name for name in os.listdir(listing) if name.startswith("desktop-"))
        finally:
            os.close(listing)
        for name in names:
            if name == f"desktop-{desktop}" or name == "desktop-session" and default_owner == account:
                continue
            info = lookup(run_fd, name)
            if info is not None and stat.S_ISDIR(info.st_mode) and not stat.S_ISLNK(info.st_mode):
                confine.blank(run_fd, name, mode=0, owner=info.st_uid)
        opener(run_fd, account, confine.uid, group)
        marker(run_fd, account)
    finally:
        os.close(run_fd)


def service_dir(parent, name, owner, group):
    """parent/name, made by root, owned by the browser service and `group`.

    Members of the group may connect to a socket there but never place one."""
    if lookup(parent, name) is None:
        os.mkdir(name, 0o750, dir_fd=parent)
        os.chown(name, owner, group, dir_fd=parent, follow_symlinks=False)
        os.chmod(name, 0o2750, dir_fd=parent)
    fd = open_dir(name, parent, owner)
    info = os.fstat(fd)
    if (info.st_gid, stat.S_IMODE(info.st_mode)) != (group, 0o2750):
        # Left by an account group that was made again: set it right.
        os.close(fd)
        writable = os.open(name, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC, dir_fd=parent)
        try:
            if os.fstat(writable).st_uid != owner:
                raise Refused(f"{name} does not belong to the browser service")
            os.fchown(writable, owner, group)
            os.fchmod(writable, 0o2750)
        finally:
            os.close(writable)
        fd = open_dir(name, parent, owner)
    return fd


def opener(run_fd, account, uid, group):
    """Replace the shared link opener folder by this account's own."""
    info = lookup(run_fd, "workbench-browser")
    if info is None:
        return
    if not stat.S_ISDIR(info.st_mode) or info.st_uid in (0, uid):
        raise Refused("the opener folder does not belong to the browser service")
    if group in (0, info.st_gid):
        raise Refused("the account group is not the account's own")
    shared = open_dir("workbench-browser", run_fd, info.st_uid)
    try:
        accounts = service_dir(shared, "accounts", info.st_uid, info.st_gid)
        try:
            own = service_dir(accounts, account, info.st_uid, group)
            try:
                mount(f"/proc/self/fd/{own}", shared, None, MS_BIND)
            finally:
                os.close(own)
        finally:
            os.close(accounts)
    finally:
        os.close(shared)


def marker(run_fd, account):
    if lookup(run_fd, "account-confine") is None:
        os.mkdir("account-confine", 0o755, dir_fd=run_fd)
    target = open_dir("account-confine", run_fd, 0)
    try:
        mount("tmpfs", target, "tmpfs", MS_NOSUID | MS_NODEV | MS_NOEXEC, "mode=0755,size=4k,nr_inodes=8")
        root = open_dir("account-confine", run_fd)
        try:
            fd = os.open("account", os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_CLOEXEC, 0o444, dir_fd=root)
            with os.fdopen(fd, "w") as stream:
                stream.write(account + "\n")
            mount(None, root, None, MS_REMOUNT | MS_BIND | MS_RDONLY | MS_NOSUID | MS_NODEV | MS_NOEXEC)
        finally:
            os.close(root)
    finally:
        os.close(target)


def drop(uid, gid):
    if (os.getuid(), os.getgid()) != (uid, gid):
        try:
            os.initgroups(pwd.getpwuid(uid).pw_name, gid)
        except KeyError:
            os.setgroups([gid])
        os.setresgid(gid, gid, gid)
        os.setresuid(uid, uid, uid)
    check(libc.prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0), "prctl")


def forward_to(pid):
    def handler(signum, _frame):
        try:
            os.kill(pid, signum)
        except ProcessLookupError:
            pass
    for name in FORWARDED:
        signal.signal(getattr(signal, name), handler)


def exit_like(status):
    if os.WIFSIGNALED(status):
        number = os.WTERMSIG(status)
        signal.signal(number, signal.SIG_DFL)
        signal.pthread_sigmask(signal.SIG_UNBLOCK, [number])
        os.kill(os.getpid(), number)
        os._exit(128 + number)
    os._exit(os.WEXITSTATUS(status) if os.WIFEXITED(status) else 1)


def wait_for(pid, reap_all):
    while True:
        try:
            found, status = os.waitpid(-1 if reap_all else pid, 0)
        except ChildProcessError:
            os._exit(1)
        except InterruptedError:
            continue
        if found == pid:
            return status


def account_groups(uid, gid, group):
    try:
        groups = os.getgrouplist(pwd.getpwuid(uid).pw_name, gid)
    except KeyError:
        groups = [gid]
    return sorted(set(groups) | {group})


def run_in_pid_namespace(command, uid, gid, group):
    check(libc.unshare(CLONE_NEWPID), "unshare")
    sys.stdout.flush()
    sys.stderr.flush()
    init = os.fork()
    if init:
        # Outside: the session's process. It forwards what the terminal or
        # sudo sends and leaves with the command's status.
        drop(uid, gid)
        forward_to(init)
        exit_like(wait_for(init, False))
    # PID 1 of the account's namespace: its own /proc, then the command.
    try:
        proc = os.open("/proc", O_PATH | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC)
        try:
            mount("proc", proc, "proc", MS_NOSUID | MS_NODEV | MS_NOEXEC)
        finally:
            os.close(proc)
        groups = account_groups(uid, gid, group)
        child = os.fork()
        if child == 0:
            # The privilege drop that follows keeps these groups.
            os.setgroups(groups)
            # Python ignores these; the command must start with the defaults.
            for name in (*FORWARDED, "SIGPIPE", "SIGXFSZ"):
                signal.signal(getattr(signal, name), signal.SIG_DFL)
            os.execvp(command[0], command)
        drop(uid, gid)
        forward_to(child)
        exit_like(wait_for(child, True))
    except BaseException as error:  # never return into the caller's stack
        print(f"账号隔离未能建立：{error}", file=sys.stderr)
        os._exit(1)


def parse(argv):
    options, command = {}, []
    while argv:
        word = argv.pop(0)
        if word == "--":
            command = argv
            break
        if word not in ("--uid", "--gid", "--group", "--account", "--profile", "--desktop", "--home", "--run", "--tmp") or not argv:
            raise Refused(f"unknown option {word}")
        options[word[2:]] = argv.pop(0)
    if not command:
        raise Refused("no command")
    uid, gid, group = int(options["uid"]), int(options["gid"]), int(options["group"])
    if group <= 0 or group == gid:
        raise Refused("invalid account group")
    account, profile = options.get("account", ""), options.get("profile", "")
    desktop = options.get("desktop", "")
    if not ID.fullmatch(account) or not (profile == "default" or ID.fullmatch(profile)) or desktop and not ID.fullmatch(desktop):
        raise Refused("invalid account")
    home = options.get("home") or pwd.getpwuid(uid).pw_dir
    run, tmp = options.get("run", "/run"), options.get("tmp", "/tmp")
    if not all(os.path.isabs(path) for path in (home, run, tmp)):
        raise Refused("paths must be absolute")
    return uid, gid, group, account, profile, desktop, home, run, tmp, command


def main(argv):
    try:
        uid, gid, group, account, profile, desktop, home, run, tmp, command = parse(list(argv))
        confine = Confinement(uid, gid)
        configs = config_paths(home, profile)
        hide_home(confine, home, profile, desktop)
        private_tmp(confine, tmp, home, account, configs)
        hide_run(confine, run, account, desktop, group)
    except (OSError, ValueError, KeyError, Refused) as error:
        print(f"账号隔离未能建立：{error}", file=sys.stderr)
        return 1
    run_in_pid_namespace(command, uid, gid, group)
    return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
