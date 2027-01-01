"""Offline counterexamples for tools/ci/routing_live.py at 7f8b69e.

Run in a full checkout with python -B -m unittest -v test_repro_routing.
All client logs, sockets and times are synthetic. No client process runs.
"""
import random
import unittest
from unittest.mock import Mock, patch

from test_routing_properties import FULL_REPO, SEED, line, load_ci, replay


@unittest.skipUnless(FULL_REPO, "Release archives exclude tools/ci/routing_live.py")
class ProbeCounterexamples(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.ci = load_ci()

    def test_first_wrong_verdict_in_log_cannot_be_hidden_by_a_later_success(self):
        # 4cfc69f: both verdicts arrive in one poll, in reverse send order.
        ports = [22001, 22002]
        log = line(ports[1], "DIRECT") + line(ports[0], "PROXY")
        failures, count = replay(self.ci, [(0, ""), (1, ""), (1.1, log)], ports)
        self.assertEqual(count, 2)
        self.assertTrue(failures, "DIRECT arrived first, before PROXY")

    def test_visible_wrong_verdict_does_not_start_another_probe(self):
        # 4cfc69f: the first available verdict is already in this read.
        ports = [22001, 22002]
        failures, count = replay(self.ci, [(0, ""), (1, line(ports[0], "DIRECT"))], ports)
        self.assertTrue(failures)
        self.assertEqual(count, 1)

    def test_bind_race_closes_the_unreturned_socket(self):
        # 6270d1b: the test bind has succeeded but the actual bind fails.
        sock = Mock()
        sock.bind.side_effect = OSError("port busy")
        with patch.object(self.ci, "free_ports", return_value=[22001]), \
                patch.object(self.ci.socket, "socket", return_value=sock):
            with self.assertRaises(OSError):
                self.ci.send("tcp", 21000, "fixture.test")
        sock.close.assert_called_once_with()

    def test_generated_log_order(self):
        rng = random.Random(SEED)
        hidden = []
        for trial in range(48):
            ports = rng.sample(range(22000, 30000), 2)
            time = 1 + rng.randint(1, 999) / 1000
            first = rng.choice(("DIRECT", "REJECT"))
            log = line(ports[1], first) + line(ports[0], "PROXY")
            problems, _ = replay(self.ci, [(0, ""), (1, ""), (time, log)], ports)
            if not problems:
                hidden.append((trial, time, ports, first))
        self.assertEqual(len(hidden), 0, f"seed={SEED}, hidden={len(hidden)}, first witness={hidden[:1]}")


if __name__ == "__main__":
    unittest.main()
