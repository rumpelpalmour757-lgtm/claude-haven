"""Offline WFP regressions. The disposable native test is tools/ci/haven_windows_live.ps1."""
import ctypes as C
import gc
import random
import unittest
from unittest.mock import patch, MagicMock

import windows_haven as w


def _matches_socket(rule, identity, v6, address, protocol, port):
    if bytes(rule.layer) != bytes(w._Guid(w.ALE_V6 if v6 else w.ALE_V4)):
        return False
    values = {bytes(w._Guid(key)): value for key, value in (
        (w.USER, identity), (w.ADDRESS, address), (w.PROTOCOL, protocol), (w.REMOTE_PORT, port))}
    return all((values[key] == value) == (operation == w.EQUAL)
               for key, operation, _, value in w._terms(rule))


class FilterTests(unittest.TestCase):
    def test_windows_abi_and_pinned_storage(self):
        if C.sizeof(w.PTR) == 8:
            self.assertEqual((C.sizeof(w._Filter), C.sizeof(w._SubLayer), C.sizeof(w._Condition)), (200, 72, 40))
        plan = w._plan(b"test descriptor")
        gc.collect()
        self.assertEqual(len({bytes(item.key) for item in plan}), 5)
        for rule in plan[1:]:
            self.assertEqual(rule.action.kind, w.BLOCK)
            self.assertTrue(rule.flags & w.PERSISTENT)
            self.assertIn((bytes(w._Guid(w.USER)), w.EQUAL, 14, b"test descriptor"), w._terms(rule))

    def test_exact_guard_exception_and_no_daily_account_match(self):
        rng = random.Random(20270102)
        rules = w._plan(b"dedicated")[1:]
        samples = [(False, 0x7f000001, 6, 17991), (True, 0x7f000001, 6, 17991)]
        for _ in range(2000):
            samples.append((rng.choice([False, True]),
                            rng.choice([0x7f000001, 0x7f000002, 0, rng.getrandbits(32)]),
                            rng.choice([6, 17, 1, 58, rng.getrandbits(8)]),
                            rng.choice([53, 17991, 80, 443, rng.getrandbits(16)])))
        for sample in samples:
            self.assertEqual(any(_matches_socket(r, b"dedicated", *sample) for r in rules),
                             sample != (False, 0x7f000001, 6, 17991), sample)
            self.assertFalse(any(_matches_socket(r, b"daily", *sample) for r in rules), sample)

    def test_readback_refuses_changed_filter_or_recreated_user(self):
        expected = w._plan(b"user")[-1]
        self.assertTrue(w._matches(expected, w._plan(b"user")[-1]))
        self.assertFalse(w._matches(expected, w._plan(b"new user")[-1]))
        for field, value in (("flags", 0), ("flags", w.DISABLED | w.PERSISTENT), ("count", 1),
                             ("action", w._Action(0x1002)), ("layer", w._Guid(w.ALE_V6)),
                             ("sublayer", w._Guid(w.USER)), ("provider", 1)):
            rule = w._plan(b"user")[-1]
            setattr(rule, field, value)
            self.assertFalse(w._matches(expected, rule), field)
        for field, value in (("match", w.EQUAL), ("key", w._Guid(w.PROTOCOL)),
                             ("value", w._Value(2, w._Payload(u16=17990)))):
            rule = w._plan(b"user")[-1]
            setattr(rule.conditions[1], field, value)
            self.assertFalse(w._matches(expected, rule), field)

    def test_refuses_unmarked_and_builtin_accounts(self):
        for name, comment, flags, rid in ((w.ACCOUNT, "", 512, 1001), ("daily", w.DESCRIPTION, 512, 1001),
                                           (w.ACCOUNT, w.DESCRIPTION, 512, 500), (w.ACCOUNT, w.DESCRIPTION, 0, 1001)):
            with patch.object(w, "_sid_text", return_value=f"S-1-5-21-111-222-333-{rid}"):
                with self.assertRaises(OSError):
                    w._dedicated(w._User23(name, "", comment, flags, None))

    def test_guard_and_launcher_roles_never_interchange_and_fail_closed(self):
        with patch.object(w, "account_sid", return_value="protected"), patch.object(w, "current_sid") as me, \
                patch.object(w, "_engine") as open_engine, patch.object(w, "_policy", return_value=[1, 2]):
            me.return_value = "protected"
            self.assertTrue(w.check())
            self.assertFalse(w.verify())
            me.return_value = "broker"
            self.assertFalse(w.check())
            self.assertTrue(w.verify())
            open_engine.return_value.__enter__.return_value.present.side_effect = [True, False]
            self.assertFalse(w.verify())
            open_engine.side_effect = OSError("BFE unavailable")
            self.assertFalse(w.verify())
            me.return_value = "protected"
            self.assertFalse(w.check())

    def test_never_write_to_own_account_or_from_nonadmin(self):
        with patch.object(w, "account_sid", return_value="protected"), patch.object(w, "current_sid") as me, \
                patch.object(w, "_dll") as dll, patch.object(w, "_engine") as open_engine:
            for current, admin in (("protected", True), ("other", False)):
                me.return_value = current
                dll.return_value.IsUserAnAdmin.return_value = admin
                for install in (True, False):
                    with self.assertRaises(OSError):
                        w._update(install)
            open_engine.assert_not_called()

    def test_conflict_add_failure_or_changed_user_aborts_every_write(self):
        with patch.object(w, "account_sid") as sid, patch.object(w, "current_sid", return_value="admin"), \
                patch.object(w, "_dll"), patch.object(w, "_policy", return_value=[1, 2, 3]), \
                patch.object(w, "_Engine") as create:
            for problem in ("conflict", "partial", "sid"):
                engine = MagicMock()
                create.return_value = engine
                engine.api.FwpmTransactionBegin0.return_value = 0
                sid.side_effect = ["A", "B" if problem == "sid" else "A"]
                engine.present.side_effect = [False, OSError()] if problem == "conflict" else [False] * 3
                if problem == "partial":
                    engine.add.side_effect = [None, OSError()]
                with self.assertRaises(OSError):
                    w._update(True)
                if problem == "conflict":
                    engine.add.assert_not_called()
                engine.api.FwpmTransactionAbort0.assert_called_once()
                engine.api.FwpmTransactionCommit0.assert_not_called()
                engine.api.FwpmEngineClose0.assert_called_once()


class NetworkTests(unittest.TestCase):
    def setUp(self):
        import wifi_observation as wifi
        self.row = wifi._InterfaceRow(index=5, luid=44, flags=5, oper_status=1)
        self.row.guid[0] = self.row.network_guid[0] = 1
        self.row.media_properties[1] = 6
        self.row.admin_and_media[:] = (1, 1)
        self.read = lambda i: self.row

    @staticmethod
    def route(gateway="192.168.7.1"):
        import ipaddress
        hop = ipaddress.ip_address(gateway)
        route = w._Route(index=5, luid=44, valid=1800)
        route.destination[0] = route.gateway[0] = 2 if hop.version == 4 else 23
        pos = 4 if hop.version == 4 else 8
        route.gateway[pos:pos + len(hop.packed)] = hop.packed
        return route

    def test_dual_stack_stable_across_reordering_and_lifetime_but_not_handoff(self):
        v4, v6 = self.route(), self.route("fe80::1")
        value = w._network_token([v4, v6], self.read)
        self.assertIsInstance(value, bytes)
        self.assertEqual(len(value), 16)
        v4.age, v6.valid = 113, 625
        self.assertEqual(value, w._network_token([v6, v4, v6], self.read))
        self.assertNotEqual(value, w._network_token([v6, self.route("192.168.7.2")], self.read))
        # IPv6 withdrawn, announced again, or with another router: the same network while IPv4 stays.
        for routes in ([v4], [v4, v6], [v4, self.route("fe80::2")]):
            self.assertEqual(value, w._network_token(routes, self.read))
        only6 = w._network_token([v6], self.read)
        self.assertNotIn(only6, (None, value))
        self.assertNotEqual(only6, w._network_token([self.route("fe80::2")], self.read))
        self.row.network_guid[0] += 1
        self.assertNotEqual(value, w._network_token([v6, v4], self.read))

    def test_ethernet_wifi_usb_wwan_and_recognized_hyperv_only(self):
        for kind in (6, 71, 160, 243, 244):
            self.row.media_properties[1] = kind
            for address in ("192.168.5.1", "fe80::abcd"):
                self.assertTrue(w._network_token([self.route(address)], self.read))
        self.row.media_properties[5] = 3
        self.assertTrue(w._network_token([self.route("::")], self.read))
        self.row.media_properties[1], self.row.flags = 6, 4
        self.assertIsNone(w._network_token([self.route()], self.read))
        name, description = "vEthernet (External)", "Hyper-V Virtual Ethernet Adapter #2"
        self.row.alias[:len(name)] = list(map(ord, name))
        self.assertIsNone(w._network_token([self.route()], self.read))
        self.row.description[:len(description)] = list(map(ord, description))
        self.assertTrue(w._network_token([self.route()], self.read))
        self.row.media_properties[2] = 1
        self.assertIsNone(w._network_token([self.route()], self.read))

    def test_no_tunnel_loopback_or_stale_default_can_authorize(self):
        for key, value in (("loopback", 1), ("prefix", 1), ("luid", 43), ("valid", 0), ("index", 8)):
            route = self.route()
            setattr(route, key, value)
            self.assertIsNone(w._network_token([route], self.read))
        for hop in ("127.0.0.1", "::1", "0.0.0.0", "::", "224.0.0.1", "ff02::1"):
            self.assertIsNone(w._network_token([self.route(hop)], self.read))
        for kind in (24, 131, 53, 23):
            self.row.media_properties[1] = kind
            self.assertIsNone(w._network_token([self.route()], self.read))
        self.row.media_properties[1] = 6
        for flags in (0, 3, 9, 17, 33, 65, 129):
            self.row.flags = flags
            self.assertIsNone(w._network_token([self.route()], self.read))
        self.row.flags, self.row.oper_status = 1, 2
        self.assertIsNone(w._network_token([self.route()], self.read))
        self.row.oper_status, self.row.admin_and_media[1] = 1, 2
        self.assertIsNone(w._network_token([self.route()], self.read))

    def test_native_table_is_freed_even_when_interface_query_fails(self):
        import wifi_observation as wifi
        self.assertEqual((C.sizeof(w._Route), w._Table.rows.offset, w._Route.gateway.offset), (104, 8, 44))
        table = w._Table(count=1)
        table.rows[0] = self.route()

        def populate(family, output):
            self.assertEqual(family, 0)
            C.cast(output, C.POINTER(C.POINTER(w._Table)))[0] = C.pointer(table)
            return 0

        with patch.object(w, "_dll") as dll, patch.object(wifi, "_entry_reader") as reader:
            api = dll.return_value
            api.GetIpForwardTable2.side_effect = populate
            reader.return_value.return_value = 1
            self.assertIsNone(w.network_token())
            api.FreeMibTable.assert_called_once()
            api.GetIpForwardTable2.side_effect = OSError("unavailable")
            self.assertIsNone(w.network_token())
            api.FreeMibTable.assert_called_once()
