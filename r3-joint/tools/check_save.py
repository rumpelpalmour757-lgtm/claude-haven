"""Exercise only the local source selection helper. No publishing or subprocess."""
import hashlib
import importlib.util
import os
from pathlib import Path
import sys
import tempfile
import uuid
sys.dont_write_bytecode = True
src = Path(sys.argv[1]) / 'internal/cage/save-download.py'
print('save-download.py sha256', hashlib.sha256(src.read_bytes()).hexdigest())
spec = importlib.util.spec_from_file_location("save_check", src)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
failures = 0
for case in ['single-profile', 'duplicate-in-profiles', 'duplicate-in-root']:
    with tempfile.TemporaryDirectory(prefix="offline-source-") as t:
        directory = Path(t)
        key = str(uuid.UUID(int=2))
        a = directory / ('profile-' + 'a' * 24)
        b = directory / ('profile-' + 'b' * 24)
        a.mkdir()
        b.mkdir()
        (b/key).write_bytes(b'B')
        if case == 'duplicate-in-profiles':
            (a/key).write_bytes(b'A')
        elif case == 'duplicate-in-root':
            (directory/key).write_bytes(b'A')
        try:
            dir_fd, fd, info = module.open_staged_source(str(directory), key, os.getuid())
        except (ValueError, OSError):
            choice = 'refused'
        else:
            try:
                choice = os.read(fd,2).decode()
            finally:
                os.close(fd)
                os.close(dir_fd)
        ok = choice == ('B' if case == 'single-profile' else 'refused')
        failures += int(not ok)
        print(case, 'selected=' + choice, 'PASS' if ok else 'FAIL')
sys.exit(int(failures != 0))
