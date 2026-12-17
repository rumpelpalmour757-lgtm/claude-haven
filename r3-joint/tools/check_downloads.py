"""Check desktop download retention in an audited, local Haven source tree. No dependencies."""
import hashlib
import importlib.util
import json
from pathlib import Path
import sys
import tempfile
import uuid
from unittest.mock import patch

sys.dont_write_bytecode = True
src = Path(sys.argv[1]) / 'internal/cage/desktop-downloads.py'
spec = importlib.util.spec_from_file_location("retention_subject", src)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
print("desktop-downloads.py sha256", hashlib.sha256(src.read_bytes()).hexdigest())

def trial(case):
    with tempfile.TemporaryDirectory(prefix="offline-retention-") as t:
        home = Path(t)
        stage, dest = home / 'stage', home / 'work'
        stage.mkdir()
        dest.mkdir()
        key = str(uuid.UUID(int=1))
        folder = stage / key
        folder.mkdir()
        source = folder / 'fixture.txt'
        payload = b'Fictional complete download, export still pending'
        source.write_bytes(payload)
        item = dict(id=key, name=source.name, sourceName=source.name, state='failed',
                    complete=True, retryable=True, target='desktop')
        manifest = stage / 'state.json'
        if case == 'truncated':
            manifest.write_text('[{"id":')
        elif case == 'oversize':
            manifest.write_text(json.dumps([item]) + ' ' * (1024*1024))
        elif case != 'missing':
            manifest.write_text(json.dumps([item]))
        manager = module.Downloads(stage, str(dest), None, home_dir=home, watch_user_downloads=False)
        try:
            retry_before = bool(manager.records.get(key, {}).get('retryable'))
            if case in ('history-51', 'history-51-write-failure'):
                assert retry_before, 'the control failed to recognize the retryable source'
                for i in range(2, 52):
                    other = str(uuid.UUID(int=i))
                    manager.records[other] = dict(item, id=other, state='saved', retryable=False)
                with manager.lock:
                    if case == 'history-51-write-failure':
                        with patch.object(Path, 'replace', side_effect=OSError('simulated storage failure')):
                            try:
                                manager.persist()
                            except OSError:
                                pass
                    else:
                        manager.persist()
            preserved = source.is_file() and source.read_bytes() == payload
            print(f"{case:25s} retained={preserved} retryable_before={retry_before} listed_after={key in manager.records}")
            return preserved
        finally:
            manager.close()

outcomes = [trial(name) for name in ('valid','truncated','missing','oversize','history-51','history-51-write-failure')]
print(f"source preservation {sum(outcomes)}/{len(outcomes)}")
sys.exit(0 if all(outcomes) else 1)
