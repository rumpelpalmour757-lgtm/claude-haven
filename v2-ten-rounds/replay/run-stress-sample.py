#!/usr/bin/env python3
"""Run one recorded D1810-001 replay from the local replay map (no absolute host paths)."""
import csv
import shlex
import subprocess
import sys
from pathlib import Path

root = Path(sys.argv[1]) if len(sys.argv) > 1 else Path(__file__).resolve().parents[1]
stress = root / 'line-stress'
with (stress / 'results/replay-map.csv').open(encoding='utf-8') as f:
    row = next(csv.DictReader(f))
cmd = shlex.split(row['replay_command'])
# Replace the recorded absolute base with this workspace-relative path.
for i, arg in enumerate(cmd):
    if arg == '--base':
        cmd[i + 1] = str(stress)
print('case_id=' + row['scenario_id'] + ' seed=' + row['seed'])
result = subprocess.run(cmd, cwd=stress, capture_output=True, text=True)
print('exit=' + str(result.returncode))
print((result.stdout + result.stderr)[-3000:])
sys.exit(result.returncode)
