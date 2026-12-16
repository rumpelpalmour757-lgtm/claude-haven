"""Round-3 historical reproductions (group C) for the guest account helpers.

Each test asserts the behaviour the historical review expected; a failure
means the finding still reproduces. Only fictitious identities in temporary
directories are used; no network is touched.
"""
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
ACCOUNT = ROOT / "internal/cage/claude-account.py"
IDENTITY = ROOT / "internal/cage/desktop-identity.py"
DRAFT = "c" * 24
OWNER = "owner@example.invalid"
INTRUDER = "intruder@example.invalid"
ORG = "test-org"


def subject(email, org=ORG):
    return hashlib.sha256(f"{email}\n{org}".encode()).hexdigest()


class GuestHome(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory(prefix="r3hc-home-")
        self.addCleanup(tmp.cleanup)
        scratch = tempfile.TemporaryDirectory(prefix="r3hc-tmp-")
        self.addCleanup(scratch.cleanup)
        self.home = Path(tmp.name).resolve()
        self.calls = self.home / "probe-calls"
        fake = self.home / ".local/bin/claude"
        fake.parent.mkdir(parents=True)
        # Stand-in for the official CLI: records each call and reports a
        # fictitious foreign subscription for `auth status`.
        fake.write_text("""#!/bin/sh
echo "$*" >> "$TEST_CALLS"
if [ "$1" = auth ] && [ "$2" = status ]; then
  printf '{"configDirectory":"%s","authMethod":"claude.ai","apiProvider":"firstParty","loggedIn":true,"email":"%s","orgId":"test-org","subscriptionType":"pro"}' "${CLAUDE_CONFIG_DIR:-$HOME/.claude}" "$TEST_EMAIL"
  exit 0
fi
exit 0
""")
        fake.chmod(0o700)
        self.env = {"HOME": str(self.home), "PATH": os.defpath, "TMPDIR": str(Path(scratch.name).resolve()),
                    "TEST_CALLS": str(self.calls), "TEST_EMAIL": INTRUDER,
                    "ACCOUNT_SUBJECT": subject(OWNER), "PYTHONDONTWRITEBYTECODE": "1"}

    def helper(self, *args):
        return subprocess.run([sys.executable, "-I", str(ACCOUNT), *args], env=self.env, cwd=self.home,
                              capture_output=True, text=True, timeout=60)

    def probe_calls(self):
        return self.calls.read_text().splitlines() if self.calls.exists() else []


class L12DiscardedDraft(GuestHome):
    def test_r3_hist_L12_discarded_foreign_draft_keeps_no_credentials(self):
        accounts = self.home / ".local/share/workbench/claude-accounts"
        base = accounts / DRAFT
        config = base / "config"
        config.mkdir(parents=True)
        # A login draft that a foreign identity completed: fictitious fixtures.
        (config / ".credentials.json").write_text(json.dumps({"claudeAiOauth": {"accessToken": "fixture-not-a-token"}}))
        (config / ".claude.json").write_text(json.dumps({"oauthAccount": {"emailAddress": INTRUDER}}))
        # The Go side runs exactly this for a discarded draft (discardUnusedClaudeProfile).
        result = self.helper("discard-login", DRAFT)
        archive = accounts.with_name("claude-accounts-removed") / DRAFT
        leftovers = []
        for where in (base, archive):
            if where.exists():
                for path in where.rglob("*"):
                    if path.is_file() and (path.name == ".credentials.json" or b"oauthAccount" in path.read_bytes()):
                        leftovers.append(str(path.relative_to(self.home)))
        print(f"\n[L-12] exit={result.returncode} stdout={result.stdout.strip()} draft_exists={base.exists()} "
              f"archived={archive.exists()} credential_files_left={sorted(leftovers)}")
        self.assertEqual(result.returncode, 0, "setup: discard-login did not run")
        self.assertEqual(leftovers, [], "REPRODUCED L-12: discarded draft still holds the foreign login's credentials")


class L14ShareDefault(GuestHome):
    def test_r3_hist_L14_share_default_probes_identity(self):
        result = self.helper("share", "default")
        calls = self.probe_calls()
        print(f"\n[L-14] share default: exit={result.returncode} cli_calls={calls}")
        self.assertTrue(calls, "REPRODUCED L-14: `share default` never asks the CLI who is signed in")
        self.assertNotEqual(result.returncode, 0, "REPRODUCED L-14: `share default` succeeds for a foreign login")

    def test_r3_hist_L14_control_share_managed_probes_identity(self):
        config = self.home / ".local/share/workbench/claude-accounts" / DRAFT / "config"
        result = self.helper("share", DRAFT, str(config))
        calls = self.probe_calls()
        print(f"\n[L-14 control] share managed: exit={result.returncode} cli_calls={calls}")
        self.assertTrue(calls)
        self.assertEqual(result.returncode, 1)


def load_identity():
    spec = importlib.util.spec_from_file_location("desktop_identity_r3", IDENTITY)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def block(email, account, org, extra=()):
    lines = ['[MAIN_LOG] 2026-12-16 10:00:00 [debug] [DATAPROVIDER] Setting "current-account" to: {',
             "  isLoggedOut: false,", f"  accountUuid: '{account}',", f"  organizationUuid: '{org}',",
             *extra, f"  emailAddress: '{email}',", "}"]
    return "".join(line + "\n" for line in lines).encode()


class L13DesktopIdentity(unittest.TestCase):
    def setUp(self):
        self.collect = load_identity().collect

    def run_collect(self, data):
        published = []
        self.collect(io.BytesIO(data), published.append)
        return published

    def test_r3_hist_L13_unreadable_signed_in_identity_is_not_published_as_unknown(self):
        published = self.run_collect(block(INTRUDER, "not-a-uuid", "not-a-uuid"))
        print(f"\n[L-13] signed-in block with unreadable ids -> published={published}")
        self.assertEqual(len(published), 1, "setup: the block was not recognised")
        # None is what the controller also gets when nothing is known; it then
        # treats the running Desktop as fine (reconcileDesktops skips it).
        self.assertIsNotNone(published[-1], "REPRODUCED L-13: a signed-in Desktop with an unreadable identity is published as 'no identity'")

    def test_r3_hist_L13_unreadable_block_does_not_keep_previous_identity(self):
        owner = block(OWNER, "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222")
        long_line = "  avatarSettings: '" + "x" * 5000 + "',"
        foreign = block(INTRUDER, "33333333-3333-4333-8333-333333333333", "44444444-4444-4444-8444-444444444444", (long_line,))
        published = self.run_collect(owner + foreign)
        last = published[-1] if published else None
        print(f"\n[L-13 stale] published emails={[p and p.get('email') for p in published]} last={last and last.get('email')}")
        self.assertTrue(published and published[0] and published[0]["email"] == OWNER, "setup: owner block not published")
        self.assertNotEqual(last and last.get("email"), OWNER,
                            "REPRODUCED L-13: a later unreadable login block leaves the previous owner's identity in place")


if __name__ == "__main__":
    unittest.main()
