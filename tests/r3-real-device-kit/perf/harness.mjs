#!/usr/bin/env node
// Haven R3 performance / stability harness (test branch only, not product code).
// Usage:
//   node harness.mjs lifecycle --backend <abs path> --prefix <install dir> --out <dir> --label <name> [--count 100]
//   node harness.mjs ab        --backend ... --prefix ... --out ... --label ... [--switches 100] [--seed N]
//   node harness.mjs kill      --backend ... --prefix ... --out ... --label ... [--count 30] [--seed N]
//   node harness.mjs soak      --backend ... --prefix ... --out ... --label ... [--minutes 30]
// All profiles live in a fresh disposable HOME under --work (default: OS temp).
// Results: <out>/<scenario>-<label>.json (summary) and .jsonl (every step).
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir, cpus, totalmem, release, platform, arch } from 'node:os';
import { join, resolve } from 'node:path';
import { Profile } from './lib/backend.mjs';
import { Sampler, Tracker, leftovers, keysOf } from './lib/procs.mjs';
import { parseArgs, rng, stats, slope, dirUsage, sleep, now, Recorder, writeJSON, sanitize } from './lib/util.mjs';

const args = parseArgs(process.argv.slice(2));
const scenario = args._[0];
const backend = resolve(String(args.backend ?? ''));
const prefixes = String(args.prefix ?? '').split(',').filter(Boolean).map((p) => resolve(p));
const out = resolve(String(args.out ?? 'r3-results'));
const label = String(args.label ?? 'target');
const tag = `${scenario}-${label}`;
const rec = new Recorder(join(out, `${tag}.jsonl`));
const environment = { platform: platform(), arch: arch(), release: release(), cpus: cpus().length, cpuModel: cpus()[0]?.model, memGB: Math.round(totalmem() / 2 ** 30), runner: process.env.RUNNER_OS ? `${process.env.ImageOS ?? ''} ${process.env.ImageVersion ?? ''}`.trim() : 'local', node: process.version };

async function home() { return mkdtemp(join(String(args.work ?? tmpdir()), 'hv-')); }
const kib = (x) => Math.round(x / 1024);

async function stopQuietly(...profiles) { for (const p of profiles) { try { if (p) await p.stop(); } catch { /* best effort */ } } }

async function lifecycle(sampler) {
  const count = Number(args.count ?? 100);
  const h = await home();
  const p = await new Profile({ home: h, backend, label: 'L', kind: args.kind ?? 'main' }).prepare();
  const tracker = new Tracker(sampler, { prefixes, intervalMs: Number(args.interval ?? 150) });
  const rows = [];
  let expected = null, consecutive = 0;
  for (let i = 1; i <= count; i++) {
    const row = { i, ok: false };
    tracker.begin();
    try {
      const t = await p.start();
      Object.assign(row, t);
      row.account = await p.ensureAccount();
      const who = await p.whoami();
      if (who.username !== p.username || who.unlocked !== true) throw new Error('account readback mismatch after restart');
      const s0 = now(); const st = await p.request('status', undefined, { raw: true }); row.statusMs = Math.round(now() - s0); row.statusCode = st.status;
      if (expected) { const got = await p.readProgress(); row.persisted = got.value === expected; if (!row.persisted) throw new Error('progress value written before the previous exit was not kept'); }
      const w = await p.writeProgress(i); if (!w.ok) throw new Error(`progress write ${w.status}`); expected = w.value;
      const s = await p.stop(); row.stopMs = s.ms; row.stopStatus = s.status;
      if (s.status !== 'prepared') throw new Error(`prepare-update returned ${s.status}`);
      row.leftovers = await leftovers(sampler, prefixes, { graceMs: 5000 });
      if (row.leftovers.length) throw new Error('processes left after stop: ' + row.leftovers.join(','));
      row.ok = true; consecutive = 0;
    } catch (error) {
      row.error = sanitize(error.message); consecutive++;
      await stopQuietly(p);
    }
    const res = await tracker.end();
    row.cpuMs = res.cpuMs; row.peakKB = res.peakConcurrentKB; row.processes = res.processes; row.byName = res.byName;
    if (i === 1 || i % 10 === 0 || i === count) row.disk = await dirUsage(h);
    rows.push(row); await rec.log({ scenario, ...row });
    console.log(`[${label}] cycle ${i}/${count} ${row.ok ? 'ok' : 'FAIL ' + row.error} desktop=${row.desktopMs}ms total=${row.totalMs}ms stop=${row.stopMs}ms cpu=${row.cpuMs}ms peak=${kib(row.peakKB)}MiB`);
    if (consecutive >= 5) { console.log('five consecutive failures, stopping'); break; }
  }
  const good = rows.filter((r) => r.ok);
  const first = rows[0];
  const diskRows = rows.filter((r) => r.disk);
  await rm(h, { recursive: true, force: true }).catch(() => {});
  return {
    planned: count, completed: rows.length, passed: good.length, failed: rows.length - good.length,
    failures: rows.filter((r) => !r.ok).map((r) => ({ i: r.i, error: r.error })).slice(0, 20),
    firstStart: first && { desktopMs: first.desktopMs, totalMs: first.totalMs, cpuMs: first.cpuMs, peakKB: first.peakKB },
    warm: { desktopMs: stats(good.slice(1).map((r) => r.desktopMs)), totalMs: stats(good.slice(1).map((r) => r.totalMs)), stopMs: stats(good.map((r) => r.stopMs)), statusMs: stats(good.map((r) => r.statusMs)), cpuMs: stats(good.slice(1).map((r) => r.cpuMs)), peakKB: stats(good.slice(1).map((r) => r.peakKB)) },
    trend: { totalMsPerCycle: slope(good.map((r) => [r.i, r.totalMs])), cpuMsPerCycle: slope(good.map((r) => [r.i, r.cpuMs])), peakKBPerCycle: slope(good.map((r) => [r.i, r.peakKB])) },
    disk: diskRows.map((r) => ({ i: r.i, ...r.disk })),
    leftoverCycles: rows.filter((r) => r.leftovers?.length).length,
  };
}

// A/B: two independent account environments under one OS user. One side stays
// open and unlocked and keeps a progress task writing; the other side leaves
// (lock, close or kill) and comes back. Roles swap halfway.
async function ab(sampler) {
  const switches = Number(args.switches ?? 100);
  const seed = Number(args.seed ?? Date.now() % 1e9);
  const r = rng(seed);
  const h = await home();
  const A = await new Profile({ home: h, backend, label: 'A', kind: 'env' }).prepare();
  const B = await new Profile({ home: h, backend, label: 'B', kind: 'env' }).prepare();
  const violations = [];
  const ops = [];
  const timings = { lock: [], unlock: [], restart: [], killRecover: [], wrongUnlock: [] };
  let opIndex = 0;
  const violate = async (inv, detail) => { const v = { op: opIndex, inv, detail: sanitize(detail) }; violations.push(v); await rec.log({ scenario, violation: v }); console.log(`VIOLATION ${inv}: ${v.detail}`); };
  for (const p of [A, B]) { await p.start(); await p.ensureAccount(); }
  const last = new Map([[A, null], [B, null]]);
  for (const p of [A, B]) { const w = await p.writeProgress(0); last.set(p, w.value); }
  // Background progress writer on the steady side. Reads and writes of the
  // steady side share one lock so a readback never races a write.
  let steady = A, active = B, writer = null, writes = 0, writeFails = 0, seq = 0;
  let chain = Promise.resolve();
  const exclusive = (fn) => { const run = chain.then(fn, fn); chain = run.catch(() => {}); return run; };
  const startWriter = () => {
    let stop = false;
    const loop = (async () => {
      while (!stop) {
        const n = ++seq;
        await exclusive(async () => {
          const w = await steady.writeProgress(`bg-${n}`).catch((e) => ({ ok: false, status: e.message }));
          writes++;
          if (!w.ok) { writeFails++; await violate('steady-progress-write', `${steady.label} write ${n} -> ${w.status}${w.reason ? ' ' + w.reason : ''} during ${ops.at(-1)?.op ?? 'setup'}`); }
          else last.set(steady, w.value);
        });
        await sleep(1500);
      }
    })();
    return { stop: async () => { stop = true; await loop; } };
  };
  async function checkSteady(context) { return exclusive(() => checkSteadyNow(context)); }
  async function checkSteadyNow(context) {
    const who = await steady.whoami().catch((e) => ({ status: e.message }));
    if (who.status !== 200 || who.username !== steady.username || who.unlocked !== true) await violate('steady-account', `${steady.label} after ${context}: ${who.status} ${who.username === active.username ? 'SAW OTHER ACCOUNT' : ''} unlocked=${who.unlocked}`);
    const pr = await steady.readProgress().catch(() => ({ status: 0 }));
    if (pr.status !== 200 || pr.value !== last.get(steady)) await violate('steady-progress-readback', `${steady.label} after ${context}: status ${pr.status} matches=${pr.value === last.get(steady)} foreign=${String(pr.value).includes('/' + active.label + '/')}`);
    const pids = await steady.pids();
    if (pids.gateway !== steadyPids.gateway || pids.workload !== steadyPids.workload) await violate('steady-process', `${steady.label} controller changed after ${context}`);
    const fp = await steady.fingerprint();
    for (const k of ['account.json', 'account-environment.json', 'account-owner.json', 'environment.json']) if (fp[k] !== steadyFp[k]) await violate('steady-files', `${steady.label} ${k} changed after ${context}`);
  }
  async function checkActive(context) {
    const who = await active.whoami();
    if (who.status !== 200 || who.username !== active.username || who.unlocked !== true) await violate('active-account', `${active.label} after ${context}: ${who.status} other=${who.username === steady.username} unlocked=${who.unlocked}`);
    const pr = await active.readProgress();
    if (pr.value !== last.get(active)) await violate('active-progress', `${active.label} after ${context}: kept=${pr.value === last.get(active)} foreign=${String(pr.value).includes('/' + steady.label + '/')}`);
  }
  async function crossCookies(context) {
    if (!active.cookie || !steady.cookie) return;
    const x = await active.request('account', undefined, { raw: true, cookie: steady.cookie });
    const y = await steady.request('account', undefined, { raw: true, cookie: active.cookie });
    if (x.status !== 401 || y.status !== 401) await violate('cross-cookie', `${context}: ${active.label} accepted other cookie=${x.status} / ${steady.label}=${y.status}`);
  }
  let steadyPids, steadyFp;
  const half = Math.ceil(switches / 2);
  for (let s = 1; s <= switches; s++) {
    if (s === 1 || s === half + 1) {
      if (writer) await writer.stop();
      if (s === half + 1) { [steady, active] = [active, steady]; await steady.unlock().catch(() => {}); }
      steadyPids = await steady.pids(); steadyFp = await steady.fingerprint();
      writer = startWriter();
    }
    // Random extra operations before the switch, to vary the order.
    const extras = r.int(0, 2);
    for (let e = 0; e < extras; e++) {
      const op = r.weighted([['crossCookie', 3], ['activeWrite', 3], ['wrongUnlock', 1], ['read', 2]]);
      opIndex++; ops.push({ s, op });
      try {
        if (op === 'crossCookie') await crossCookies(`switch ${s}`);
        if (op === 'activeWrite') { const w = await active.writeProgress(`fg-${s}-${e}`); if (w.ok) last.set(active, w.value); else await violate('active-write', `${active.label} ${w.status}${w.reason ? ' ' + w.reason : ''}`); }
        if (op === 'wrongUnlock') {
          await active.lock(); const t = now(); const res = await active.unlock('wrong-' + s); timings.wrongUnlock.push(now() - t);
          if (res.status === 200) await violate('wrong-password-accepted', `${active.label}`);
          await checkSteady('wrong password on the other account');
          await sleep(1100); await active.unlock();
        }
        if (op === 'read') await checkActive('read');
      } catch (error) { await violate('op-error', `${op}: ${error.message}`); }
    }
    // The switch: leave the active account and come back.
    const how = r.weighted([['lock', 5], ['close', 3], ['kill', 2]]);
    const gap = r.int(0, 600);
    opIndex++; ops.push({ s, op: how, gap });
    try {
      if (how === 'lock') {
        let t = now(); const l = await active.lock(); timings.lock.push(now() - t);
        if (l.status !== 200) await violate('lock', `${active.label} lock ${l.status}`);
        const blocked = await active.request('claude-accounts', undefined, { raw: true });
        if (blocked.status !== 423) await violate('locked-access', `${active.label} locked but claude-accounts ${blocked.status}`);
        await checkSteady(`lock ${active.label}`);
        await sleep(gap);
        t = now(); await active.unlock(); timings.unlock.push(now() - t);
      } else if (how === 'close') {
        const t = now(); const st = await active.stop();
        if (st.status !== 'prepared') await violate('close', `${active.label} prepare-update ${st.status}`);
        await checkSteady(`close ${active.label}`);
        await sleep(gap);
        await active.start(); await active.unlock(); timings.restart.push(now() - t);
      } else {
        const pids = await active.pids();
        const t = now();
        for (const pid of [pids.workload, pids.gateway]) if (pid) { try { process.kill(pid, 'SIGKILL'); } catch { /* already gone */ } }
        await sleep(gap + 300);
        await checkSteady(`kill ${active.label}`);
        await active.start(); await active.usable(); await active.unlock(); timings.killRecover.push(now() - t);
      }
      await checkActive(`${how} and return`);
      await crossCookies(`after ${how}`);
      await checkSteady(`${how} ${active.label} returned`);
    } catch (error) {
      await violate('switch-error', `${how} ${active.label}: ${error.message}`);
      try { await active.stop(); await active.start(); await active.unlock(); } catch (e2) { await violate('recover-error', e2.message); }
    }
    await rec.log({ scenario, switch: s, how, gap, active: active.label, violations: violations.length });
    if (s % 10 === 0) console.log(`[${label}] switch ${s}/${switches} violations=${violations.length} writes=${writes} writeFails=${writeFails}`);
  }
  await writer.stop();
  await stopQuietly(A, B);
  const left = await leftovers(sampler, prefixes, { graceMs: 8000 });
  await rm(h, { recursive: true, force: true }).catch(() => {});
  const byInv = {}; for (const v of violations) byInv[v.inv] = (byInv[v.inv] ?? 0) + 1;
  return {
    seed, planned: switches, completed: switches, violations: violations.length, violationsByInvariant: byInv, firstViolations: violations.slice(0, 15),
    backgroundWrites: writes, backgroundWriteFailures: writeFails,
    switchKinds: ops.filter((o) => ['lock', 'close', 'kill'].includes(o.op)).reduce((m, o) => ((m[o.op] = (m[o.op] ?? 0) + 1), m), {}),
    timings: Object.fromEntries(Object.entries(timings).map(([k, v]) => [k, stats(v)])),
    leftovers: left, replay: `node tests/r3-perf/harness.mjs ab --seed ${seed} --switches ${switches}`,
  };
}

// Abnormal exit: kill the controller(s) at random moments, including during
// startup and right after a write, then start again and check recovery.
async function kill(sampler) {
  const count = Number(args.count ?? 30);
  const seed = Number(args.seed ?? Date.now() % 1e9);
  const r = rng(seed);
  const h = await home();
  const p = await new Profile({ home: h, backend, label: 'K', kind: args.kind ?? 'main' }).prepare();
  await p.start(); await p.ensureAccount();
  let acked = (await p.writeProgress(0)).value;
  const rows = [];
  for (let i = 1; i <= count; i++) {
    const mode = r.weighted([['idle-both', 3], ['idle-gateway', 2], ['idle-workload', 2], ['after-write', 3], ['during-start', 3]]);
    const row = { i, mode, ok: false };
    try {
      if (mode === 'during-start') {
        await p.stop();
        const starting = p.start().catch((e) => e);
        await sleep(r.int(20, 400));
        const pids = await p.pids();
        for (const pid of [pids.workload, pids.gateway]) if (pid) { try { process.kill(pid, 'SIGKILL'); } catch { /* gone */ } }
        await starting;
      } else {
        if (mode === 'after-write') { const w = await p.writeProgress(`k-${i}`); if (w.ok) acked = w.value; }
        const pids = await p.pids();
        const targets = mode === 'idle-gateway' ? [pids.gateway] : mode === 'idle-workload' ? [pids.workload] : [pids.workload, pids.gateway];
        for (const pid of targets) if (pid) { try { process.kill(pid, 'SIGKILL'); } catch { /* gone */ } }
      }
      await sleep(r.int(0, 500));
      const t = now();
      let started = false, attempts = 0, lastError = '';
      while (!started && attempts < 3) { attempts++; try { await p.start(); started = true; } catch (e) { lastError = e.message; await sleep(1000); } }
      row.attempts = attempts;
      if (!started) throw new Error('could not start after kill: ' + lastError);
      const u = await p.usable(); row.usableMs = u.ms; row.reconnects = u.reconnects; row.errorResponses = u.sawErrors;
      await p.unlock();
      row.recoverMs = Math.round(now() - t);
      const who = await p.whoami(); if (who.username !== p.username || !who.unlocked) throw new Error('account not intact after kill');
      const pr = await p.readProgress(); row.kept = pr.value === acked; if (!row.kept) throw new Error('acknowledged progress lost after kill');
      // Exactly one gateway and one workload process for this profile.
      const names = (await sampler.snapshot()).filter((x) => !x.exited && prefixes.some((pre) => String(x.path).toLowerCase().startsWith(pre.toLowerCase())));
      row.appProcesses = names.length;
      row.ok = true;
    } catch (error) { row.error = sanitize(error.message); try { await p.stop(); await p.start(); await p.unlock(); } catch { /* next round */ } }
    rows.push(row); await rec.log({ scenario, ...row });
    console.log(`[${label}] kill ${i}/${count} ${mode} ${row.ok ? 'ok' : 'FAIL ' + row.error} recover=${row.recoverMs}ms reconnects=${row.reconnects} errors=${row.errorResponses} procs=${row.appProcesses}`);
  }
  await p.stop();
  const left = await leftovers(sampler, prefixes, { graceMs: 8000 });
  await rm(h, { recursive: true, force: true }).catch(() => {});
  const good = rows.filter((x) => x.ok);
  const byMode = {}; for (const x of rows) { const m = (byMode[x.mode] ??= { n: 0, ok: 0, reconnectNeeded: 0 }); m.n++; if (x.ok) m.ok++; if (x.reconnects) m.reconnectNeeded++; }
  return { seed, planned: count, completed: rows.length, passed: good.length, failed: rows.length - good.length, byMode, failures: rows.filter((x) => !x.ok).slice(0, 20), recoverMs: stats(good.map((x) => x.recoverMs)), retriesNeeded: good.filter((x) => x.attempts > 1).length, appProcesses: stats(good.map((x) => x.appProcesses)), leftovers: left };
}

// Long run: the workbench stays open with UI-like polling and a write per
// minute; resource use is sampled to look for growth.
async function soak(sampler) {
  const minutes = Number(args.minutes ?? 30);
  const h = await home();
  const p = await new Profile({ home: h, backend, label: 'S', kind: args.kind ?? 'main' }).prepare();
  await p.start(); await p.ensureAccount();
  const tracker = new Tracker(sampler, { prefixes, intervalMs: 10000 });
  const roles = await p.pids();
  tracker.watch = new Set([roles.gateway, roles.workload].filter(Boolean));
  tracker.begin();
  const t0 = now(); let polls = 0, pollFails = 0, writes = 0, writeFails = 0; const lat = [];
  let next = 0;
  while (now() - t0 < minutes * 60000) {
    for (const path of ['client/context', 'status', 'account']) {
      const t = now(); const res = await p.request(path, undefined, { raw: true }).catch(() => ({ status: 0 })); lat.push(now() - t); polls++; if (res.status !== 200) pollFails++;
    }
    if (now() - t0 > next) { next += 60000; const w = await p.writeProgress(`soak-${writes}`); writes++; if (!w.ok) writeFails++; }
    await sleep(5000);
  }
  const res = await tracker.end();
  const series = tracker.series.map((x) => [(x.t - t0) / 60000, x.concurrentKB]);
  const handles = tracker.series.map((x) => [(x.t - t0) / 60000, x.handles]);
  const threads = tracker.series.map((x) => [(x.t - t0) / 60000, x.threads]);
  const role = (pid, field) => tracker.series.filter((x) => x.watched?.[pid]).map((x) => [(x.t - t0) / 60000, x.watched[pid][field]]);
  const perRole = {};
  for (const [name, pid] of Object.entries(roles)) if (pid) perRole[name] = { rssStartKB: role(pid, 'rssKB')[0]?.[1], rssEndKB: role(pid, 'rssKB').at(-1)?.[1], rssSlopeKBPerMin: slope(role(pid, 'rssKB')), handlesSlopePerMin: slope(role(pid, 'handles').filter(([, v]) => v != null)), threadsSlopePerMin: slope(role(pid, 'threads').filter(([, v]) => v != null)) };
  const firstHalf = series.filter(([m]) => m < minutes / 2).map(([, v]) => v), secondHalf = series.filter(([m]) => m >= minutes / 2).map(([, v]) => v);
  const st = await p.stop();
  const left = await leftovers(sampler, prefixes, { graceMs: 8000 });
  const disk = await dirUsage(h);
  await rm(h, { recursive: true, force: true }).catch(() => {});
  const cpuPct = Math.round((res.cpuMs / (minutes * 60000)) * 1000) / 10;
  return { minutes, samples: res.samples, perRole, cpuMs: res.cpuMs, cpuPercentOfOneCore: cpuPct, rssKB: { start: series[0]?.[1], end: series.at(-1)?.[1], firstHalf: stats(firstHalf), secondHalf: stats(secondHalf) }, rssSlopeKBPerMin: slope(series), handlesSlopePerMin: slope(handles), threadsSlopePerMin: slope(threads), byName: res.byName, polls, pollFails, apiLatencyMs: stats(lat), writes, writeFails, stop: st.status, leftovers: left, disk };
}

const scenarios = { lifecycle, ab, kill, soak };
if (!scenarios[scenario]) { console.error('scenario: lifecycle | ab | kill | soak'); process.exit(2); }
await rec.init();
const sampler = await new Sampler().start();
const t0 = now();
let result, code = 0;
try { result = await scenarios[scenario](sampler); }
catch (error) { result = { fatal: sanitize(error.stack ?? error.message) }; code = 1; }
finally { sampler.stop(); }
const summary = { scenario, label, commit: process.env.HAVEN_COMMIT ?? null, packageSha256: process.env.HAVEN_PACKAGE_SHA256 ?? null, environment, environmentKind: process.env.HAVEN_ENV_KIND ?? 'local', durationMin: Math.round((now() - t0) / 600) / 100, result };
await writeJSON(join(out, `${tag}.json`), summary);
console.log(JSON.stringify(summary.result, null, 1).slice(0, 4000));
process.exit(code);
