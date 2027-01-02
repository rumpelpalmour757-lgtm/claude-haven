"""The elevated scripts carry copies of the same helpers on purpose: a shared file loaded
with administrator rights would be one more file to tamper with. Keep the copies equal."""
from collections import defaultdict
from pathlib import Path
import re
import unittest


ROOT = Path(__file__).resolve().parent
# These already differ between scripts. Remove a name once its copies agree again.
DIFFERENT = {
    "Assert-Elevated", "Assert-SafeElevatedScriptPath", "Assert-UnlinkedLocalDirectory",
    "Get-GuardPrerequisites", "Get-PolicySet", "Normalize-Protocol", "Normalize-RemoteAddress",
    "Test-ActiveTunnelRoutePresent", "Test-NonPublicIpHost", "Test-OwnedRule", "Test-RulesMatch",
    "Write-GuardLog",
}


class SharedHelperTests(unittest.TestCase):
    def test_copies_of_one_helper_do_not_drift_apart(self):
        copies = defaultdict(dict)
        for script in sorted(ROOT.glob("*.ps1")):
            text = script.read_text(encoding="utf-8-sig")
            for body in re.findall(r"^function [\w-]+.*?^\}", text, re.MULTILINE | re.DOTALL):
                copies[body.split()[1]][script.name] = body
        shared = {name: found for name, found in copies.items() if len(found) > 1}
        self.assertGreater(len(shared), len(DIFFERENT))
        drifted = {name for name, found in shared.items() if len(set(found.values())) > 1}
        self.assertEqual({name: sorted(shared[name]) for name in drifted - DIFFERENT}, {},
                         "Change every copy of this helper, not just one.")
        self.assertEqual(DIFFERENT - drifted, set(), "These copies agree now. Take them off the list.")


if __name__ == "__main__":
    unittest.main()
