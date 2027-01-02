"""Persistent, account-scoped Windows Filtering Platform rules for Haven.

The guard is a separate local service. No permit rule overrides another policy.
Only elevated, explicit install/remove may write. Reading the live BFE objects
requires no elevation and never depends on a marker file or a cached result.
"""
import argparse
import ctypes as C
import hashlib
import ipaddress
import re
import secrets
import sys
import uuid
from contextlib import contextmanager
from functools import cache

ACCOUNT = "HavenProtected"
DESCRIPTION = "Claude Haven dedicated account"
PORT = 17991
# Windows SDK fwpmu.h, fwpmtypes.h and fwptypes.h. Use fixed-width Windows types
# so the serialized plan and its regression tests work on non-Windows hosts too.
U32, U16, U8, PTR, TEXT = C.c_uint32, C.c_uint16, C.c_uint8, C.c_void_p, C.c_wchar_p
ALE_V4 = "c38d57d1-05a7-4c33-904f-7fbceee60e82"
ALE_V6 = "4a72393b-319f-44bc-84c3-ba54dcb3b6b4"
USER = "af043a0a-b34d-4f86-979c-c90371af6e66"
ADDRESS = "b235ae9a-1d64-49b8-a44c-5ff3d9095045"
REMOTE_PORT = "c35a604d-d22b-4e1a-91b4-68f674ee674b"
PROTOCOL = "3971ef2b-623e-4f9a-8cb1-6e79b806b9a7"
SUBLAYER = "5d20125f-f82c-482d-9436-60a697c47bd4"
PERSISTENT, DISABLED = 1, 32
BLOCK, SECURITY_DESCRIPTOR = 0x1001, 14
EQUAL, NOT_EQUAL = 0, 10
FILTER_MISSING, SUBLAYER_MISSING = 0x80320003, 0x80320007
# Read only for authenticated callers and Local Service. No writes to the
# engine ACL, parent containers, or policies owned by other applications.
READ_POLICY = "D:(A;;GA;;;SY)(A;;GA;;;BA)(A;;0x80;;;AU)(A;;0x80;;;LS)"


class _Guid(C.Structure):
    _fields_ = [("parts", U32 * 4)]

    def __init__(self, key):
        super().__init__()
        C.memmove(C.byref(self), uuid.UUID(key).bytes_le, 16)


class _Display(C.Structure):
    _fields_ = [("name", TEXT), ("description", TEXT)]


class _Blob(C.Structure):
    _fields_ = [("size", U32), ("data", PTR)]


class _SubLayer(C.Structure):
    _fields_ = [("key", _Guid), ("display", _Display), ("flags", U32),
                ("provider", PTR), ("data", _Blob), ("weight", U16)]


class _Payload(C.Union):
    _fields_ = [("u8", U8), ("u16", U16), ("u32", U32), ("descriptor", C.POINTER(_Blob))]


class _Value(C.Structure):
    _fields_ = [("kind", U32), ("payload", _Payload)]


class _Condition(C.Structure):
    _fields_ = [("key", _Guid), ("match", U32), ("value", _Value)]


class _Action(C.Structure):
    _fields_ = [("kind", U32), ("key", _Guid)]


class _Context(C.Union):
    _fields_ = [("raw", C.c_uint64), ("key", _Guid)]


class _Filter(C.Structure):
    _fields_ = [("key", _Guid), ("display", _Display), ("flags", U32),
                ("provider", PTR), ("data", _Blob), ("layer", _Guid), ("sublayer", _Guid),
                ("weight", _Value), ("count", U32), ("conditions", C.POINTER(_Condition)),
                ("action", _Action), ("context", _Context), ("reserved", PTR),
                ("id", C.c_uint64), ("effective", _Value)]


class _User23(C.Structure):
    _fields_ = [("name", TEXT), ("full_name", TEXT), ("comment", TEXT), ("flags", U32), ("sid", PTR)]


# Cache only the system library bindings, never account or filter state.
@cache
def _dll(name):
    if sys.platform != "win32" or C.sizeof(PTR) != 8:
        raise OSError("64-bit Windows Python required")
    return C.WinDLL(name + ".dll", winmode=0x800, use_last_error=True)  # SYSTEM32


def _require(result):
    if not result:
        raise C.WinError(C.get_last_error())


def _status(code):
    if code:
        raise OSError(f"Windows API status 0x{code & 0xffffffff:08x}")


# MIB_IPFORWARD_ROW2, with SOCKADDR_INET unions stored inline. Addresses
# are consulted only for equality during one process, never sent or saved.
class _Route(C.Structure):
    _fields_ = [("luid", C.c_uint64), ("index", U32), ("destination", U8 * 28),
                ("prefix", U8), ("padding", U8 * 3), ("gateway", U8 * 28), ("site", U8),
                ("valid", U32), ("preferred", U32), ("metric", U32), ("protocol", U32),
                ("loopback", U8), ("auto", U8), ("publish", U8), ("immortal", U8),
                ("age", U32), ("origin", U32)]


class _Table(C.Structure):
    _fields_ = [("count", U32), ("rows", _Route * 1)]


_LINK_KEY = secrets.token_bytes(32)


def _uplink(row):
    kind, tunnel = row.media_properties[1:3]
    if (row.oper_status != 1 or list(row.admin_and_media) != [1, 1] or row.flags & ~5
            or not any(row.guid) or tunnel or kind not in (6, 62, 69, 71, 117, 160, 243, 244)):
        return False
    if row.flags & 1:  # HardwareInterface, including USB tethering and mobile broadband.
        return True
    # Same narrowly identified external switch exception as v2rayn_watch.
    alias, description = (bytes(text).decode("utf-16-le").partition("\0")[0]
                          for text in (row.alias, row.description))
    return (kind == 6 and re.fullmatch(r"vEthernet(?:\s+\(.+\))?(?:\s+#?\d+)?", alias, re.I)
            and re.fullmatch(r"Hyper-V Virtual Ethernet Adapter(?: #\d+)?", description, re.I))


def _network_token(routes, lookup):
    links, evidence = {}, {4: set(), 6: set()}
    for route in routes:
        if route.prefix or route.loopback or not route.valid or not route.luid:
            continue
        family = bytes(route.destination[:2])
        if family != bytes(route.gateway[:2]) or family not in (b"\x02\x00", b"\x17\x00"):
            continue
        field = slice(4, 8) if family == b"\x02\x00" else slice(8, 24)
        if any(route.destination[field]):
            continue
        if route.index not in links:
            links[route.index] = lookup(route.index)
        row = links[route.index]
        if row.luid != route.luid or row.index != route.index:
            return None  # Interface was replaced during this read.
        if not _uplink(row):
            continue
        hop = ipaddress.ip_address(bytes(route.gateway[field]))
        if hop.is_loopback or hop.is_multicast or (hop.version == 4 and hop.is_reserved):
            continue
        # Cellular point-to-point interfaces can have an on-link default.
        if hop.is_unspecified and not (row.media_properties[1] in (243, 244) and row.media_properties[5] == 3):
            continue
        evidence[hop.version].add(bytes(row.guid) + bytes(row.network_guid) + family + hop.packed)
    # Routers withdraw and announce IPv6 again all the time. With an IPv4 default that is not a handover.
    evidence = evidence[4] or evidence[6]
    if not evidence:
        return None
    return hashlib.blake2s(b"".join(sorted(evidence)), key=_LINK_KEY, digest_size=16).digest()


def network_token():
    """Read live local IPv4/IPv6 defaults. Internet reachability still needs the exit check."""
    try:
        import wifi_observation as interfaces
        if C.sizeof(_Route) != 104 or _Table.rows.offset != 8:
            return None
        api, table = _dll("iphlpapi"), C.POINTER(_Table)()
        _status(api.GetIpForwardTable2(0, C.byref(table)))  # AF_UNSPEC
        try:
            read = interfaces._entry_reader()
            count = table.contents.count
            if not 0 < count <= 262144:
                return None
            routes = (_Route * count).from_address(C.addressof(table.contents.rows))
            return _network_token(routes, lambda i: interfaces.interface_row(read, i, statistics=False))
        finally:
            api.FreeMibTable(table)
    except (ImportError, AttributeError, OSError, ValueError, C.ArgumentError):
        return None


def _sid_text(sid):
    result = TEXT()
    _require(_dll("advapi32").ConvertSidToStringSidW(PTR(sid), C.byref(result)))
    try:
        return result.value
    finally:
        _dll("kernel32").LocalFree(result)


def current_sid():
    # GetCurrentProcessToken() pseudo-handle, TokenUser = 1.
    result, used = C.create_string_buffer(512), U32()
    _require(_dll("advapi32").GetTokenInformation(PTR(-4), 1, result, len(result), C.byref(used)))
    return _sid_text(PTR.from_buffer(result).value)


def _admins_group():
    # Translate BUILTIN\Administrators on the local machine without assuming English.
    adv = _dll("advapi32")
    sid, name, domain, kind = PTR(), C.create_unicode_buffer(256), C.create_unicode_buffer(256), U32()
    _require(adv.ConvertStringSidToSidW("S-1-5-32-544", C.byref(sid)))
    try:
        _require(adv.LookupAccountSidW(None, sid, name, C.byref(U32(len(name))),
                                        domain, C.byref(U32(len(domain))), C.byref(kind)))
        return name.value.casefold()
    finally:
        _dll("kernel32").LocalFree(sid)


def _dedicated(row):
    # UF_NORMAL_ACCOUNT, never a built-in account or a workstation trust identity.
    sid = _sid_text(row.sid)
    if (row.name != ACCOUNT or row.comment != DESCRIPTION or not row.flags & 0x200
            or not sid.startswith("S-1-5-21-") or int(sid.rsplit("-", 1)[1]) < 1000):
        raise OSError("Dedicated local account not confirmed")
    return sid


def account_sid():
    api = _dll("netapi32")
    row = C.POINTER(_User23)()
    _status(api.NetUserGetInfo(None, ACCOUNT, 23, C.byref(row)))
    try:
        sid = _dedicated(row.contents)
    finally:
        api.NetApiBufferFree(row)
    groups, count, total = C.POINTER(TEXT)(), U32(), U32()
    # LG_INCLUDE_INDIRECT, full list or fail. No partial authorization.
    _status(api.NetUserGetLocalGroups(None, ACCOUNT, 0, 1, C.byref(groups), -1,
                                      C.byref(count), C.byref(total)))
    try:
        admin = _admins_group()
        if count.value != total.value or any(groups[i].casefold() == admin for i in range(count.value)):
            raise OSError("A standard account is required")
    finally:
        if groups:
            api.NetApiBufferFree(groups)
    return sid


def _descriptor(sddl):
    ptr, size = PTR(), U32()
    _require(_dll("advapi32").ConvertStringSecurityDescriptorToSecurityDescriptorW(
        sddl, 1, C.byref(ptr), C.byref(size)))
    try:
        return C.string_at(ptr, size.value)
    finally:
        _dll("kernel32").LocalFree(ptr)


def _plan(descriptor):
    # FWPM_CONDITION_ALE_USER_ID matches an ACL granting FWP_ACTRL_MATCH_FILTER
    # to a specific user. Each independent BLOCK is one term of the complement
    # of (IPv4 AND loopback AND TCP AND guard port). No exception for UDP DNS.
    blob = _Blob(len(descriptor), C.cast(C.create_string_buffer(descriptor), PTR))
    identity = _Condition(_Guid(USER), EQUAL, _Value(SECURITY_DESCRIPTOR, _Payload(descriptor=C.pointer(blob))))
    sub = _SubLayer(_Guid(SUBLAYER), _Display("Haven dedicated account", None), PERSISTENT, weight=0x8100)
    rules = []
    for name, layer, field, kind, number in (
            ("v6", ALE_V6, None, 0, 0),
            ("v4 destination", ALE_V4, ADDRESS, 3, 0x7f000001),
            ("v4 protocol", ALE_V4, PROTOCOL, 1, 6),
            ("v4 port", ALE_V4, REMOTE_PORT, 2, PORT)):
        key = str(uuid.uuid5(uuid.UUID(SUBLAYER), name))
        terms = [identity]
        if field:
            terms.append(_Condition(_Guid(field), NOT_EQUAL, _Value(kind, _Payload(u32=number))))
        rules.append(_Filter(_Guid(key), _Display("Haven dedicated account " + name, None), PERSISTENT,
                             layer=_Guid(layer), sublayer=_Guid(SUBLAYER), count=len(terms),
                             conditions=(_Condition * len(terms))(*terms), action=_Action(BLOCK)))
    return [sub, *rules]


def _terms(rule):
    found = []
    for i in range(rule.count):
        term = rule.conditions[i]
        value, kind = term.value.payload, term.value.kind
        if kind == SECURITY_DESCRIPTOR:
            if not value.descriptor or not value.descriptor.contents.data or not 0 < value.descriptor.contents.size <= 65536:
                return None
            data = C.string_at(value.descriptor.contents.data, value.descriptor.contents.size)
        elif kind in (1, 2, 3):
            data = (value.u8, value.u16, value.u32)[kind - 1]
        else:
            return None
        found.append((bytes(term.key), term.match, kind, data))
    return sorted(found)


def _matches(expected, actual):
    if (bytes(expected.key) != bytes(actual.key) or expected.display.name != actual.display.name
            or actual.provider or not actual.flags & PERSISTENT or actual.flags & DISABLED):
        return False
    if isinstance(expected, _SubLayer):
        return expected.weight == actual.weight
    return (bytes(expected.layer) == bytes(actual.layer) and bytes(expected.sublayer) == bytes(actual.sublayer)
            and actual.action.kind == BLOCK and actual.count == expected.count and bool(actual.conditions)
            and _terms(expected) == _terms(actual))


class _Engine:
    def __init__(self):
        self.api, self.handle = _dll("fwpuclnt"), PTR()
        _status(self.api.FwpmEngineOpen0(None, 10, None, None, C.byref(self.handle)))  # RPC_C_AUTHN_WINNT

    def present(self, item):
        sub = isinstance(item, _SubLayer)
        get = self.api.FwpmSubLayerGetByKey0 if sub else self.api.FwpmFilterGetByKey0
        result = C.POINTER(type(item))()
        code = get(self.handle, C.byref(item.key), C.byref(result)) & 0xffffffff
        if code == (SUBLAYER_MISSING if sub else FILTER_MISSING):
            return False
        _status(code)
        try:
            if not _matches(item, result.contents):
                raise OSError("Existing WFP object does not match this account and policy")
            return True
        finally:
            self.api.FwpmFreeMemory0(C.byref(result))

    def add(self, item):
        acl = C.create_string_buffer(_descriptor(READ_POLICY))
        if isinstance(item, _SubLayer):
            _status(self.api.FwpmSubLayerAdd0(self.handle, C.byref(item), acl))
        else:
            _status(self.api.FwpmFilterAdd0(self.handle, C.byref(item), acl, None))

    def remove(self, item):
        delete = self.api.FwpmSubLayerDeleteByKey0 if isinstance(item, _SubLayer) else self.api.FwpmFilterDeleteByKey0
        _status(delete(self.handle, C.byref(item.key)))


@contextmanager
def _engine(write=False):
    engine = _Engine()
    try:
        if write:
            _status(engine.api.FwpmTransactionBegin0(engine.handle, 0))
        try:
            yield engine
            if write:
                _status(engine.api.FwpmTransactionCommit0(engine.handle))
        except BaseException:
            if write:
                engine.api.FwpmTransactionAbort0(engine.handle)
            raise
    finally:
        engine.api.FwpmEngineClose0(engine.handle)


def _policy(sid):
    return _plan(_descriptor(f"D:(A;;0x1;;;{sid})"))


def _verify(protected):
    try:
        sid = account_sid()
        if (current_sid() == sid) != protected:
            return False
        with _engine() as engine:
            return all(engine.present(item) for item in _policy(sid))
    except (OSError, ValueError, AttributeError):
        return False


def verify():
    """For the guard running outside the dedicated account."""
    return _verify(False)


def check():
    """For a launcher in the dedicated account. Never changes rules or connects."""
    return _verify(True)


def _update(install, *, exclusive=False):
    sid = account_sid()
    if sid == current_sid() or not _dll("shell32").IsUserAnAdmin():
        raise OSError("Use a different, elevated account")
    plan = _policy(sid)
    with _engine(write=True) as engine:
        # A conflicting object or a changed SID aborts the entire transaction.
        present = [engine.present(item) for item in plan]
        if install and exclusive and any(present):
            raise FileExistsError("Existing account policy")
        for i in (range(len(plan)) if install else reversed(range(len(plan)))):
            if install and not present[i]:
                engine.add(plan[i])
            elif not install and present[i]:
                engine.remove(plan[i])
        if account_sid() != sid or any(engine.present(item) != install for item in plan):
            raise OSError("Incomplete WFP operation")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    mode = parser.add_mutually_exclusive_group(required=True)
    for flag in ("install", "remove", "verify", "check"):
        mode.add_argument("--" + flag, action="store_true")
    options = parser.parse_args(argv)
    try:
        if options.install or options.remove:
            _update(options.install)
            if options.remove:
                print("Dedicated account policy removed. Direct networking is possible again.")
                return 0
        if check() if options.check else verify():
            print("Dedicated account policy confirmed.")
            return 0
    except (ValueError, OSError, AttributeError) as error:
        print(str(error), file=sys.stderr)
    print("Dedicated account policy NOT confirmed.", file=sys.stderr)
    return 1


if __name__ == "__main__":
    raise SystemExit(main())
