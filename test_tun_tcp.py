"""Synthetic Windows IP Helper tables. No live network or process queries."""
import ctypes
import struct
import unittest
from unittest.mock import patch

import tun_tcp


def table(family, *rows):
    # Deliberately leave all endpoint fields as opaque padding.
    fmt = '<I16xI' if family == 2 else '<48xII'
    return struct.pack('<I', len(rows)) + b''.join(struct.pack(fmt, *r) for r in rows)


class PendingTests(unittest.TestCase):
    def measure(self, v4, v6, grow=False):
        calls = []

        def fake(buffer, length, sort, family, kind, reserved):
            self.assertEqual((sort, kind, reserved), (False, 4, 0))
            self.assertIn(family, (2, 23))
            calls.append(family)
            blob = v4 if family == 2 else v6
            if isinstance(blob, int):
                return blob
            size = ctypes.cast(length, ctypes.POINTER(ctypes.c_uint32))
            if buffer is None:
                size[0] = 4 if grow else len(blob)
                return 122
            if size[0] < len(blob):
                size[0] = len(blob)
                return 122
            ctypes.memmove(buffer, blob, len(blob))
            size[0] = len(blob)
            return 0

        with patch.object(tun_tcp, '_reader', return_value=fake):
            result = tun_tcp.pending_connections((41, 42))
        self.assertLessEqual(len(calls), 10)
        return result

    def test_only_owned_syn_sent_both_families(self):
        v4 = table(2, (3, 41), (3, 41), (5, 42), (3, 99))
        v6 = table(23, (4, 41), (3, 42), (3, 99))
        self.assertEqual(self.measure(v4, v6), 3)
        self.assertEqual(self.measure(v4, v6, grow=True), 3)

    def test_zero_requires_two_valid_tables(self):
        self.assertEqual(self.measure(table(2), table(23)), 0)
        self.assertIsNone(self.measure(table(2, (3, 41)), 5))
        self.assertIsNone(self.measure(50, table(23)))

    def test_malformed_tables_are_unknown(self):
        for data in (b'\x01', table(2, (3, 41))[:-1], b'\xff' * 4):
            with self.subTest(size=len(data)):
                self.assertIsNone(self.measure(data, table(23)))

    def test_untrusted_input_never_queries_windows(self):
        with patch.object(tun_tcp, '_reader') as reader:
            for bad in (None, (), [41], (False,), (1.0,), (-1,), (0,), (1 << 32,), (41, 41)):
                self.assertIsNone(tun_tcp.pending_connections(bad))
            reader.assert_not_called()

    def test_api_unavailable_or_unbounded_size(self):
        for error in (AttributeError(), OSError(), ctypes.ArgumentError()):
            with patch.object(tun_tcp, '_reader', side_effect=error):
                self.assertIsNone(tun_tcp.pending_connections((41,)))

        def unreasonable(buffer, length, *args):
            self.assertIsNone(buffer)
            ctypes.cast(length, ctypes.POINTER(ctypes.c_uint32))[0] = 0xffffffff
            return 122

        with patch.object(tun_tcp, '_reader', return_value=unreasonable):
            self.assertIsNone(tun_tcp.pending_connections((41,)))


if __name__ == '__main__':
    unittest.main()
