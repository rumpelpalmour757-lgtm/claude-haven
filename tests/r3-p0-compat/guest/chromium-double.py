#!/usr/bin/python3
"""Test double for the browser a Desktop's link opener starts (R3 P0 harness
only). Records where the link landed: the URL's test path, the cgroup (which
Desktop unit), whether it has a display and runtime folder, and its HOME.
Writes into its HOME, which is the Desktop's own private home."""
import json
import os
import sys
import time
from pathlib import Path

url = next((a for a in sys.argv[1:] if a.startswith(('http://', 'https://'))), '')
cg = ''
for line in Path('/proc/self/cgroup').read_text().splitlines():
    parts = line.split(':', 2)
    if len(parts) == 3 and parts[0] == '0':
        cg = parts[2]
record = {
    'url_path': url.split('example.invalid', 1)[-1] if 'example.invalid' in url else '',
    'cgroup': cg,
    'display_set': bool(os.environ.get('DISPLAY')),
    'runtime_dir': os.environ.get('XDG_RUNTIME_DIR', ''),
    'home': os.environ.get('HOME', ''),
    'has_user_data_dir': any(a.startswith('--user-data-dir=') for a in sys.argv[1:]),
    'at': time.time(),
}
out = Path.home() / ('r3p0-browser-%d.json' % int(time.time() * 1000))
out.write_text(json.dumps(record, sort_keys=True))
