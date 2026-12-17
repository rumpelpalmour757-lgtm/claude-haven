#!/usr/bin/env python3
"""Create a unified patch containing only the added batch-A test files."""
import difflib
from pathlib import Path

BASE = Path('<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-joint/evidence/A')
names = ['tests/run_baseline.sh', 'tests/independent_a_tests.py', 'tests/run_all.sh', 'tests/summarize.py']
lines = []
for name in names:
    path = BASE / name
    text = path.read_text(encoding='utf-8').splitlines(keepends=True)
    lines.extend(difflib.unified_diff([], text, fromfile='/dev/null', tofile=name, lineterm=''))
(BASE / 'batch-A-tests.patch').write_text(''.join(lines), encoding='utf-8')
print(f'wrote {BASE / "batch-A-tests.patch"} with {len(lines)} diff lines')
