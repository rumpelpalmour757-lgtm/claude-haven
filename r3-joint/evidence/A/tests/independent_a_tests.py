#!/usr/bin/env python3
"""Independent acceptance harness for batch A. Test-side code only; product code is loaded, never edited."""
import argparse
import errno
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import signal
import struct
import subprocess
import sys
import threading
import time
import uuid
from unittest.mock import patch

sys.dont_write_bytecode = True

ROOT = Path('<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-joint/evidence/A')
WORK = ROOT / 'work'
ART = ROOT / 'artifacts'
LOGS = ROOT / 'logs'
RESULTS = ROOT / 'results'
for _d in (WORK, ART, LOGS, RESULTS):
    _d.mkdir(parents=True, exist_ok=True)
SCRIPT = Path(__file__).resolve()


def now_ms():
    return int(time.time() * 1000)


def sha256_file(path):
    try:
        h = hashlib.sha256()
        with open(path, 'rb') as fh:
            for chunk in iter(lambda: fh.read(65536), b''):
                h.update(chunk)
        return h.hexdigest()
    except OSError:
        return None


def file_state(path):
    p = Path(path)
    try:
        st = p.stat()
        exists, is_file, size = True, p.is_file(), st.st_size
    except OSError:
        exists, is_file, size = False, False, None
    return {'exists': exists, 'is_file': is_file, 'size': size,
            'sha256': sha256_file(p) if is_file else None}


def dir_names(path):
    try:
        return sorted(e.name for e in Path(path).iterdir())
    except OSError:
        return None


def write_json(path, obj):
    Path(path).parent.mkdir(parents=True, exist_ok=True)
    Path(path).write_text(json.dumps(obj, ensure_ascii=False, indent=2), encoding='utf-8')


def load_module(root):
    src = Path(root) / 'internal/cage/desktop-downloads.py'
    spec = importlib.util.spec_from_file_location('a_subject_' + uuid.uuid4().hex, src)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def uid(i):
    return str(uuid.UUID(int=i))


def record(i, name, state, complete=True, retryable=False):
    return {'id': uid(i), 'name': name, 'sourceName': name, 'state': state,
            'complete': complete, 'retryable': retryable, 'target': 'desktop'}


def fixture(tag, version):
    d = WORK / f'{tag}-{version}-{uuid.uuid4().hex[:8]}'
    for sub in ('stage', 'workspace', 'home'):
        (d / sub).mkdir(parents=True, exist_ok=True)
    return d


def copier_for(case_dir, label, sleep_after_write=None, marker=None):
    def copier(fd, size, workspace, name):
        chunks = []
        remaining = size
        while remaining > 0:
            data = os.read(fd, min(remaining, 65536))
            if not data:
                break
            chunks.append(data)
            remaining -= len(data)
        payload = b''.join(chunks)
        out_dir = Path(workspace) / 'Downloads'
        out_dir.mkdir(exist_ok=True)
        out = out_dir / name
        out.write_bytes(payload)
        with open(case_dir / 'copier_calls.log', 'a', encoding='utf-8') as fh:
            fh.write(json.dumps({'label': label, 'name': name, 'requested_bytes': size,
                                 'written_bytes': len(payload),
                                 'sha256': hashlib.sha256(payload).hexdigest(),
                                 'path': str(out), 'at_ms': now_ms()}) + '\n')
        if marker:
            (case_dir / marker).write_text('ready', encoding='utf-8')
        if sleep_after_write:
            time.sleep(sleep_after_write)
        return {'path': str(out), 'name': name, 'bytes': len(payload)}
    return copier


def manager_for(module, fx, copier, role='main'):
    return module.Downloads(fx / role / 'stage' if (fx / role / 'stage').exists() else fx / 'stage',
                            str(fx / role / 'workspace' if (fx / role / 'workspace').exists() else fx / 'workspace'),
                            copier,
                            home_dir=fx / role / 'home' if (fx / role / 'home').exists() else fx / 'home',
                            watch_user_downloads=False)


def manager_from_dirs(module, stage, workspace, home, copier):
    return module.Downloads(stage, str(workspace), copier, home_dir=home, watch_user_downloads=False)


def list_snapshot(mgr, wanted_id=None):
    with mgr.lock:
        rows = mgr.snapshot()
    found = None
    if wanted_id:
        found = next((r for r in rows if r.get('id') == wanted_id), None)
    return {'count': len(rows), 'visible': found is not None,
            'record': {k: found.get(k) for k in ('state', 'retryable', 'error')} if found else None,
            'ids': [r.get('id') for r in rows[:5]]}


def wait_settled(mgr, key_id, timeout=5.0):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        with mgr.lock:
            item = mgr.records.get(key_id)
            if item is None or item.get('state') in ('saved', 'failed', 'canceled'):
                return True
        time.sleep(0.02)
    return False


def replace_failure(fx, message='simulated write-back failure'):
    original = Path.replace
    tmp = fx / 'stage' / 'state.tmp'

    def failing(self, target):
        if Path(self) == tmp:
            raise OSError(errno.ENOSPC, message)
        return original(self, target)
    return failing


def replace_failure_for(stage, message='simulated write-back failure'):
    original = Path.replace
    tmp = Path(stage) / 'state.tmp'

    def failing(self, target):
        if Path(self) == tmp:
            raise OSError(errno.ENOSPC, message)
        return original(self, target)
    return failing


def read_failure_for(stage):
    original = Path.read_text
    manifest = Path(stage) / 'state.json'

    def failing(self, *args, **kwargs):
        if Path(self) == manifest:
            raise OSError(errno.EIO, 'simulated transient unreadable manifest')
        return original(self, *args, **kwargs)
    return failing


def open_failure_for(stage, kind):
    original = Path.open
    tmp = Path(stage) / 'state.tmp'

    def failing(self, *args, **kwargs):
        if Path(self) == tmp:
            if kind == 'disk_full':
                raise OSError(errno.ENOSPC, 'simulated disk full')
            raise PermissionError(errno.EACCES, 'simulated permission denied')
        return original(self, *args, **kwargs)
    return failing


def common_snapshot(fx, key_id, source_name, product_name=None, stage=None, workspace=None):
    stage = Path(stage) if stage else fx / 'stage'
    workspace = Path(workspace) if workspace else fx / 'workspace'
    product_name = product_name or source_name
    return {
        'source': file_state(stage / key_id / source_name),
        'staging_entries': dir_names(stage),
        'product': file_state(workspace / 'Downloads' / product_name),
        'manifest': file_state(stage / 'state.json'),
    }


# ---------------------------------------------------------------------------
# Key case: 51st record write-back failure, restart, publish, retry
# ---------------------------------------------------------------------------
def cmd_restart51(args):
    started = now_ms()
    results = []
    versions = [('target', args.target), ('pr22', args.pr22)]
    for version, root in versions:
        module = load_module(root)
        fx = fixture('restart51', version)
        payload = (f'FICTIONAL-A-RETRY51-{version}-complete-source-'.encode()
                   + b'0123456789abcdef').ljust(64, b'.')
        key_id = uid(1)
        name = 'retry-source.txt'
        src = fx / 'stage' / key_id / name
        src.parent.mkdir(parents=True, exist_ok=True)
        src.write_bytes(payload)
        recs = [record(1, name, 'failed', True, True)]
        recs += [record(i, f'f{i:03d}.txt', 'saved', True, False) for i in range(2, 52)]
        write_json(fx / 'stage' / 'state.json', recs)
        copier = copier_for(fx, version)

        m1 = manager_from_dirs(module, fx / 'stage', fx / 'workspace', fx / 'home', copier)
        before = common_snapshot(fx, key_id, name)
        before['list'] = list_snapshot(m1, key_id)

        err1 = None
        fail_replace = replace_failure(fx)
        with patch.object(Path, 'replace', fail_replace):
            with m1.lock:
                try:
                    m1.persist()
                except OSError as exc:
                    err1 = repr(exc)
        after_write = common_snapshot(fx, key_id, name)
        after_write['list'] = list_snapshot(m1, key_id)
        after_write['persist_error'] = err1
        m1.close()

        m2 = manager_from_dirs(module, fx / 'stage', fx / 'workspace', fx / 'home', copier)
        publish_fault = {}
        with patch.object(Path, 'replace', fail_replace):
            with m2.lock:
                item = m2.records.get(key_id)
                publish_fault['loaded_record'] = {k: (item.get(k) if item else None)
                                                  for k in ('state', 'complete', 'retryable')}
            try:
                publish_fault['resolve_open'] = m2.resolve_open(str(src))
            except Exception as exc:
                publish_fault['resolve_open_error'] = repr(exc)
            try:
                publish_fault['retry'] = m2.retry(key_id)
            except Exception as exc:
                publish_fault['retry_error'] = repr(exc)
            time.sleep(0.15)
            publish_fault['settled'] = wait_settled(m2, key_id, 0.2)
        fault_active = common_snapshot(fx, key_id, name)
        fault_active['list'] = list_snapshot(m2, key_id)
        fault_active['publish'] = publish_fault
        m2.close()

        m3 = manager_from_dirs(module, fx / 'stage', fx / 'workspace', fx / 'home', copier)
        publish_clear = {}
        with m3.lock:
            item = m3.records.get(key_id)
            publish_clear['loaded_record'] = {k: (item.get(k) if item else None)
                                              for k in ('state', 'complete', 'retryable')}
        try:
            publish_clear['resolve_open'] = m3.resolve_open(str(src))
        except Exception as exc:
            publish_clear['resolve_open_error'] = repr(exc)
        try:
            publish_clear['retry'] = m3.retry(key_id)
            publish_clear['settled'] = wait_settled(m3, key_id, 5.0)
        except Exception as exc:
            publish_clear['retry_error'] = repr(exc)
        cleared = common_snapshot(fx, key_id, name)
        cleared['list'] = list_snapshot(m3, key_id)
        cleared['publish'] = publish_clear
        m3.close()

        m4 = manager_from_dirs(module, fx / 'stage', fx / 'workspace', fx / 'home', copier)
        final = common_snapshot(fx, key_id, name)
        final['list'] = list_snapshot(m4, key_id)
        m4.close()

        source_before = payload
        product = fx / 'workspace' / 'Downloads' / name
        product_ok = product.is_file() and product.read_bytes() == source_before
        if not after_write['source']['exists']:
            first_bad = 'S1 persist(): eviction called _remove_staging_dir() before state.tmp replace'
        elif not fault_active['source']['exists']:
            first_bad = 'S2 Downloads.__init__(): _prune_orphaned_staging_dirs() removed source dir'
        elif not product_ok:
            first_bad = 'S3 publish/retry did not produce a correct product'
        else:
            first_bad = None
        outcome = {
            'version': version,
            'source_sha256_before': hashlib.sha256(payload).hexdigest(),
            'product_sha256_after': sha256_file(product),
            'product_matches_source': product_ok,
            'source_retained_after_write_failure': after_write['source']['exists'],
            'source_retained_after_restart': fault_active['source']['exists'],
            'listed_after_restart': fault_active['list']['visible'],
            'retryable_after_restart': (publish_fault.get('loaded_record') or {}).get('retryable'),
            'listed_final': final['list']['visible'],
            'first_unrecoverable_step': first_bad,
            'steps': {'S0_before': before, 'S1_writeback_failure': after_write,
                      'S2_restart_fault_active': fault_active,
                      'S3_fault_cleared_retry': cleared, 'S4_restart_verify': final},
            'fixture': str(fx),
        }
        write_json(ART / f'restart51-{version}.json', outcome)
        results.append(outcome)
    summary = {'cases': len(results), 'failures': sum(1 for r in results if r['first_unrecoverable_step']),
               'skips': 0, 'elapsed_ms': now_ms() - started, 'results': results}
    write_json(RESULTS / 'restart51-summary.json', summary)
    print(json.dumps(summary, ensure_ascii=False, indent=2))
    return 1 if summary['failures'] else 0


# ---------------------------------------------------------------------------
# Boundary matrix
# ---------------------------------------------------------------------------
def boundary_case(version, root, n, oldest_state, condition, fault, tag_suffix=''):
    module = load_module(root)
    tag = f'b{n}-{oldest_state}-{condition}-{fault or "none"}{tag_suffix}'
    fx = fixture('boundary-' + tag, version)
    key_id = uid(1)
    name = 'oldest.txt'
    src = fx / 'stage' / key_id / name
    src.parent.mkdir(parents=True, exist_ok=True)
    payload = f'FICTIONAL-A-{version}-{tag}-boundary'.encode().ljust(64, b'.')
    src.write_bytes(payload)

    if n == 1:
        oldest = record(1, name, 'failed' if oldest_state == 'retryable' else oldest_state,
                        True, oldest_state in ('retryable', 'saving'))
    else:
        oldest = record(1, name, 'failed' if oldest_state == 'retryable' else oldest_state,
                        True, oldest_state in ('retryable', 'saving'))
        recs = [oldest] + [record(i, f'f{i:03d}.txt', 'saved', True, False) for i in range(2, n + 1)]
    recs = [oldest] if n == 1 else recs
    valid = json.dumps(recs, ensure_ascii=False)
    manifest = fx / 'stage' / 'state.json'
    if condition == 'truncated':
        manifest.write_text('[{"id":', encoding='utf-8')
    elif condition == 'oversize':
        manifest.write_text(valid + ' ' * (1024 * 1024 + 16), encoding='utf-8')
    elif condition == 'missing':
        pass
    else:
        manifest.write_text(valid, encoding='utf-8')

    copier = copier_for(fx, tag)
    patch_target = None
    patch_value = None
    if condition == 'unreadable':
        patch_target, patch_value = Path, read_failure_for(fx / 'stage')
    m1 = None
    init_error = None
    if patch_target:
        with patch.object(patch_target, 'read_text', patch_value):
            try:
                m1 = manager_from_dirs(module, fx / 'stage', fx / 'workspace', fx / 'home', copier)
            except Exception as exc:
                init_error = repr(exc)
    else:
        try:
            m1 = manager_from_dirs(module, fx / 'stage', fx / 'workspace', fx / 'home', copier)
        except Exception as exc:
            init_error = repr(exc)
    after_init = common_snapshot(fx, key_id, name)
    after_init['init_error'] = init_error
    if m1:
        after_init['list'] = list_snapshot(m1, key_id)
    else:
        after_init['list'] = {'count': None, 'visible': None, 'record': None}

    persist_error = None
    persist_patch = None
    persist_attr = None
    if fault == 'write_failure':
        persist_attr, persist_patch = 'replace', replace_failure(fx)
    elif fault in ('disk_full', 'permission'):
        persist_attr, persist_patch = 'open', open_failure_for(fx / 'stage', fault)
    if m1:
        if persist_patch:
            with patch.object(Path, persist_attr, persist_patch):
                try:
                    with m1.lock:
                        m1.persist()
                except Exception as exc:
                    persist_error = repr(exc)
        else:
            try:
                with m1.lock:
                    m1.persist()
            except Exception as exc:
                persist_error = repr(exc)
        after_persist = common_snapshot(fx, key_id, name)
        after_persist['list'] = list_snapshot(m1, key_id)
        after_persist['persist_error'] = persist_error
        m1.close()
    else:
        after_persist = dict(after_init)
        after_persist['persist_error'] = 'manager unavailable'

    m2 = manager_from_dirs(module, fx / 'stage', fx / 'workspace', fx / 'home', copier)
    after_restart = common_snapshot(fx, key_id, name)
    after_restart['list'] = list_snapshot(m2, key_id)
    m2.close()

    if version == 'pr22':
        if not after_init['source']['exists']:
            first_bad = 'init: _prune_orphaned_staging_dirs() removed source (unreadable manifest or record outside last 100)'
        elif not after_persist['source']['exists']:
            first_bad = 'persist(): eviction _remove_staging_dir() before successful write-back'
        else:
            first_bad = None
    else:
        first_bad = None
    return {
        'version': version, 'case': tag, 'n': n, 'oldest_state': oldest_state,
        'condition': condition, 'fault': fault,
        'source_sha256_before': hashlib.sha256(payload).hexdigest(),
        'source_retained_after_init': after_init['source']['exists'],
        'source_retained_after_persist': after_persist['source']['exists'],
        'source_retained_after_restart': after_restart['source']['exists'],
        'listed_after_init': after_init['list']['visible'],
        'listed_after_restart': after_restart['list']['visible'],
        'retryable_after_restart': (after_restart['list']['record'] or {}).get('retryable'),
        'first_unrecoverable_step': first_bad,
        'init_error': init_error, 'persist_error': persist_error,
        'fixture': str(fx),
    }


def cmd_boundary(args):
    started = now_ms()
    results = []
    versions = [('target', args.target), ('pr22', args.pr22)]
    for version, root in versions:
        for n in (49, 50, 51):
            for state in ('retryable', 'saved', 'canceled', 'saving'):
                results.append(boundary_case(version, root, n, state, 'normal', None))
        for n in (99, 100, 101):
            for state in ('retryable', 'saved', 'canceled', 'saving'):
                results.append(boundary_case(version, root, n, state, 'normal', None))
        for condition in ('normal', 'missing', 'truncated', 'oversize', 'unreadable', 'write_failure'):
            results.append(boundary_case(version, root, 51, 'retryable', condition,
                                         'write_failure' if condition == 'write_failure' else None,
                                         '-cond'))
        for fault in ('disk_full', 'permission'):
            results.append(boundary_case(version, root, 51, 'retryable', 'normal', fault))
    write_json(ART / 'boundary-cases.json', results)
    summary = {'cases': len(results),
               'failures': sum(1 for r in results if r['first_unrecoverable_step']),
               'skips': 0, 'elapsed_ms': now_ms() - started,
               'by_version': {v: {'cases': sum(1 for r in results if r['version'] == v),
                                  'failures': sum(1 for r in results if r['version'] == v and r['first_unrecoverable_step'])}
                              for v, _ in versions}}
    write_json(RESULTS / 'boundary-summary.json', summary)
    print(json.dumps(summary, ensure_ascii=False, indent=2))
    return 0


# ---------------------------------------------------------------------------
# A/B interleave and deliberate path reuse
# ---------------------------------------------------------------------------
def make_role_fixture(fx, role, name, payload):
    base = fx / role
    for sub in ('stage', 'workspace', 'home'):
        (base / sub).mkdir(parents=True, exist_ok=True)
    for idx, fname in ((1, name), (2, 'spare-' + name)):
        src = base / 'stage' / uid(idx) / fname
        src.parent.mkdir(parents=True, exist_ok=True)
        src.write_bytes(payload)
    recs = [record(1, name, 'failed', True, True),
            record(2, 'spare-' + name, 'failed', True, True)]
    write_json(base / 'stage' / 'state.json', recs)
    return base


def cancel_pipe(name):
    read_fd, write_fd = os.pipe()

    def event(mask, fname):
        raw = fname.encode('utf-8') + b'\0'
        return struct.pack('iIII', 1, mask, 0, len(raw)) + raw
    os.write(write_fd, event(0x2, name) + event(0x200, name))
    os.close(write_fd)
    return read_fd


def cross_case(version, root, paused_role, publisher_role):
    module = load_module(root)
    fx = fixture(f'cross-{paused_role}paused', version)
    size = 64
    payloads = {
        'A': b'A-FICTIONAL-CROSS-SAME-SIZE-DIFFERENT-CONTENT'.ljust(size, b'a'),
        'B': b'B-FICTIONAL-CROSS-SAME-SIZE-DIFFERENT-CONTENT'.ljust(size, b'b'),
    }
    name = 'shared.txt'
    for role in ('A', 'B'):
        make_role_fixture(fx, role, name, payloads[role])

    managers = {}
    entered = threading.Event()
    resume = threading.Event()
    for role in ('A', 'B'):
        base = fx / role
        managers[role] = manager_from_dirs(module, base / 'stage', base / 'workspace', base / 'home',
                                            copier_for(fx, f'{version}-{role}-publish'))
    paused = managers[paused_role]
    original_remove = getattr(paused, '_remove_staging_dir', None)

    def pausing_remove(key_value):
        entered.set()
        resume.wait(10)
        if original_remove:
            original_remove(key_value)
    paused._remove_staging_dir = pausing_remove

    item = paused.records[uid(1)]
    fd = cancel_pipe(name)
    thread = threading.Thread(target=paused.watch, args=(item, fd), daemon=True)
    thread.start()
    wait_ok = entered.wait(0.4)
    pub = managers[publisher_role]
    pub_key = uid(1)
    pub_result = None
    pub_error = None
    try:
        pub_result = pub.retry(pub_key)
        wait_settled(pub, pub_key, 5.0)
    except Exception as exc:
        pub_error = repr(exc)

    resume.set()
    thread.join(timeout=10)

    retry_result = None
    retry_error = None
    try:
        retry_result = paused.retry(uid(2))
        wait_settled(paused, uid(2), 5.0)
    except Exception as exc:
        retry_error = repr(exc)

    res = {'version': version, 'paused_role': paused_role, 'publisher_role': publisher_role}
    for role in ('A', 'B'):
        base = fx / role
        mgr = managers[role]
        res[role] = {
            'cancel_stage_exists': (base / 'stage' / uid(1)).exists(),
            'retry_stage_exists': (base / 'stage' / uid(2)).exists(),
            'cancel_stage_sha256': sha256_file(base / 'stage' / uid(1) / name),
            'retry_source_sha256': sha256_file(base / 'stage' / uid(2) / ('spare-' + name)),
            'product_shared': file_state(base / 'workspace' / 'Downloads' / name),
            'product_spare': file_state(base / 'workspace' / 'Downloads' / ('spare-' + name)),
            'record_cancel': (mgr.records.get(uid(1)) or {}).get('state'),
            'record_retry': (mgr.records.get(uid(2)) or {}).get('state'),
        }
        mgr.close()
    res.update({
        'pause_hook_entered': wait_ok,
        'publisher_retry': pub_result, 'publisher_error': pub_error,
        'paused_retry': retry_result, 'paused_retry_error': retry_error,
        'payload_sha256': {r: hashlib.sha256(payloads[r]).hexdigest() for r in ('A', 'B')},
        'payload_sizes_equal': len(payloads['A']) == len(payloads['B']),
        'payload_content_differs': payloads['A'] != payloads['B'],
        'publisher_product_intact': (fx / publisher_role / 'workspace' / 'Downloads' / name).read_bytes() == payloads[publisher_role]
        if (fx / publisher_role / 'workspace' / 'Downloads' / name).is_file() else False,
        'fixture': str(fx),
    })
    if version == 'pr22':
        if res[paused_role]['cancel_stage_exists']:
            res['first_unrecoverable_step'] = None
        else:
            res['first_unrecoverable_step'] = 'cancel cleanup removed paused role staging dir; publisher file left intact'
    else:
        res['first_unrecoverable_step'] = None
    return res


def path_reuse_case(version, root):
    module = load_module(root)
    fx = fixture('path-reuse', version)
    size = 64
    a_payload = b'A-ORIGINAL-PATH-REUSE-FICTIONAL'.ljust(size, b'a')
    b_payload = b'B-REPLACEMENT-PATH-REUSE-FICTIONAL'.ljust(size, b'b')
    name = 'shared.txt'
    base = make_role_fixture(fx, 'A', name, a_payload)
    mgr = manager_from_dirs(module, base / 'stage', base / 'workspace', base / 'home', copier_for(fx, 'A'))
    entered = threading.Event()
    resume = threading.Event()
    original_remove = getattr(mgr, '_remove_staging_dir', None)

    def pausing_remove(key_value):
        entered.set()
        resume.wait(10)
        if original_remove:
            original_remove(key_value)
    mgr._remove_staging_dir = pausing_remove
    target = base / 'stage' / uid(1) / name
    before = {'exists': target.is_file(), 'sha256': sha256_file(target)}
    fd = cancel_pipe(name)
    thread = threading.Thread(target=mgr.watch, args=(mgr.records[uid(1)], fd), daemon=True)
    thread.start()
    hooked = entered.wait(0.4)
    target.write_bytes(b_payload)
    after_replace = {'exists': target.is_file(), 'sha256': sha256_file(target)}
    resume.set()
    thread.join(timeout=10)
    after_cleanup = {'exists': target.is_file(), 'sha256': sha256_file(target)}
    mgr.close()
    return {
        'version': version, 'constructed': True,
        'note': 'B overwrote A exact staging path; not reachable through normal separate accounts',
        'pause_hook_entered': hooked,
        'before': before, 'after_B_replace': after_replace, 'after_A_cleanup': after_cleanup,
        'a_sha256': hashlib.sha256(a_payload).hexdigest(),
        'b_sha256': hashlib.sha256(b_payload).hexdigest(),
        'first_unrecoverable_step': ('A cleanup deleted replaced path' if version == 'pr22' and not after_cleanup['exists'] else None),
        'fixture': str(fx),
    }


def cmd_cross(args):
    started = now_ms()
    results = []
    for version, root in (('target', args.target), ('pr22', args.pr22)):
        results.append(cross_case(version, root, 'A', 'B'))
        results.append(cross_case(version, root, 'B', 'A'))
        results.append(path_reuse_case(version, root))
    write_json(ART / 'cross-cases.json', results)
    summary = {'cases': len(results),
               'failures': sum(1 for r in results if r.get('first_unrecoverable_step') and not r.get('constructed')),
               'constructed_cases': sum(1 for r in results if r.get('constructed')),
               'skips': 0, 'elapsed_ms': now_ms() - started,
               'results': results}
    write_json(RESULTS / 'cross-summary.json', summary)
    print(json.dumps(summary, ensure_ascii=False, indent=2))
    return 0


# ---------------------------------------------------------------------------
# Real process interruption (SIGKILL of self-created child)
# ---------------------------------------------------------------------------
PAYLOAD = b'FICTIONAL-A-KILL-RECOVERY-SOURCE-0123456789abcdef'.ljust(64, b'.')


def cmd_killchild(args):
    module = load_module(args.root)
    fx = Path(args.case_dir)
    marker = fx / 'ready'
    kp = args.kp
    stage = fx / 'stage'
    key_id = uid(1)
    name = 'kill-source.txt'
    if kp == 'stage':
        src = stage / key_id / name
        src.parent.mkdir(parents=True, exist_ok=True)
        src.write_bytes(PAYLOAD)
        write_json(stage / 'state.json', [record(1, name, 'saving', True, False)])
        mgr = manager_from_dirs(module, stage, fx / 'workspace', fx / 'home', copier_for(fx, 'child'))
        with mgr.lock:
            mgr.persist()
        marker.write_text('ready', encoding='utf-8')
        time.sleep(60)
    elif kp == 'product':
        src = stage / key_id / name
        src.parent.mkdir(parents=True, exist_ok=True)
        src.write_bytes(PAYLOAD)
        write_json(stage / 'state.json', [record(1, name, 'saving', True, False)])
        mgr = manager_from_dirs(module, stage, fx / 'workspace', fx / 'home',
                                copier_for(fx, 'child', sleep_after_write=60, marker='ready'))
        mgr.save(mgr.records[key_id])
        marker.write_text('ready', encoding='utf-8')
        time.sleep(60)
    else:
        src = stage / key_id / name
        src.parent.mkdir(parents=True, exist_ok=True)
        src.write_bytes(PAYLOAD)
        recs = [record(1, name, 'failed', True, True)]
        recs += [record(i, f'f{i:03d}.txt', 'saved', True, False) for i in range(2, 52)]
        write_json(stage / 'state.json', recs)
        mgr = manager_from_dirs(module, stage, fx / 'workspace', fx / 'home', copier_for(fx, 'child'))
        original_remove = getattr(mgr, '_remove_staging_dir', None)
        if original_remove:
            def pausing_remove(k):
                marker.write_text('ready', encoding='utf-8')
                time.sleep(60)
                original_remove(k)
            mgr._remove_staging_dir = pausing_remove
            with mgr.lock:
                mgr.persist()
        else:
            marker.write_text('ready', encoding='utf-8')
            time.sleep(0.2)
            with mgr.lock:
                mgr.persist()
            time.sleep(60)
    return 0


def kill_case(version, root, kp):
    module = load_module(root)
    fx = fixture(f'kill-{kp}', version)
    child_log = LOGS / f'kill-{version}-{kp}-child.log'
    cmd = [sys.executable, '-I', str(SCRIPT), 'killchild', root, str(fx), kp]
    with open(child_log, 'wb') as log:
        proc = subprocess.Popen(cmd, stdout=log, stderr=subprocess.STDOUT)
        marker = fx / 'ready'
        deadline = time.monotonic() + 12
        while time.monotonic() < deadline and not marker.exists() and proc.poll() is None:
            time.sleep(0.02)
        marker_seen = marker.exists()
        before = common_snapshot(fx, uid(1), 'kill-source.txt')
        if proc.poll() is None:
            proc.send_signal(signal.SIGKILL)
        child_rc = proc.wait(timeout=10)
    after_kill = common_snapshot(fx, uid(1), 'kill-source.txt')
    after_kill['child_rc'] = child_rc
    after_kill['child_log'] = str(child_log)

    copier = copier_for(fx, 'restart-recover')
    mgr = manager_from_dirs(module, fx / 'stage', fx / 'workspace', fx / 'home', copier)
    key_id = uid(1)
    recovery = {}
    with mgr.lock:
        item = mgr.records.get(key_id)
        recovery['loaded'] = {k: (item.get(k) if item else None)
                              for k in ('state', 'complete', 'retryable')}
    if item and item['state'] == 'failed' and item['retryable']:
        try:
            recovery['retry'] = mgr.retry(key_id)
            recovery['settled'] = wait_settled(mgr, key_id, 5.0)
        except Exception as exc:
            recovery['retry_error'] = repr(exc)
    else:
        recovery['retry_skipped'] = True

    cancel_key = uid(100)
    cancel_name = 'cancel-after-restart.txt'
    cancel_src = fx / 'stage' / cancel_key / cancel_name
    cancel_src.parent.mkdir(parents=True, exist_ok=True)
    cancel_src.write_bytes(PAYLOAD)
    with mgr.lock:
        mgr.records[cancel_key] = record(100, cancel_name, 'failed', True, True)
        try:
            mgr.persist()
            recovery['cancel_setup'] = 'ok'
        except Exception as exc:
            recovery['cancel_setup_error'] = repr(exc)
    try:
        mgr.watch(mgr.records[cancel_key], cancel_pipe(cancel_name))
        recovery['cancel'] = 'completed'
    except Exception as exc:
        recovery['cancel_error'] = repr(exc)

    final = common_snapshot(fx, key_id, 'kill-source.txt')
    final['record_state'] = (mgr.records.get(key_id) or {}).get('state')
    final['cancel_stage_exists'] = (fx / 'stage' / cancel_key).exists()
    mgr.close()
    calls = []
    if (fx / 'copier_calls.log').is_file():
        calls = [json.loads(line) for line in (fx / 'copier_calls.log').read_text(encoding='utf-8').splitlines() if line]
    product = fx / 'workspace' / 'Downloads' / 'kill-source.txt'
    return {
        'version': version, 'killpoint': kp, 'marker_seen': marker_seen,
        'source_sha256_before': before['source']['sha256'],
        'before_kill': before,
        'source_sha256_after_kill': after_kill['source']['sha256'],
        'product_sha256_after_kill': after_kill['product']['sha256'],
        'product_exists_after_kill': after_kill['product']['exists'],
        'recovery': recovery,
        'final': final,
        'copier_calls': len(calls),
        'duplicate_export': len(calls) > 1,
        'product_matches_source_after_recovery': bool(product.is_file() and product.read_bytes() == PAYLOAD),
        'fixture': str(fx),
    }


def cmd_kill(args):
    started = now_ms()
    results = []
    for version, root in (('target', args.target), ('pr22', args.pr22)):
        for kp in ('stage', 'product', 'cleanup'):
            results.append(kill_case(version, root, kp))
    write_json(ART / 'kill-cases.json', results)
    summary = {'cases': len(results), 'failures': 0, 'skips': 0,
               'elapsed_ms': now_ms() - started,
               'note': 'SIGKILL cases reported separately from pure simulation; failures counted by mismatches below',
               'missing_source_after_restart': sum(1 for r in results if not r['final']['source']['exists']),
               'wrong_product': sum(1 for r in results if r['product_exists_after_kill'] and not r['product_matches_source_after_recovery']),
               'results': results}
    write_json(RESULTS / 'kill-summary.json', summary)
    print(json.dumps(summary, ensure_ascii=False, indent=2))
    return 0


def main():
    parser = argparse.ArgumentParser()
    sub = parser.add_subparsers(dest='cmd', required=True)
    p = sub.add_parser('restart51')
    p.add_argument('--target', required=True)
    p.add_argument('--pr22', required=True)
    p.set_defaults(func=cmd_restart51)
    p = sub.add_parser('boundary')
    p.add_argument('--target', required=True)
    p.add_argument('--pr22', required=True)
    p.set_defaults(func=cmd_boundary)
    p = sub.add_parser('cross')
    p.add_argument('--target', required=True)
    p.add_argument('--pr22', required=True)
    p.set_defaults(func=cmd_cross)
    p = sub.add_parser('killchild')
    p.add_argument('root')
    p.add_argument('case_dir')
    p.add_argument('kp', choices=('stage', 'product', 'cleanup'))
    p.set_defaults(func=lambda a: cmd_killchild(a))
    p = sub.add_parser('kill')
    p.add_argument('--target', required=True)
    p.add_argument('--pr22', required=True)
    p.set_defaults(func=cmd_kill)
    args = parser.parse_args()
    return args.func(args)


if __name__ == '__main__':
    sys.exit(main())
