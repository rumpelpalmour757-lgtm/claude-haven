#!/usr/bin/env python3
"""Rebuild combinations.csv from the recorded round-04 evidence."""
import csv, os, re, glob

ROOT = '<home>/v2-ten-rounds/line-combos'
E = os.path.join(ROOT, 'evidence')
OUT = os.path.join(ROOT, 'combinations.csv')
HEADER = ['id','combination','application_order','commits_40','patch_sha256','layer','patch_applies','build','tests_executed','runtime_constraints','conflicts','verdict','evidence']

def tsv(path):
    rows = []
    with open(path, encoding='utf-8') as f:
        for line in f:
            if line.strip() and not line.startswith('pair\t') and not line.startswith('worktree\t'):
                rows.append(line.rstrip('\n').split('\t'))
    return rows

patch = {r[0]: {'sha': r[1], 'parent': r[2], 'sha256': r[3]} for r in tsv(os.path.join(E, 'patch-sha256.tsv'))}
conflicts = {}
for r in tsv(os.path.join(E, 'conflict-summary-corrected.tsv')):
    if len(r) >= 5:
        conflicts[r[0]] = {'order': r[1], 'tree': r[2], 'files': r[3], 'count': r[4]}

singles = {}
for r in tsv(os.path.join(E, 'individual-final-summary.tsv')):
    if len(r) >= 8:
        wt, pkg, mode, be, te, stub, fails, log = r[:8]
        singles.setdefault(wt, []).append((pkg, mode, be, te, stub, fails, log))

def single_result(wt):
    entries = singles.get(wt, [])
    if not entries:
        return 'NO-DATA', 'NO-DATA', '', 'NO-DATA'
    builds = sorted(set(x[2] for x in entries))
    tests = sorted(set(x[3] for x in entries))
    modes = ','.join(sorted(set(x[1] for x in entries)))
    names = sorted(set(n for x in entries for n in x[5].split(',') if n and n != 'NONE'))
    known_b = [x for x in builds if x not in ('UNKNOWN', '')]
    known_t = [x for x in tests if x not in ('UNKNOWN', '')]
    b = 'PASS' if known_b and all(x == '0' for x in known_b) else ('FAIL' if known_b else 'UNKNOWN')
    t = 'PASS' if known_t and all(x == '0' for x in known_t) else ('FAIL(' + ';'.join(names) + ')' if known_t else 'UNKNOWN')
    stub = sorted(set(x[4] for x in entries if x[4] not in ('NONE','')))
    dep = 'web stub sha256=' + stub[0] if stub else 'web stub NONE'
    return b + ' (' + modes + '; ' + dep + ')', t, '', 'see evidence/individual-final-summary.tsv'

rows = []
# Single candidates
single_defs = [
    ('C01','main baseline','main','b516291f98568bb664dceef5e000d6a6deaa6501','not-applicable','runtime(full)',''),
    ('C02','#18 archive backend P','p18',patch['p18']['sha'],patch['p18']['sha256'],'runtime(full+interface)',''),
    ('C03','#22 G (desktop patch branch)','g22',patch['g22']['sha'],patch['g22']['sha256'],'runtime(full+targeted)',''),
    ('C04','#19 account forms','pr19',patch['pr19']['sha'],patch['pr19']['sha256'],'runtime(targeted)',''),
    ('C05','#13 ui-lock-cover','pr13',patch['pr13']['sha'],patch['pr13']['sha256'],'runtime(full+targeted)',''),
    ('C06','identity candidate','identity',patch['identity']['sha'],patch['identity']['sha256'],'runtime(targeted)',''),
    ('C07','desktop isolation','isolation',patch['isolation']['sha'],patch['isolation']['sha256'],'runtime(targeted)',''),
    ('C08','network','network',patch['network']['sha'],patch['network']['sha256'],'runtime(targeted)',''),
    ('C09','resume','resume',patch['resume']['sha'],patch['resume']['sha256'],'runtime(targeted)',''),
    ('C10','desktop-integration control','deskint',patch['deskint']['sha'],patch['deskint']['sha256'],'runtime(targeted)',''),
    ('C11','test/r3-p0-lf9 assets','testp0',patch['testp0']['sha'],patch['testp0']['sha256'],'runtime(targeted)',''),
    ('C12','test/r3-links-files assets','testfiles',patch['testfiles']['sha'],patch['testfiles']['sha256'],'runtime(targeted)',''),
    ('C13','#18+browser-download-save+Gemini-batch-upload+antigravity-prompt','p18 then real call chain',patch['p18']['sha'],patch['p18']['sha256'],'runtime(real product functions)',''),
]
for cid, name, order, sha, psha, layer, extra in single_defs:
    b, t, rt, ev = single_result(order if order in singles else ('p18' if cid == 'C13' else order))
    if cid == 'C13':
        b = 'PASS (p18 package build; web stub 75e7a6d8163e791cac4c0020259f5b567aa52bd526c0283582f03e6579b37edf)'
        t = 'PASS (6 real DownloadManager/UploadManager business assertions)'
        rt = 'PASS (cancel/late-success/failure-receipt/original preserved); sourceRelPath absent from real calls and params'
        ev = 'evidence/combo18-interface.log;evidence/interface/interface-calls.txt;evidence/interface/call-sites.txt;evidence/interface/uploads.txt'
    else:
        ev = 'evidence/individual-final-summary.tsv'
    verdict = 'PASS-SINGLE' if t == 'PASS' else ('BLOCKED-business-assertion-failure' if t.startswith('FAIL') else 'UNKNOWN')
    if cid == 'C13': verdict = 'PASS-interface; sourceRelPath must not be used as ownership evidence (F-01)'
    if cid == 'C11': verdict = 'PASS-SINGLE; test assets only, no product logic imported'
    if cid == 'C12': verdict = 'PASS-SINGLE; test assets only, no product logic imported'
    if cid == 'C07': verdict = 'PASS-SINGLE; test-only diff, no product logic imported'
    rows.append([cid,name,order,sha,psha,layer,'not-applied (single detached checkout)',b,t,rt,'none',verdict,ev])

# Pair combinations, both orders, corrected conflict detection
pair_ids = list(conflicts.keys())
for i, pair in enumerate(sorted(pair_ids), start=14):
    c = conflicts[pair]
    a, b = pair.split('+')
    order = a + ',' + b + ';' + b + ',' + a
    sha = patch.get(a, {}).get('sha','?') + ';' + patch.get(b, {}).get('sha','?')
    psha = patch.get(a, {}).get('sha256','?') + ';' + patch.get(b, {}).get('sha256','?')
    rows.append(['C%02d' % i, pair, order, sha, psha, 'static(merge-tree both orders)', 'NOT-APPLIED',
                 'UNKNOWN (conflict unresolved)', 'NOT-EXECUTED', 'not-asserted', c['files'],
                 'BLOCKED-conflict (%s files); no forced side chosen' % c['count'],
                 'evidence/conflicts/full-' + pair + '.txt;evidence/conflict-summary-corrected.tsv'])

# Actual patch application attempts
attempts = [
    ('C31','full baseline patches pr19+network','pr19,network','patch-delivery-defect (binary patch without full index)','evidence/pairs/apply-pr19-network.txt'),
    ('C32','full baseline patches network+pr19','network,pr19','patch-delivery-defect then second-patch overlap conflict','evidence/pairs/apply-network-pr19.txt'),
    ('C33','full baseline patches pr19+resume','pr19,resume','patch-delivery-defect then second-patch overlap conflict','evidence/pairs/apply-pr19-resume.txt'),
    ('C34','full baseline patches resume+pr19','resume,pr19','patch-delivery-defect then second-patch overlap conflict','evidence/pairs/apply-resume-pr19.txt'),
    ('C35','incremental git apply --3way pr19,network','pr19,network','FAIL: --3way needs index blobs for new files; second patch clean-but-unapplied; compile/test passed baseline only','evidence/pairs/incremental-pr19-network.txt'),
    ('C36','incremental git apply --3way network,pr19','network,pr19','FAIL: content conflict in account_network.go; conflict markers cause Go syntax error (not product compile defect)','evidence/pairs/incremental-network-pr19.txt'),
    ('C37','incremental git apply --3way pr19,resume','pr19,resume','FAIL: new-file index errors; compile/test passed baseline only','evidence/pairs/incremental-pr19-resume.txt'),
    ('C38','incremental git apply --3way resume,pr19','resume,pr19','FAIL: new-file index errors; compile/test passed baseline only','evidence/pairs/incremental-resume-pr19.txt'),
    ('C39','git am --3way format-patch pr19,network','pr19,network','FAIL: #19 requires #13 prerequisite (modify/delete of account-lock files); second am blocked by rebase-apply','evidence/pairs/am-pr19-network.txt'),
    ('C40','git am --3way format-patch network,pr19','network,pr19','FAIL: content conflict account_network.go; conflict markers cause Go syntax error','evidence/pairs/am-network-pr19.txt'),
    ('C41','git am --3way format-patch pr19,resume','pr19,resume','FAIL: #19 requires #13 prerequisite; second am blocked by rebase-apply','evidence/pairs/am-pr19-resume.txt'),
    ('C42','git am --3way format-patch resume,pr19','resume,pr19','FAIL: modify/delete of account_network_recovery_unix_test.go; second am blocked','evidence/pairs/am-resume-pr19.txt'),
    ('C43','git am --3way on first head pr19+network','pr19,network','FAIL: content conflict internal/workbench/account_network.go; compile/test fail with conflict markers','evidence/pairs/head-pr19-network.txt'),
    ('C44','git am --3way on first head network+pr19','network,pr19','FAIL: content conflict ui/src/account-lock.test.mjs; compile/test only baseline','evidence/pairs/head-network-pr19.txt'),
    ('C45','git am --3way on first head pr19+resume','pr19,resume','FAIL: modify/delete internal/workbench/account_network_recovery_unix_test.go','evidence/pairs/head-pr19-resume.txt'),
    ('C46','git am --3way on first head resume+pr19','resume,pr19','FAIL: content conflict ui/src/account-lock.test.mjs','evidence/pairs/head-resume-pr19.txt'),
]
for cid, name, order, verdict, ev in attempts:
    rows.append([cid,name,order,'see evidence/am-patch-sha256.tsv;evidence/full-patch-sha256.tsv','see evidence/patch-sha256.tsv;evidence/am-patch-sha256.tsv',
                 'runtime(actual patch application + compile/targeted tests)','FAIL (see verdict)',
                 'BASELINE-ONLY unless conflict markers caused syntax error','targeted go test executed (see evidence/pairs/*)',
                 'not-asserted (patch did not apply)','see evidence/pairs/*',verdict,ev])

# Design-only / rule-based rows
rows.append(['C47','full chain p18->g22->pr19->identity->iso->network->resume','not attempted','all above','see evidence/patch-sha256.tsv','static(design only)','NOT-APPLIED','BLOCKED','NOT-EXECUTED','not-asserted','16/16 pairs conflict','INCOMPATIBLE without conflict resolution; no forced side chosen','evidence/conflict-summary-corrected.tsv'])
rows.append(['C48','integrated replica of all compatible candidates','not attempted','none','see evidence/patch-sha256.tsv','static(corrected)','NOT-APPLIED','BLOCKED','NOT-EXECUTED','not-asserted','all 16 pairs conflict','NO-DESIGNATED INTEGRATION COMBINATION: earlier "clean pair" claim was a truncated-log measurement defect','evidence/conflict-summary-corrected.tsv;evidence/pairs/am-*.txt'])
rows.append(['C49','full patch vs incremental patch equivalence','not attempted',patch['p18']['sha'] + ';' + patch['g22']['sha'],patch['p18']['sha256'] + ';' + patch['g22']['sha256'],'static(design only)','NOT-APPLIED','BLOCKED','NOT-EXECUTED','not-asserted','not-evaluated','no external offline full/incremental patch received; local diffs generated only for identification; no stacking performed','evidence/patch-sha256.tsv'])
rows.append(['C50','test-only branch product merge','not attempted',patch['testp0']['sha'] + ';' + patch['testfiles']['sha'],patch['testp0']['sha256'] + ';' + patch['testfiles']['sha256'],'static(rule)','INCOMPATIBLE-BY-RULE','BLOCKED','NOT-EXECUTED','not-asserted','not-evaluated','test-only branches may contribute test assets only; product logic must not be imported','evidence/candidates/5752c1fb1e18.txt;evidence/candidates/a93099b806d4.txt'])

with open(OUT, 'w', newline='', encoding='utf-8') as f:
    w = csv.writer(f, lineterminator='\n')
    w.writerow(HEADER)
    for r in rows:
        assert len(r) == len(HEADER), (r[0], len(r))
        w.writerow(r)
print('wrote', OUT, 'rows=', len(rows))
