#!/usr/bin/env python3
"""Static interface probe for save-download.py. No product import, no real paths."""
import ast
import hashlib
import json
import sys
from pathlib import Path

subject = Path(sys.argv[1])
src = subject / 'internal/cage/save-download.py'
data = src.read_bytes()
tree = ast.parse(data.decode('utf-8'))
functions = [n.name for n in tree.body if isinstance(n, (ast.FunctionDef, ast.AsyncFunctionDef))]
constants = [n.value for n in ast.walk(tree) if isinstance(n, ast.Constant) and isinstance(n.value, str)]
result = {
    'subject': str(subject),
    'sha256': hashlib.sha256(data).hexdigest(),
    'python': sys.version.split()[0],
    'functions': functions,
    'has_open_staged_source': 'open_staged_source' in functions,
    'hard_coded_download_dirs': sorted({c for c in constants if '/Downloads' in c or '/home/' in c}),
    'profile_dir_enumeration_literals': sorted({c for c in constants if 'profile-' in c}),
}
print('R3PY ' + json.dumps(result, ensure_ascii=False, sort_keys=True))
sys.exit(0 if result['has_open_staged_source'] else 1)
