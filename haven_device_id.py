"""Opt-in reset of two local Claude Code fields. No Desktop, session or OS identifiers."""
from dataclasses import dataclass, field
from decimal import Decimal, InvalidOperation
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import stat
import tempfile

import config_snapshot as snapshot
import haven_core as core

_SPACE = re.compile(r'\s*')
_KEYS = ('userID', 'machineID')
_AUTO = re.compile(r'\.claude\.json\.backup\.[0-9]+')
_LIMIT = 16 * 1024 * 1024
_ERRORS = (InvalidOperation, OSError, ValueError, OverflowError, RecursionError, snapshot.SnapshotError)


def _digest(data):
    return hashlib.sha256(data).hexdigest()


def _read(path):
    snapshot.check_ancestors(path.parent)
    info = snapshot.checked_stat(path)
    if info.st_size > _LIMIT:
        raise ValueError
    data = snapshot.read_checked_file(path, info, _LIMIT)
    if data is None or len(data) != info.st_size:
        raise ValueError
    return data


def _targets(config, account):
    """Only the current account file and Claude Code's own timestamped copies."""
    snapshot.check_ancestors(config)
    snapshot.check_ancestors(account.parent)
    snapshot.check_ancestors(snapshot.local_path(snapshot.default_backup_root()), allow_missing=True)
    backups = config / 'backups'
    paths = []
    if os.path.lexists(backups):
        snapshot.check_ancestors(backups)
        paths = sorted(p for p in backups.iterdir() if _AUTO.fullmatch(p.name))
    paths.append(account)  # Replace the active file last.
    total = 0
    for path in paths:
        info = snapshot.checked_stat(path)
        total += info.st_size
        if not stat.S_ISREG(info.st_mode) or info.st_size > _LIMIT or total > 4 * _LIMIT:
            raise ValueError
    return tuple(paths)


def available(config, account):
    """Keep paths inside Python. No config or identifier is sent to the web view."""
    if core.WINDOWS or core.MAC:
        try:
            return _targets(config, account)
        except _ERRORS:
            pass
    return ()


def _invalid(_value):
    raise ValueError


def _unique(pairs):
    result = dict(pairs)
    if len(result) != len(pairs):
        raise ValueError
    return result


def _updated(raw, ids):
    """Replace top-level string values only. Preserve unrelated bytes, nested keys and numeric precision."""
    encoding = 'utf-8-sig' if raw.startswith(b'\xef\xbb\xbf') else 'utf-8'
    text = raw.decode(encoding)
    decoder = json.JSONDecoder(object_pairs_hook=_unique, parse_constant=_invalid, parse_float=Decimal)
    data = decoder.decode(text)
    if not isinstance(data, dict) or not data.keys() & ids.keys():
        raise ValueError
    if any(not isinstance(data[k], str) for k in ids if k in data):
        raise ValueError
    # JSON is already validated. Skip whole nested values instead of matching field names inside them.
    changes = []
    pos = text.index('{') + 1
    for key in data:
        start = text.index('"', pos)
        _, end = decoder.raw_decode(text, start)
        start = text.index(':', end) + 1
        start = _SPACE.match(text, start).end()
        _, pos = decoder.raw_decode(text, start)
        if key in ids:
            changes.append((start, pos, json.dumps(ids[key])))
    missing = [f'"{k}": "{v}"' for k, v in ids.items() if k not in data]
    if missing:
        changes.append((pos, pos, ', ' + ', '.join(missing)))
    for start, end, value in reversed(changes):
        text = text[:start] + value + text[end:]
    if decoder.decode(text) != {**data, **ids}:
        raise ValueError
    return text.encode(encoding)


def _replace(path, before, after):
    """Stage privately on the same volume. Never overwrite a file that has changed since validation."""
    snapshot.check_ancestors(path.parent)
    handle, name = tempfile.mkstemp(dir=path.parent, prefix='.haven-id-')
    try:
        with os.fdopen(handle, 'wb') as stream:
            snapshot.restrict_private_permissions(Path(name))
            stream.write(after)
            stream.flush()
            os.fsync(stream.fileno())
        if _read(Path(name)) != after or _read(path) != before:
            raise ValueError
        os.replace(name, path)
    finally:
        Path(name).unlink(missing_ok=True)


@dataclass
class Reset:
    config: Path
    account: Path
    paths: tuple[Path, ...]
    _expected: dict = field(default_factory=dict, init=False, repr=False)

    def still_current(self):
        """The official logout may have rewritten the file. Never overwrite its newer data."""
        try:
            current = available(self.config, self.account)
            if not current or not self._expected:
                return False
            for path in current:
                data = json.loads(_read(path).decode('utf-8-sig'), object_pairs_hook=_unique, parse_constant=_invalid)
                if not isinstance(data, dict) or any(data.get(k) != v for k, v in self._expected.items()):
                    return False
            return True
        except _ERRORS:
            return False

    def verify(self, folder, manifest):
        """Check both the source and the sealed copy using #52's in-memory backup manifest."""
        if not self.paths or self.paths != available(self.config, self.account):
            raise ValueError
        for path in self.paths:
            if path.is_relative_to(self.config):
                name = path.relative_to(self.config).as_posix()
                record = manifest['roots']['claude']['files'].get(name)
                saved = folder / 'claude' / name
            else:
                record = manifest['beside'].get('claude.json')
                saved = folder / 'claude.json'
            raw = _read(path)
            if not record or record[2] != _digest(raw) or _read(saved) != raw:
                raise ValueError
            yield path, raw

    def apply(self, folder, manifest):
        written = []
        try:
            ids = {key: secrets.token_hex(32) for key in _KEYS}
            batch = [(p, raw, _updated(raw, ids)) for p, raw in self.verify(folder, manifest)]
            for path, before, after in batch:
                _replace(path, before, after)
                written.append((path, before, after))
            if self.paths != available(self.config, self.account) or any(_read(path) != after for path, _, after in written):
                raise ValueError
        except _ERRORS:
            restored = True
            for path, before, after in reversed(written):
                try:
                    _replace(path, after, before)
                    if _read(path) != before:
                        restored = False
                except _ERRORS:
                    restored = False
            if not restored:
                return '写入中断，部分配置未能恢复。先不要启动 Claude，请核对这次完整备份。', False
            return ('写入中断，已恢复本次改过的配置。' if written else
                    '配置或备份无法核对，没有重置。请退出 Claude 后重新检查。'), False
        self._expected = ids
        return f'已重置 Claude Code 本地设备 ID，核对了 {len(written)} 份配置。撤回清理不会恢复旧 ID。', True
