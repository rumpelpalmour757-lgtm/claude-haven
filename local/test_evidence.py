"""Offline pairing and Windows redirected-output regressions. No OS account queries."""
import importlib.util
from pathlib import Path
import subprocess
import sys
import unittest


SCRIPT = Path(__file__).resolve().parent / "native-check" / "evidence.py"


def load_tool():
    spec = importlib.util.spec_from_file_location("evidence", SCRIPT)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class PairingTests(unittest.TestCase):
    def setUp(self):
        self.current = load_tool()
        self.previous = load_tool()
        # Both revision 2 and the first revision 3 build used this exact format.
        self.previous.VERSION = b"haven-evidence/0.5.0/boot-pair-v2"

    def check_pair(self, main, work, compatible):
        nonce, boot = b"N" * 16, b"B" * 16
        owner, worker = b"M" * 8, b"W" * 8
        a, b = main.boot_key(nonce, boot), work.boot_key(nonce, boot)
        same_number = main.mac(a, b"batch", b"")[:5] == work.mac(b, b"batch", b"")[:5]
        with self.subTest(check="batch number"):
            self.assertEqual(same_number, compatible)
        previous = None
        for phase in range(3):
            with self.subTest(phase=phase):
                challenge = bytes([phase]) * 4
                text = work.receipt(b, worker, phase, challenge, "1" * 8)
                self.assertEqual(len(text), 34)
                if compatible:
                    previous = main.verify(text, a, owner, previous, phase, challenge)
                    self.assertEqual(previous, worker)
                else:
                    with self.assertRaises(main.Stop) as rejected:
                        main.verify(text, a, owner, previous, phase, challenge)
                    if main is self.current:
                        self.assertIn("版本", str(rejected.exception))

    def test_current_pair(self):
        self.check_pair(self.current, load_tool(), True)

    def test_legacy_work_with_current_main(self):
        self.check_pair(self.current, self.previous, False)

    def test_current_work_with_legacy_main(self):
        self.check_pair(self.previous, self.current, False)


class RedirectedOutputTests(unittest.TestCase):
    def run_redirected(self, flag):
        # -I ignores PYTHONIOENCODING. Simulate a CP950 pipe inside the child.
        setup = ("import sys, runpy; sys.stdout.reconfigure(encoding='cp950', errors='strict'); "
                 "sys.argv = sys.argv[1:]; runpy.run_path(sys.argv[0], run_name='__main__')")
        return subprocess.run([sys.executable, "-I", "-B", "-c", setup, str(SCRIPT), flag],
                              stdin=subprocess.DEVNULL, capture_output=True, timeout=10)

    def test_cp950_self_test(self):
        result = self.run_redirected("--self-test")
        self.assertEqual(result.returncode, 0, result.stderr)
        message = result.stdout.decode("utf-8")
        self.assertIn("32 个拒绝样例", message)
        self.assertIn("配对格式 P3", message)

    def test_redirected_pairing_still_refused(self):
        for flag in ("--main", "--work"):
            with self.subTest(flag=flag):
                result = self.run_redirected(flag)
                self.assertEqual(result.returncode, 2, result.stderr)
                self.assertIn("请勿重定向记录", result.stdout.decode("utf-8"))

    def test_cp950_lab_echo_redirected_refused_without_encoding_crash(self):
        lab_echo = Path(__file__).resolve().parent / "lab_echo.py"
        setup = ("import sys, runpy; sys.stdout.reconfigure(encoding='cp950', errors='strict'); "
                 "sys.argv = sys.argv[1:]; runpy.run_path(sys.argv[0], run_name='__main__')")
        result = subprocess.run([sys.executable, "-I", "-B", "-c", setup, str(lab_echo)],
                                stdin=subprocess.DEVNULL, capture_output=True, timeout=10)
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertIn("本机交互终端", result.stdout.decode("utf-8"))


if __name__ == "__main__":
    unittest.main()
