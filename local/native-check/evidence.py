"""Haven 0.5.0 · two-user, three-stage manual evidence cross-check.

No network, subprocesses or persistent files. A per-run account tag detects
mistakes in an honest two-console exercise. It is NOT remote attestation.
"""
import base64
import hashlib
import hmac
import os
import secrets
import sys
import time
import uuid

PHASES = ("启用前", "限制中", "撤回后")
FIELDS = ("真实应用", "原有 VPN 和代理", "新建 TCP", "UDP / QUIC", "DNS 和后台服务",
          "已有会话", "本地通信", "规则与独立端点记录")
# Earlier r3 packages shared their pairing format with r2. Bind both the
# product revision and the displayed format to every round and receipt.
PAIR_FORMAT = "P3"
VERSION = f"haven-evidence/0.5.0-r3/{PAIR_FORMAT}".encode("ascii")
MAX_RUN = 1800
MAX_STAGE = 600
PAIR_WINDOW = 300


class Stop(Exception):
    pass


def require(ok, why):
    if not ok:
        raise Stop(why)


class Deadline:
    """Reject backward time, long pauses and excessive clock disagreement."""
    def __init__(self):
        self.start = self.last = self.phase = (time.monotonic(), time.time())

    def check(self, now=None, since=None):
        now = now if now is not None else (time.monotonic(), time.time())
        elapsed = [n - a for n, a in zip(now, self.start)]
        require(all(n >= a for n, a in zip(now, self.last))
                and abs(elapsed[0] - elapsed[1]) <= 5
                and max(elapsed) < MAX_RUN
                and max(n - a for n, a in zip(now, self.phase)) < MAX_STAGE,
                "批次过期、时钟异常或暂停过久。")
        if since:
            require(max(n - a for n, a in zip(now, since)) < PAIR_WINDOW,
                    "两账户的记录间隔太长。")
        self.last = now
        return now


def boot_key(nonce, boot):
    """Bind this one run to the kernel boot session, never a device serial."""
    require(len(nonce) == 16 and len(boot) == 16 and boot not in (bytes(16), b"\xff"*16),
            "本次开机信息不可用。")
    return mac(nonce, b"boot/" + sys.platform.encode("ascii"), boot)


def boot_session():
    import ctypes as c
    failed = "无法核对本次系统启动信息。请保持原权限，不要改用硬件标识。"
    if sys.platform == "darwin":
        query = c.CDLL("/usr/lib/libSystem.B.dylib").sysctlbyname
        query.argtypes = [c.c_char_p, c.c_void_p, c.POINTER(c.c_size_t), c.c_void_p, c.c_size_t]
        buf = c.create_string_buffer(64)
        size = c.c_size_t(len(buf))
        require(query(b"kern.bootsessionuuid", buf, c.byref(size), None, 0) == 0
                and size.value in (36, 37) and len(buf.value) == 36, failed)
        return uuid.UUID(buf.value.decode("ascii")).bytes
    require(sys.platform == "win32", "仅支持 Windows 和 macOS 本机交互记录。")
    # SystemBootEnvironmentInformation is version dependent. Check the known
    # Windows 11 layout. Do not guess on a changed layout or missing API.
    from ctypes import wintypes as w
    query = c.WinDLL("ntdll", winmode=0x800).NtQuerySystemInformation
    query.argtypes = [w.DWORD, c.c_void_p, w.DWORD, c.POINTER(w.DWORD)]
    query.restype = c.c_long
    buf = c.create_string_buffer(32)
    used = w.DWORD()
    require(query(90, buf, len(buf), c.byref(used)) == 0 and used.value == 32, failed)
    return buf.raw[:16]  # BootIdentifier, never firmware or machine details.


def check_role(primary, admin):
    require(admin is primary, "账户与角色不匹配或无法核实。请用管理员的普通窗口记录主账户，标准用户记录工作账户。")


def win_role(primary, elevation_type, admin_attributes):
    # UAC's non-elevated split token retains the admin group as deny-only.
    # A token without a linked token alone does not prove a standard account.
    if (elevation_type == 3 and admin_attributes is not None
            and admin_attributes & 0x10 and not admin_attributes & 4):
        check_role(primary, True)
    elif elevation_type == 1 and admin_attributes is None:
        check_role(primary, False)
    else:
        raise Stop("登录令牌角色不明。请勿提权或调整安全设置。")


def identity(primary):
    """Check this process only. This does not certify effective permissions."""
    import ctypes as c
    if sys.platform == "darwin":
        uid = os.getuid()
        require(uid == os.geteuid() and 501 <= uid < 2147483647 and uid != 65534
                and os.getgid() == os.getegid(), "请用常规账户的普通终端。")
        # Query the process group list only. No name or directory lookup.
        query = c.CDLL("/usr/lib/libSystem.B.dylib").getgroups
        query.argtypes = [c.c_int, c.POINTER(c.c_uint32)]
        count = query(0, None)
        require(0 < count <= 2048, "无法核对当前登录组。")
        groups = (c.c_uint32 * count)()
        require(query(count, groups) == count, "当前登录组发生变化。")
        check_role(primary, os.getgid() == 80 or 80 in groups)
        return b"mac/" + str(uid).encode("ascii")
    require(sys.platform == "win32", "仅支持 Windows 和 macOS 本机交互记录。")
    from ctypes import wintypes as w
    kernel = c.WinDLL("kernel32", winmode=0x800)
    adv = c.WinDLL("advapi32", winmode=0x800)
    kernel.GetCurrentProcess.restype = w.HANDLE
    kernel.CloseHandle.argtypes = [w.HANDLE]
    adv.OpenProcessToken.argtypes = [w.HANDLE, w.DWORD, c.POINTER(w.HANDLE)]
    adv.GetTokenInformation.argtypes = [w.HANDLE, c.c_int, c.c_void_p, w.DWORD, c.POINTER(w.DWORD)]
    token = w.HANDLE()
    message = "无法核实本地账户，请使用普通权限。"

    def number(kind):
        used, value = w.DWORD(), w.DWORD()
        require(adv.GetTokenInformation(token, kind, c.byref(value), c.sizeof(value),
                                        c.byref(used)) and used.value == 4, message)
        return value.value

    def read(kind):
        used = w.DWORD()
        require(not adv.GetTokenInformation(token, kind, None, 0, c.byref(used))
                and 8 <= used.value <= 1024*1024, message)
        buf = c.create_string_buffer(used.value)
        require(adv.GetTokenInformation(token, kind, buf, len(buf), c.byref(used))
                and used.value == len(buf), message)
        return buf

    def sid(buf, ptr):
        require(ptr is not None, message)
        offset = ptr - c.addressof(buf)
        require(0 <= offset <= len(buf)-8 and buf[offset] == b"\x01", message)
        length = 8 + 4*buf[offset+1][0]
        require(8 <= length <= 68 and offset + length <= len(buf), message)
        return buf[offset:offset+length]

    class Entry(c.Structure):
        _fields_ = [("ptr", c.c_void_p), ("flags", w.DWORD)]

    class Groups(c.Structure):
        _fields_ = [("count", w.DWORD), ("first", Entry)]

    require(adv.OpenProcessToken(kernel.GetCurrentProcess(), 8, c.byref(token)), message)
    try:
        require(number(20) == 0, message)
        record = read(1)
        user = sid(record, c.c_void_p.from_buffer(record).value)
        # S-1-5-21-... excludes service principals, not every domain account.
        require(user.startswith(bytes.fromhex("010500000000000515000000")), message)
        buf = read(2)
        count = w.DWORD.from_buffer(buf).value
        require(0 < count <= (len(buf)-Groups.first.offset)//c.sizeof(Entry), message)
        admin = None
        interactive = False
        for i in range(count):
            entry = Entry.from_buffer(buf, Groups.first.offset + i*c.sizeof(Entry))
            group = sid(buf, entry.ptr)
            if group == bytes.fromhex("01020000000000052000000020020000"):  # S-1-5-32-544
                require(admin is None, message)
                admin = entry.flags
            if group == bytes.fromhex("010100000000000504000000"):  # S-1-5-4
                interactive = bool(entry.flags & 4) and not entry.flags & 0x10
        require(interactive, message)
        win_role(primary, number(18), admin)
        return b"win/" + user
    finally:
        kernel.CloseHandle(token)


def mac(key, purpose, body):
    return hmac.digest(key, VERSION + b"/" + purpose + b"/" + body, hashlib.sha256)


def context(nonce, primary):
    key = boot_key(nonce, boot_session())
    # Do not include the chosen role in the user tag, or a repeated user
    # could appear distinct simply by switching command-line arguments.
    return key, mac(key, b"local-user", identity(primary))[:8]


def statuses(value):
    require(len(value) == len(FIELDS) and all(c in "012" for c in value),
            "每项限用 1、2、0 三种代号。")
    require("2" not in value, "发现异常。")
    require("0" not in value, "有项目缺少独立证据。")
    return value


def receipt(key, user, phase, challenge, result):
    # A one-use response carries no account name, SID, UID, path or address.
    data = user + bytes([phase]) + bytes([int(result, 3) >> 8, int(result, 3) & 255])
    proof = mac(key, sys.platform.encode("ascii") + b"/work", challenge + data)[:10]
    return base64.b32encode(data + proof).decode("ascii").rstrip("=")


def verify(text, key, owner, expected, phase, challenge):
    require(len(text) == 34 and all(c in "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567" for c in text), "记录格式不符。")
    raw = base64.b32decode(text + "======")
    user = raw[:8]
    want = receipt(key, user, phase, challenge, "1" * len(FIELDS))
    require(hmac.compare_digest(text, want),
            f"回执不匹配。请先核对两边的工具版本均为修订 3、配对格式 {PAIR_FORMAT}，再核对本轮编号、系统启动环境、阶段和记录。")
    require(user != owner, "两边使用了同一账户。")
    require(expected is None or hmac.compare_digest(user, expected), "工作账户已改变。")
    return user


def read_code(prompt, n):
    s = input(prompt).strip().lower()
    require(len(s) == n * 2 and all(c in "0123456789abcdef" for c in s), "本轮码格式有误。")
    return bytes.fromhex(s)


def ask_status(i, primary):
    print("本阶段按顺序记录八项结果。仅记本机实测和独立核查，不要填入身份或原始数据。")
    if not primary and i == 1:
        print("工作账户按限制范围对照，意外对外通信记异常。单纯超时、无回复均属证据不足。")
    elif i == 0:
        print("仅在应用和原网络可用、已核实初始状态时按实测记录。")
    else:
        print("各项须与启用前对照。原应用、会话与网络异常立即停止。")
    print("   ".join(f"{n} {label}" for n, label in enumerate(FIELDS, 1)))
    return statuses(input("符合预期填 1，异常填 2，未测或证据不足填 0。依次输入八位 › ").strip())


def run(primary):
    require(sys.stdin.isatty() and sys.stdout.isatty() and sys.stderr.isatty(),
            "本机交互终端必需，请勿重定向记录。")
    require(sys.version_info >= (3, 10) and sys.flags.isolated and sys.dont_write_bytecode, "请用 Python 3.10+ 加 -I -B 参数启动。")
    print(f"Haven Local 0.5.0 修订 3 · 配对格式 {PAIR_FORMAT} · 只核对人工记录。全程不联网、不改设置、不保存数据。")
    print(f"请核实两边都显示配对格式 {PAIR_FORMAT}。缺少此标识或本轮编号不一致时，停止并核对两边的版本。")
    print("批次最多 30 分钟，每阶段 10 分钟。主账户填完后 5 分钟内核对工作账户。")
    print("仅在同一台授权测试机，使用不同的本地账户。请勿分享本轮码、阶段码和回执。")
    print("程序在内存中用当前用户、登录组和本次启动信息检查角色及批次，不读取硬件编号。")
    require(input("本人确认是本机真机实测，已核对身份和权限，非模拟、非转录旧数据。输入 1 继续 › ").strip() == "1",
            "真机条件未确认。")
    clock = Deadline()
    if primary:
        nonce = secrets.token_bytes(16)
    else:
        nonce = read_code("输入主账户本轮 32 位码 › ", 16)
    key, me = context(nonce, primary)
    peer = None
    if primary:
        print("把此码仅输入同机工作账户的 --work 窗口。", nonce.hex())
    print("本轮编号", mac(key, b"batch", b"")[:5].hex().upper(), "请与另一账户核对。")
    for i, name in enumerate(PHASES):
        clock.phase = clock.check()
        print("\n阶段", i+1, name, "·", "主账户" if primary else "工作账户")
        require(input("确认已进入该阶段并保留本轮独立证据，输入 1 继续 › ").strip() == "1",
                "该阶段未确认。")
        if not primary:
            challenge = read_code("输入本阶段 8 位码 › ", 4)
        clock.check()
        result = ask_status(i, primary)
        entered = clock.check()
        require((key, me) == context(nonce, primary), "当前账户或启动环境已改变。")
        if primary:
            # Only issue the challenge after the main user's observations.
            # An old work response must not wait outside the pairing window.
            challenge = secrets.token_bytes(4)
            print("本阶段专用码", challenge.hex())
            text = input("输入同阶段工作账户的 34 位回执 › ").strip().upper()
            require((key, me) == context(nonce, primary), "当前账户或启动环境已改变。")
            clock.check(since=entered)
            peer = verify(text, key, me, peer, i, challenge)
            print(name, "主账户、工作账户 · 两份人工记录已配对。")
        else:
            print("仅供本机主账户录入的回执", receipt(key, me, i, challenge, result))
        print("只有两边本阶段已核对且无异常，才可进入下一阶段。")
    if primary:
        print("六份人工记录格式与分组一致。尚需独立复核原始证据。")
    else:
        print("请由主账户核对回执。")
    print("同轮配对仍不能证明真实硬件、实际权限、流量或隔离效果，不可作为交付结论。")


def self_test():
    # Isolated, deliberately synthetic. Never emits a key, receipt or field result.
    a, b, key = bytes(8), bytes([1])*8, bytes(16)
    good = receipt(key, b, 1, b"test", "1"*8)
    require(verify(good, key, a, b, 1, b"test") == b, "self-test")
    deadline = Deadline()
    deadline.start = deadline.last = deadline.phase = (100, 100)
    deadline.check((101, 101))
    session = boot_key(key, b"A"*16)
    different_boot = boot_key(key, b"B"*16)
    different_run = boot_key(b"C"*16, b"A"*16)
    matched = receipt(session, b, 1, b"test", "1"*8)
    require(verify(matched, session, a, None, 1, b"test") == b, "self-test")
    check_role(True, True)
    check_role(False, False)
    win_role(True, 3, 0x10)
    win_role(False, 1, None)
    bad = [
        lambda: boot_key(key, bytes(16)),
        lambda: boot_key(key, b"A"*15),
        lambda: boot_key(bytes(15), b"A"*16),
        lambda: boot_key(key, b"\xff"*16),
        lambda: verify(matched, different_boot, a, b, 1, b"test"),
        lambda: verify(matched, different_run, a, b, 1, b"test"),
        lambda: verify(matched, key, a, b, 1, b"test"),
        lambda: verify("0"*34, key, a, b, 1, b"test"),
        lambda: check_role(True, False),
        lambda: check_role(False, True),
        lambda: win_role(False, 3, 0x10),
        lambda: win_role(True, 1, None),
        lambda: win_role(True, 2, 4),
        lambda: win_role(False, 1, 4),
        lambda: win_role(False, 3, None),
        lambda: win_role(True, 3, 0x14),
        lambda: win_role(True, 3, None),
        lambda: verify(good, key, a, None, 0, b"test"),
        lambda: verify(good, bytes([1])*16, a, b, 1, b"test"),
        lambda: verify(good, key, a, b, 1, b"2026"),
        lambda: verify(good, key, b, None, 1, b"test"),
        lambda: verify(good, key, a, a, 1, b"test"),
        lambda: verify(good, key, a, b, 1, b"test".upper()),
        lambda: verify(receipt(key, b, 1, b"test", "11111110"), key, a, b, 1, b"test"),
        lambda: statuses("11111112"), lambda: statuses("01111111"),
        lambda: statuses("1111111"), lambda: statuses("模拟数据"),
        lambda: deadline.check((99, 99)), lambda: deadline.check((102, 202)),
        lambda: deadline.check((700, 700)), lambda: deadline.check((402, 402), (101, 101)),
    ]
    for test in bad:
        try:
            test()
        except Stop:
            continue
        raise AssertionError("negative test")
    print(f"PASS offline self-test · {len(bad)} 个拒绝样例。仅模拟状态校验，无真机结论。配对格式 {PAIR_FORMAT}。")


def main():
    # Pipes can default to a legacy Windows code page such as CP950. Only
    # diagnostics and the offline self-test may be printed without a terminal.
    if not sys.stdout.isatty() and hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    if sys.argv[1:] == ["--self-test"]:
        self_test()
        return 0
    if sys.argv[1:] not in (["--main"], ["--work"]):
        print("仅支持 --main 主账户、--work 工作账户或 --self-test 离线自检。")
        return 2
    try:
        run(sys.argv[1] == "--main")
        return 0
    except Stop as e:
        print(e)
    except (OSError, ValueError, KeyboardInterrupt, EOFError, ImportError, AttributeError):
        print("已取消或无法核对本轮数据。")
    print("本轮不完整，暂停测试。若仍有限制请先按 CONTROL.md 从本机撤回。")
    return 2


if __name__ == "__main__":
    raise SystemExit(main())
