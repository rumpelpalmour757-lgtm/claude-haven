"""R3 #7, seed 20261217: what the guest launcher does with the hand-over.

In the replay the workbench still shows owner A as ready and hands new work
to A with A's identity as ACCOUNT_SUBJECT, while the profile's CLI login has
already changed to B. These cases run the real launcher (<wsl-user>-account.py)
against a fake official CLI and check whether the conversation is started.

Output names no account, path or identity: CI logs are public.
"""
import hashlib
import importlib.util
from pathlib import Path
import sys
import unittest

sys.dont_write_bytecode = True
_spec = importlib.util.spec_from_file_location("account_tests", Path(__file__).with_name("<wsl-user>-account.test.py"))
_tests = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(_tests)

MARK = "r3-conversation-started"
REFUSAL = "此项目未使用所选 Claude 订阅"


def identity_of(email):
    return hashlib.sha256((email + "\ntest-org").encode()).hexdigest()


class StaleLoginLaunchTests(unittest.TestCase):
    setUp = _tests.ClaudeAccountTests.setUp
    run_helper = _tests.ClaudeAccountTests.run_helper

    def launch(self, mode, account, signed_in, expected):
        env = {**self.env, "TEST_EMAIL": signed_in, "ACCOUNT_SUBJECT": expected}
        return self.run_helper(mode, account, MARK, env=env, check=False)

    def assert_started(self, result):
        self.assertEqual(result.returncode, 0, "the conversation did not start")
        self.assertIn(MARK, result.stdout)

    def assert_refused(self, result):
        self.assertNotEqual(result.returncode, 0, "the conversation started")
        self.assertNotIn(MARK, result.stdout, "the official CLI received the conversation")
        self.assertIn(REFUSAL, result.stderr)

    def test_control_expected_identity_starts(self):
        for mode in ("run", "native"):
            with self.subTest(mode=mode):
                self.assert_started(self.launch(mode, _tests.FIRST, self.email, self.subject))

    def test_hand_over_to_a_while_login_holds_b_is_refused(self):
        other = "intruder-b@example.test"
        self.assertNotEqual(identity_of(other), self.subject)
        for mode in ("run", "native"):
            with self.subTest(mode=mode):
                self.assert_refused(self.launch(mode, _tests.FIRST, other, self.subject))

    def test_hand_over_without_expected_identity_is_refused(self):
        # Reopening a conversation whose binding was never verified.
        for mode in ("run", "native"):
            with self.subTest(mode=mode):
                self.assert_refused(self.launch(mode, _tests.FIRST, self.email, ""))


if __name__ == "__main__":
    unittest.main()
