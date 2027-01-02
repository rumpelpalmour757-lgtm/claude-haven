"""Read a combined SYN_SENT count for previously verified Windows core PIDs."""
import ctypes
import struct


_DWORD = ctypes.c_uint32
_INSUFFICIENT_BUFFER = 122
_OWNER_PID_CONNECTIONS = 4
_SYN_SENT = 3
_MAX_BYTES = 64 * 1024 * 1024
# Windows AF_INET and AF_INET6. Skip endpoint bytes in both OWNER_PID rows.
_TABLES = ((2, struct.Struct('<I16xI')), (23, struct.Struct('<48xII')))


def _reader():
    fn = ctypes.WinDLL('iphlpapi.dll', winmode=0x800).GetExtendedTcpTable
    fn.argtypes = (ctypes.c_void_p, ctypes.POINTER(_DWORD), ctypes.c_int,
                   _DWORD, ctypes.c_int, _DWORD)
    fn.restype = _DWORD
    return fn


def _count(read, family, row, owners):
    size = _DWORD()
    buf = None
    for _ in range(4):  # Size query, then allow bounded growth between calls.
        result = read(buf, ctypes.byref(size), False, family, _OWNER_PID_CONNECTIONS, 0)
        if result == _INSUFFICIENT_BUFFER:
            if not 4 <= size.value <= _MAX_BYTES:
                return None
            buf = ctypes.create_string_buffer(size.value)
            continue
        if result or buf is None or not 4 <= size.value <= len(buf):
            return None
        entries, = struct.unpack_from('<I', buf)
        if entries > (size.value - 4) // row.size:
            return None
        total = 0
        for i in range(entries):
            state, pid = row.unpack_from(buf, 4 + i * row.size)
            if state == _SYN_SENT and pid in owners:
                total += 1
        return total
    return None


def pending_connections(pids):
    """Return a count only when ownership and both TCP tables are available."""
    if not isinstance(pids, tuple) or not pids:
        return None
    if any(type(pid) is not int or not 0 < pid <= 0xffffffff for pid in pids):
        return None
    owners = frozenset(pids)
    if len(owners) != len(pids):
        return None
    try:
        read = _reader()
        total = 0
        for family, row in _TABLES:
            count = _count(read, family, row, owners)
            if count is None:
                return None
            total += count
        return total
    except (AttributeError, OSError, ValueError, MemoryError, ctypes.ArgumentError, struct.error):
        return None
