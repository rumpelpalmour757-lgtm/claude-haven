#!/usr/bin/env python3
"""Round-3 historical reproduction, group E: reviewer lead ".restore-<id>
directories are left behind" (Windows update rollback).

When an update fails after the installer ran, the Windows update helper
(desktop/windows/UpdateInstaller.cs) copies the previous program into
"<install>.restore-<confirmation>" and moves it back into place; the final
"attach" step (packaging/windows/installation-files.ps1) deletes that folder.
If any step between creating it and a finished attach fails, the helper
reports the receipt and the program backup but neither removes nor names
the .restore- folder, and nothing else in the repository cleans it later.

This cannot run here: it needs Windows, PowerShell and .NET. The checks
below read the two source files, so they confirm the code path only. The
fixed behaviour asserted: a failed rollback removes the .restore- folder or
tells the user where it is, or a later run cleans such folders.

Run: python3 -I tests/r3-hist-e/test_r3_hist_e_restore_leftover.py <repository root>
"""
import os
import re
import sys
import unittest

ROOT = os.path.abspath(sys.argv.pop(1)) if len(sys.argv) > 1 and os.path.isdir(sys.argv[1]) else None


def read(rel):
    with open(os.path.join(ROOT, rel), encoding="utf-8") as f:
        return f.read()


@unittest.skipUnless(ROOT, "pass the repository root")
class RestoreLeftover(unittest.TestCase):
    def setUp(self):
        self.cs = read("desktop/windows/UpdateInstaller.cs")
        self.ps = read("packaging/windows/installation-files.ps1")
        start = self.cs.index('var restored = plan.Target + ".restore-"')
        handler = self.cs.index("catch (Exception recovery)", start)
        end = self.cs.index('Result(false, "更新未完成：" + detail);', handler)
        self.rollback = self.cs[start:handler]
        self.failure = self.cs[handler:end]

    def test_control_finished_attach_deletes_the_restore_folder(self):
        attach = self.ps[self.ps.index("$Operation -eq 'attach'"):self.ps.index("$Operation -in @('verify-rollback'")]
        print("attach deletes its source folder when empty:", "[IO.Directory]::Delete($Source)" in attach)
        self.assertIn("[IO.Directory]::Delete($Source)", attach)
        self.assertIn('PreserveFiles("attach", restored, plan.Target, receipt)', self.rollback)

    def test_failed_rollback_does_not_leave_an_unnamed_restore_folder(self):
        steps = re.findall(r'PreserveFiles\("(\w+)"', self.rollback)
        cleans_inline = re.search(r"(CleanupDirectory|Directory\.Delete)\(\s*restored", self.rollback) is not None
        reports = "restored" in self.failure or ".restore-" in self.failure
        later = []
        for base in ("desktop", "packaging", "internal", "cmd"):
            for dirpath, _, files in os.walk(os.path.join(ROOT, base)):
                for name in files:
                    if name.endswith((".cs", ".ps1", ".go", ".nsi", ".nsh")) and not name.endswith("_test.go"):
                        rel = os.path.relpath(os.path.join(dirpath, name), ROOT)
                        with open(os.path.join(ROOT, rel), encoding="utf-8", errors="replace") as f:
                            if ".restore-" in f.read() and rel != "desktop/windows/UpdateInstaller.cs":
                                later.append(rel)
        print("rollback steps after creating the folder:", ["create", "copy"] + steps)
        print("failure path removes the folder:", cleans_inline, "| names it to the user:", reports, "| other code that cleans .restore- folders:", later)
        if not (cleans_inline or reports or later):
            self.fail("REPRODUCED .restore-: a rollback that fails after creating <install>.restore-<id> leaves it, "
                      "unnamed in the message and never cleaned later")


if __name__ == "__main__":
    unittest.main(verbosity=2)
