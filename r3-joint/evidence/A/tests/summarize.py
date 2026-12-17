#!/usr/bin/env python3
"""Compact, read-only summary of batch A JSON evidence."""
import json
from pathlib import Path

BASE = Path('<home>/OneDrive/<docs>/deepseek-harness/default-workspace/r3-joint/evidence/A')
out = []
for name in ('restart51', 'boundary', 'cross', 'kill'):
    p = BASE / 'results' / f'{name}-summary.json'
    if not p.exists():
        continue
    data = json.loads(p.read_text(encoding='utf-8'))
    out.append(f'## {name}: cases={data.get("cases")} failures={data.get("failures")} skips={data.get("skips")} elapsed_ms={data.get("elapsed_ms")}')

b = json.loads((BASE / 'artifacts/boundary-cases.json').read_text(encoding='utf-8'))
fails = [r for r in b if r.get('first_unrecoverable_step')]
out.append(f'\n## boundary PR22 failures: {len(fails)} / {sum(1 for r in b if r["version"]=="pr22")}')
for r in fails:
    out.append(' | '.join([
        r['case'], r['oldest_state'],
        'init_src=' + str(r['source_retained_after_init']),
        'persist_src=' + str(r['source_retained_after_persist']),
        'restart_src=' + str(r['source_retained_after_restart']),
        'listed=' + str(r['listed_after_restart']),
        'retryable=' + str(r['retryable_after_restart']),
        r['first_unrecoverable_step'],
    ]))
k = json.loads((BASE / 'artifacts/kill-cases.json').read_text(encoding='utf-8'))
out.append('\n## SIGKILL cases')
for r in k:
    out.append(' | '.join([
        r['version'], r['killpoint'],
        'marker=' + str(r['marker_seen']),
        'src_before=' + str(r.get('source_sha256_before')),
        'src_after_kill=' + str(r['source_sha256_after_kill']),
        'product_after_kill=' + str(r['product_sha256_after_kill']),
        'product_after_recovery=' + str(r['final']['product']['sha256']),
        'src_after_recovery=' + str(r['final']['source']['sha256']),
        'copier_calls=' + str(r['copier_calls']),
        'cancel_stage_exists=' + str(r['final']['cancel_stage_exists']),
    ]))
text = '\n'.join(out) + '\n'
(BASE / 'results/compact-summary.txt').write_text(text, encoding='utf-8')
print(text)
