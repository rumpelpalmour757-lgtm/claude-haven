"""The benchmark must keep running, and must not accept wrong answers as fast ones."""
import contextlib
import copy
import importlib.util
import io
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parent / "tools" / "ci" / "benchmark.py"


@unittest.skipUnless(SCRIPT.is_file(), "tools/ is not part of the release archive")
class BenchmarkTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        spec = importlib.util.spec_from_file_location("kit_benchmark", SCRIPT)
        cls.bench = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.bench)

    def test_every_python_case_gives_checked_results(self):
        names = [case.name for case in self.bench.PYTHON_CASES]
        with tempfile.TemporaryDirectory() as folder:
            saved = Path(folder) / "result.json"
            done = subprocess.run([sys.executable, "-B", str(SCRIPT), "--smoke", "--save", str(saved), "--only", *names],
                                  capture_output=True, text=True, encoding="utf-8")
            self.assertEqual(done.returncode, 0, done.stderr)
            data = json.loads(saved.read_text(encoding="utf-8"))
        self.assertEqual(list(data["cases"]), names)
        for name, row in data["cases"].items():
            with self.subTest(case=name):
                self.assertGreater(min(row["throughput"], row["p50"], row["p99"], row["peakMiB"]), 0)
        self.assertGreater(min(data["code"]["total"]), 0)
        self.assertFalse([name for name in data["code"]["files"] if "test_" in name or "tools/ci" in name])

        # The same file on both sides, then one changed answer, then another machine.
        self.assertNotIn("变了", self.bench.compare(data, data))
        other = copy.deepcopy(data)
        other["cases"]["report"]["digest"] = "different"
        self.assertEqual(self.bench.compare(data, other).count("变了"), 1)
        other["machine"] = "another"
        with self.assertRaises(SystemExit):
            self.bench.compare(data, other)

    def test_wrong_answers_and_accepted_bad_input_are_refused(self):
        bench = self.bench
        for call in (lambda: bench.same(1, 2, "x"), lambda: bench.refuses(lambda: 0, "bad input"),
                     lambda: bench.refuses(lambda: True, "bad input"), lambda: bench.swap("a a", "a", "b")):
            with self.assertRaises(bench.Wrong), contextlib.redirect_stdout(io.StringIO()):
                call()
        bench.refuses(lambda: 2, "a failing command")
        bench.refuses(lambda: int("x"), "an exception")

    def test_p99_is_a_measured_value_near_the_top(self):
        self.assertEqual(self.bench.percentile(range(1, 101), 99), 99)
        self.assertEqual(self.bench.percentile([5], 99), 5)

    def test_comments_strings_and_docstrings_are_not_counted_as_code(self):
        with tempfile.TemporaryDirectory() as folder:
            for name, text, want in (
                ("a.py", '"""Doc.\n\nMore."""\n# note\n\ndef f(a):\n    """Doc."""\n    return a if a and 1 else "#"\n', (2, 1, 2)),
                ("a.ps1", "<# if\n #>\n# if\nfunction A {\n  if ($a -and $b) { 'if # x' } # if\n}\n", (3, 1, 2)),
                ("a.js", "/* if\n*/\n// if\nconst f = (a) => a && 'if // x'; // if\n", (1, 1, 1)),
            ):
                path = Path(folder) / name
                path.write_text(text, encoding="utf-8")
                lines, _, functions, branches = self.bench.size_of(path)
                with self.subTest(file=name):
                    self.assertEqual((lines, functions, branches), want)


if __name__ == "__main__":
    unittest.main()
