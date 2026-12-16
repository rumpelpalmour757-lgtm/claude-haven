#!/usr/bin/env node
// Native window scenarios for the R3 harness (test branch only).
//   node gui.mjs win-smoke-loop --app <install dir> --count 100 --out <dir> --label <name>
//   node gui.mjs win-gui-ab     --app <install dir> --switches 100 --out ... --label ...
//   node gui.mjs win-kill       --app <install dir> --count 20 --out ... --label ...
//   node gui.mjs linux-smoke-loop --native /usr/lib/claude-cage/cage-desktop --backend /usr/lib/claude-cage/cage --prefix /usr/lib/claude-cage --count 100 --out ... --label ...
// Windows uses NativeCage.exe --smoke-test (open window, load the workbench,
// confirm the native bridge, stop the backend, close) with an isolated
// NATIVECAGE_CONFIG outside AppData, as the build acceptance does.
import { spawn } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { mkdir, mkdtemp, readFile, rm, stat } from 'node:fs/promises';
import { tmpdir, cpus, totalmem, release, platform, arch, homedir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { Profile } from './lib/backend.mjs';
import { Sampler, Tracker, leftovers, keysOf } from './lib/procs.mjs';
import { parseArgs, rng, stats, slope, dirUsage, sleep, now, Recorder, writeJSON, sanitize } from './lib/util.mjs';

const args = parseArgs(process.argv.slice(2));
const scenario = args._[0];
const out = resolve(String(args.out ?? 'r3-results'));
const label = String(args.label ?? 'target');
const tag = `${scenario}-${label}`;
const rec = new Recorder(join(out, `${tag}.jsonl`));
const work = String(args.work ?? process.env.RUNNER_TEMP ?? tmpdir());
const environment = { platform: platform(), arch: arch(), release: release(), cpus: cpus().length, cpuModel: cpus()[0]?.model, memGB: Math.round(totalmem() / 2 ** 30), runner: process.env.RUNNER_OS ? `${process.env.ImageOS ?? ''} ${process.env.ImageVersion ?? ''}`.trim() : 'local', node: process.version };
const cleanup = [];
const exists = async (p) => { try { await stat(p); return true; } catch { return false; } };
const kib = (x) => Math.round((x ?? 0) / 1024);

// Run the Windows window once in smoke mode and measure it.
async function winSmoke({ app, config, report, tracker, timeout = 180000, extraEnv = {} }) {
  const exe = join(app, 'NativeCage.exe');
  const gateway = join(dirname(config), 'desktop-entry', 'control.json');
  await rm(report, { force: true });
  const env = { ...process.env, NATIVECAGE_CONFIG: config, ...extraEnv };
  const t0 = now();
  const child = spawn(exe, ['--smoke-test', report], { env, cwd: app, stdio: 'ignore', windowsHide: false });
  tracker?.addRoot(child.pid);
  let upMs = null, downMs = null, polling = true;
  const poller = (async () => { while (polling) { const e = await exists(gateway); const t = now() - t0; if (e && upMs === null) upMs = t; if (!e && upMs !== null && downMs === null) downMs = t; await sleep(40); } })();
  const timer = setTimeout(() => { try { child.kill(); } catch { /* gone */ } }, timeout);
  const code = await new Promise((r) => child.on('exit', (c) => r(c)));
  clearTimeout(timer); polling = false; await poller;
  const wallMs = now() - t0;
  let rep = null;
  try { rep = JSON.parse(await readFile(report, 'utf8')); } catch { /* none */ }
  return { pid: child.pid, code, wallMs: Math.round(wallMs), backendUpMs: upMs && Math.round(upMs), backendDownMs: downMs && Math.round(downMs), success: rep?.success === true, bridge: rep?.nativeBridgeReady === true, phase: sanitize(rep?.phase ?? ''), prepareStatus: rep?.prepareStatus ?? null, errors: (rep?.errors ?? []).slice(0, 3).map(sanitize), webview: rep?.webviewVersion ?? null };
}

async function stopBackend(app, config) {
  const p = new Profile({ home: dirname(config), backend: join(app, 'resources', 'ncage.exe'), label: 'cleanup', inheritEnv: true });
  p.config = config; p.dir = dirname(config);
  return p.stop().catch(() => null);
}

async function winSmokeLoop(sampler) {
  const app = resolve(String(args.app));
  const count = Number(args.count ?? 100);
  const root = await mkdtemp(join(work, 'hv-gui-'));
  const config = join(root, 'profile', 'config.json');
  await mkdir(dirname(config), { recursive: true });
  const tracker = new Tracker(sampler, { prefixes: [app], intervalMs: Number(args.interval ?? 150) });
  const rows = []; let consecutive = 0;
  for (let i = 1; i <= count; i++) {
    tracker.begin();
    const row = { i, ...(await winSmoke({ app, config, report: join(root, `smoke-${i % 2}.json`), tracker })) };
    // The window must leave nothing behind: neither its backend nor WebView2.
    await sleep(1500);
    const res = await tracker.end();
    row.aliveAfterExit = res.aliveAtEnd;
    row.cpuMs = res.cpuMs; row.peakKB = res.peakConcurrentKB; row.processes = res.processes;
    row.byName = Object.fromEntries(Object.entries(res.byName).map(([k, v]) => [k, { n: v.count, cpuMs: v.cpuMs, peakKB: v.peakKB, handles: v.handles }]));
    row.ok = row.code === 0 && row.success && row.bridge && !row.aliveAfterExit.length;
    if (!row.ok) { consecutive++; await stopBackend(app, config); } else consecutive = 0;
    if (i === 1 || i % 10 === 0 || i === count) row.disk = await dirUsage(join(root, 'profile'));
    rows.push(row); await rec.log({ scenario, ...row });
    console.log(`[${label}] window ${i}/${count} ${row.ok ? 'ok' : 'FAIL'} exit=${row.code} phase=${row.phase} wall=${row.wallMs}ms backendUp=${row.backendUpMs}ms cpu=${row.cpuMs}ms peak=${kib(row.peakKB)}MiB left=${row.aliveAfterExit.join('|')}`);
    if (consecutive >= 5) { console.log('five consecutive failures, stopping'); break; }
  }
  const good = rows.filter((r) => r.ok);
  return {
    planned: count, completed: rows.length, passed: good.length, failed: rows.length - good.length,
    failures: rows.filter((r) => !r.ok).slice(0, 15).map((r) => ({ i: r.i, code: r.code, phase: r.phase, prepareStatus: r.prepareStatus, errors: r.errors, left: r.aliveAfterExit })),
    first: rows[0] && { wallMs: rows[0].wallMs, backendUpMs: rows[0].backendUpMs, cpuMs: rows[0].cpuMs, peakKB: rows[0].peakKB },
    warm: { wallMs: stats(good.slice(1).map((r) => r.wallMs)), backendUpMs: stats(good.slice(1).map((r) => r.backendUpMs)), cpuMs: stats(good.slice(1).map((r) => r.cpuMs)), peakKB: stats(good.slice(1).map((r) => r.peakKB)) },
    trend: { wallMsPerCycle: slope(good.map((r) => [r.i, r.wallMs])), peakKBPerCycle: slope(good.map((r) => [r.i, r.peakKB])), cpuMsPerCycle: slope(good.map((r) => [r.i, r.cpuMs])) },
    disk: rows.filter((r) => r.disk).map((r) => ({ i: r.i, ...r.disk })),
    webview: rows.find((r) => r.webview)?.webview ?? null,
  };
}

// A keeps a normal window open with a background progress task; B opens and
// closes its window repeatedly. Then the roles swap. Window A is the main
// profile in the first half and an independent account environment in the
// second (Windows allows only one independent environment window at a time).
async function winGuiAb(sampler) {
  const app = resolve(String(args.app));
  const switches = Number(args.switches ?? 100);
  const root = await mkdtemp(join(work, 'hv-ab-'));
  const backend = join(app, 'resources', 'ncage.exe');
  // The Windows window recognises an independent environment only under the
  // signed-in user's own %USERPROFILE%\.nativecage\a (a disposable runner
  // here); the harness removes that directory again at the end.
  const envHome = String(args.envhome ?? homedir());
  const main = await new Profile({ home: root, backend, label: 'Main', kind: 'main', inheritEnv: true }).prepare();
  const env = await new Profile({ home: envHome, backend, label: 'Env', kind: 'env', inheritEnv: true }).prepare();
  cleanup.push(env.dir);
  const violations = []; const steps = []; const steadyChildren = [];
  const violate = async (inv, detail) => { const v = { step: steps.length, inv, detail: sanitize(detail) }; violations.push(v); await rec.log({ scenario, violation: v }); console.log(`VIOLATION ${inv}: ${v.detail}`); };
  let writes = 0, writeFails = 0;
  const half = Math.ceil(switches / 2);
  const phases = [{ steady: main, active: env, count: half }, { steady: env, active: main, count: switches - half }];
  const tracker = new Tracker(sampler, { prefixes: [app], intervalMs: 500 });
  for (const phase of phases) {
    const { steady, active } = phase;
    // Open the steady window normally and let it stay open.
    const window = spawn(join(app, 'NativeCage.exe'), [], { env: { ...process.env, NATIVECAGE_CONFIG: steady.config }, cwd: app, stdio: 'ignore' });
    let gatewayUp = false; const t0 = now();
    while (now() - t0 < 120000) { if (await exists(join(steady.dir, 'desktop-entry', 'control.json'))) { gatewayUp = true; break; } await sleep(200); }
    if (!gatewayUp) { await violate('steady-window-start', `${steady.label} window backend did not start`); try { window.kill(); } catch { /* gone */ } continue; }
    await sleep(3000);
    await steady.start(); await steady.ensureAccount();
    let last = (await steady.writeProgress('start')).value;
    const steadyPids = await steady.pids(); const fp0 = await steady.fingerprint();
    const steadyKeys = await keysOf(sampler, [window.pid, steadyPids.gateway, steadyPids.workload].filter(Boolean));
    let stop = false; let chain = Promise.resolve();
    const exclusive = (fn) => { const r = chain.then(fn, fn); chain = r.catch(() => {}); return r; };
    const writer = (async () => { let n = 0; while (!stop) { await exclusive(async () => { const w = await steady.writeProgress(`bg-${++n}`).catch((e) => ({ ok: false, status: e.message })); writes++; if (w.ok) last = w.value; else { writeFails++; await violate('steady-progress-write', `${steady.label} ${w.status}${w.reason ? ' ' + w.reason : ''}`); } }); await sleep(1500); } })();
    const check = (context) => exclusive(async () => {
      const w = await sampler.window(window.pid);
      if (!w?.alive || !w.window || !w.responding) await violate('steady-window', `${steady.label} window after ${context}: alive=${w?.alive} window=${w?.window} responding=${w?.responding}`);
      const who = await steady.whoami().catch(() => ({ status: 0 }));
      if (who.status !== 200 || who.username !== steady.username || who.unlocked !== true) await violate('steady-account', `${steady.label} after ${context}: ${who.status} unlocked=${who.unlocked}`);
      const pr = await steady.readProgress().catch(() => ({ status: 0 }));
      if (pr.value !== last) await violate('steady-progress', `${steady.label} after ${context}: kept=${pr.value === last}`);
      const pids = await steady.pids();
      if (pids.gateway !== steadyPids.gateway || pids.workload !== steadyPids.workload) await violate('steady-process', `${steady.label} backend changed after ${context}`);
      const fp = await steady.fingerprint();
      for (const k of ['account.json', 'account-environment.json', 'environment.json', 'account-owner.json']) if (fp[k] !== fp0[k]) await violate('steady-files', `${steady.label} ${k} changed after ${context}`);
    });
    tracker.exclude = steadyKeys;
    for (let s = 1; s <= phase.count; s++) {
      tracker.begin();
      const r = await winSmoke({ app, config: active.config, report: join(root, `ab-${active.label}.json`), tracker });
      await sleep(1000);
      const res = await tracker.end();
      let whose = ''; let closedLeft = res.aliveAtEnd.length;
      if (res.aliveAtEnd.length) {
        // Say whose each leftover is and whether it leaves later, so a slow
        // exit and a process that never goes can be told apart. The check
        // itself stays at one second after the window closed. A process the
        // open (steady) window's backend started during this run is not the
        // closed window's; it is counted separately, and its growth over the
        // switches is a violation of its own.
        const ap = await active.pids(); const sp = await steady.pids();
        const known = (pid) => pid === ap.gateway ? `${active.label}-gateway` : pid === ap.workload ? `${active.label}-workload` : pid === sp.gateway ? `${steady.label}-gateway` : pid === sp.workload ? `${steady.label}-workload` : pid === window.pid ? `${steady.label}-window` : null;
        const left = [];
        for (const d of res.aliveDetail) left.push({ ...d, owner: known(d.pid) ?? 'other', parent: known(d.ppid) ?? 'other', args: await sampler.args(d.pid) });
        // Steady-side: started by the steady backend or window, directly or via another such leftover.
        const steadySide = new Set();
        for (let changed = true; changed;) { changed = false; for (const d of left) { if (steadySide.has(d.pid)) continue; const par = known(d.ppid); if ((par && par.startsWith(steady.label)) || steadySide.has(d.ppid)) { steadySide.add(d.pid); changed = true; } } }
        for (const d of left) d.side = steadySide.has(d.pid) ? 'steady' : 'closed-window';
        const tw = now(); const pending = new Set(left.filter((d) => d.side === 'closed-window').map((d) => d.pid));
        for (const d of left) if (d.side === 'steady' && !(await sampler.window(d.pid))?.alive) d.goneAfterMs = 1000;
        while (pending.size && now() - tw < 30000) { for (const pid of [...pending]) { const w = await sampler.window(pid); if (!w?.alive) { pending.delete(pid); const d = left.find((x) => x.pid === pid); d.goneAfterMs = Math.round(now() - tw) + 1000; } } if (pending.size) await sleep(500); }
        whose = ' whose=' + left.map((d) => `${d.name}[${d.args.join(' ')}]:${d.side}<-${d.parent}:${d.goneAfterMs ? `gone ${d.goneAfterMs}ms` : d.side === 'steady' ? 'alive' : 'alive 31s'}`).join('|');
        closedLeft = left.filter((d) => d.side === 'closed-window').length;
        steadyChildren.push({ steady: steady.label, s, alive: left.filter((d) => d.side === 'steady' && !d.goneAfterMs).length, args: left.filter((d) => d.side === 'steady').map((d) => `${d.name}[${d.args.join(' ')}]`) });
        await rec.log({ scenario, leftovers: left.map(({ pid, ppid, ...d }) => d) });
        if (closedLeft === 0) console.log(`[${label}] ${active.label} window run ${s}: closed window left nothing; steady side started${whose}`);
      } else steadyChildren.push({ steady: steady.label, s, alive: 0, args: [] });
      const ok = r.code === 0 && r.success && closedLeft === 0;
      steps.push({ steady: steady.label, active: active.label, s, ok, wallMs: r.wallMs });
      if (!ok) await violate('active-window', `${active.label} window run ${s}: exit=${r.code} phase=${r.phase} left=${res.aliveAtEnd.join('|')}${whose} errors=${r.errors.join(';')}`);
      await check(`${active.label} window ${s}`);
      await rec.log({ scenario, steady: steady.label, active: active.label, s, ok, wallMs: r.wallMs, code: r.code, phase: r.phase });
      if (s % 10 === 0) console.log(`[${label}] ${steady.label} steady, ${active.label} window ${s}/${phase.count} violations=${violations.length}`);
    }
    // Processes the steady backend started while the other window came and
    // went must not pile up over the switches.
    const series = steadyChildren.filter((x) => x.steady === steady.label).map((x) => x.alive);
    if (series.length >= 5 && series.at(-1) > series[0]) await violate('steady-process-growth', `${steady.label} backend kept ${series[0]} then ${series.at(-1)} extra processes over ${series.length} switches`);
    stop = true; await writer;
    // Close the steady window like the close button, then stop its backend.
    const closed = await sampler.window(window.pid, true);
    const tc = now();
    while (now() - tc < 20000 && (await sampler.window(window.pid))?.alive) await sleep(250);
    const stillOpen = (await sampler.window(window.pid))?.alive;
    steps.push({ closeSent: closed?.closeSent ?? null, windowExitedAfterClose: !stillOpen });
    if (stillOpen) { try { window.kill(); } catch { /* gone */ } }
    await steady.stop();
    tracker.exclude = new Set();
  }
  const left = await leftovers(sampler, [app], { graceMs: 8000 });
  const byInv = {}; for (const v of violations) byInv[v.inv] = (byInv[v.inv] ?? 0) + 1;
  const runs = steps.filter((x) => x.s);
  return { planned: switches, completed: runs.length, passed: runs.filter((x) => x.ok).length, failed: runs.filter((x) => !x.ok).length, violations: violations.length, violationsByInvariant: byInv, firstViolations: violations.slice(0, 15), backgroundWrites: writes, backgroundWriteFailures: writeFails, activeWindowMs: stats(runs.filter((x) => x.ok).map((x) => x.wallMs)), closeBehaviour: steps.filter((x) => 'closeSent' in x), leftovers: left, steadyStarted: { maxAlive: Math.max(0, ...steadyChildren.map((x) => x.alive)), kinds: [...new Set(steadyChildren.flatMap((x) => x.args))] } };
}

// Hard-kill the window at random points of its start, then open it again.
async function winKill(sampler) {
  const app = resolve(String(args.app));
  const count = Number(args.count ?? 20);
  const seed = Number(args.seed ?? Date.now() % 1e9); const r = rng(seed);
  const root = await mkdtemp(join(work, 'hv-kill-'));
  const config = join(root, 'profile', 'config.json'); await mkdir(dirname(config), { recursive: true });
  const rows = [];
  for (let i = 1; i <= count; i++) {
    const delay = r.int(200, 6000);
    const row = { i, delay };
    const child = spawn(join(app, 'NativeCage.exe'), [], { env: { ...process.env, NATIVECAGE_CONFIG: config }, cwd: app, stdio: 'ignore' });
    await sleep(delay);
    // Kill only the window process (not its tree), like a crash of the shell.
    try { process.kill(child.pid); } catch { /* exited */ }
    await sleep(r.int(0, 1500));
    const t = now();
    const next = await winSmoke({ app, config, report: join(root, 'after-kill.json') });
    row.recoverWallMs = Math.round(now() - t); row.code = next.code; row.success = next.success; row.phase = next.phase; row.errors = next.errors;
    await sleep(1500);
    // Any WebView2 or backend process left over from the killed window?
    row.left = await leftovers(sampler, [app], { graceMs: 2000 });
    row.ok = next.code === 0 && next.success;
    if (!row.ok) await stopBackend(app, config);
    rows.push(row); await rec.log({ scenario, ...row });
    console.log(`[${label}] kill window after ${delay}ms ${i}/${count}: next open ${row.ok ? 'ok' : 'FAIL'} exit=${row.code} phase=${row.phase} left=${row.left.join('|')}`);
  }
  await stopBackend(app, config);
  const good = rows.filter((x) => x.ok);
  return { seed, planned: count, completed: rows.length, passed: good.length, failed: rows.length - good.length, failures: rows.filter((x) => !x.ok).slice(0, 15), recoverWallMs: stats(good.map((x) => x.recoverWallMs)), leftoverRounds: rows.filter((x) => x.left.length).length };
}

// Linux: one isolated controller with a test account, then the WebKitGTK
// window in smoke mode N times (storage written in the first, checked after).
async function linuxSmokeLoop(sampler) {
  const native = resolve(String(args.native)), backend = resolve(String(args.backend));
  const prefixes = String(args.prefix ?? dirname(native)).split(',').map((p) => resolve(p));
  const count = Number(args.count ?? 100);
  const root = await mkdtemp(join(work, 'hv-lgui-'));
  const p = await new Profile({ home: root, backend, label: 'LinuxGUI', kind: 'main', inheritEnv: true, extraEnv: { CAGE_DESKTOP_OWNER_PID: String(process.pid) } }).prepare();
  await p.start(); await p.ensureAccount();
  const tracker = new Tracker(sampler, { prefixes, intervalMs: 150 });
  const report = join(root, 'smoke.json');
  const rows = []; let marker = '';
  const appProcs = async () => (await sampler.snapshot()).filter((x) => !x.exited && prefixes.some((pre) => (x.path ?? '').startsWith(pre))).length;
  for (let i = 1; i <= count; i++) {
    // The window stores a marker in one run and must find it in the next.
    const phase = i % 2 === 1 ? 'seed' : 'verify';
    if (phase === 'seed') marker = randomBytes(24).toString('hex');
    // A window may stop the backend when it closes; the next window would then
    // find a fresh backend with the account locked. Bring it back signed in
    // first and count how often that was needed, so it is reported, not hidden.
    const before = await p.whoami().catch(() => ({ status: 0 }));
    let restartedBefore = false;
    if (before.status !== 200 || before.unlocked !== true) { restartedBefore = true; await p.start(); await p.ensureAccount(); }
    // Processes alive before this window (the harness-owned backend) are not
    // the window's; anything new that stays after it closes is reported.
    tracker.exclude = new Set((await sampler.snapshot()).filter((x) => !x.exited).map((x) => x.key));
    tracker.begin();
    await rm(report, { force: true });
    const t0 = now();
    const child = spawn(native, ['--smoke-test', report], { env: { ...p.env(), CAGE_SMOKE_STORAGE_MARKER: marker, CAGE_SMOKE_STORAGE_PHASE: phase }, stdio: ['ignore', 'ignore', 'pipe'], detached: true });
    tracker.addRoot(child.pid);
    let stderr = ''; child.stderr.on('data', (d) => { stderr = (stderr + d).slice(-4000); });
    const timer = setTimeout(() => { try { process.kill(-child.pid, 'SIGKILL'); } catch { /* gone */ } }, 150000);
    const [code, signal] = await new Promise((r) => child.on('exit', (c, s) => r([c, s])));
    clearTimeout(timer);
    const wallMs = Math.round(now() - t0);
    let rep = null; try { rep = JSON.parse(await readFile(report, 'utf8')); } catch { /* none */ }
    await sleep(1000);
    const res = await tracker.end();
    const row = { i, phase, restartedBefore, backendBefore: before.status === 200 ? (before.unlocked ? 'unlocked' : 'locked') : 'down', code, signal, wallMs, success: rep?.success === true, storage: rep?.storageMarkerMatched === true, cpuMs: res.cpuMs, peakKB: res.peakConcurrentKB, processes: res.processes, newStaying: res.aliveAtEnd, appProcs: await appProcs(), byName: Object.fromEntries(Object.entries(res.byName).map(([k, v]) => [k, { n: v.count, cpuMs: v.cpuMs, peakKB: v.peakKB }])) };
    row.ok = code === 0 && row.success && row.storage;
    if (!row.ok) {
      row.stderr = sanitize(stderr.split('\n').filter((l) => l && !/a11y|AT-SPI|RealtimeKit|DRI3|accelerated rendering/.test(l)).slice(-6).join(' | '));
      // What the gateway says right after the failure, and its last events.
      const ctx = await p.api('client/context').catch((e) => ({ error: e.message }));
      row.after = { mode: ctx.mode ?? null, connection: ctx.connection?.state ?? null, message: sanitize(ctx.connection?.message ?? ctx.error ?? '') };
      row.events = await recentEvents(p.dir, t0);
    }
    if (i === 1 || i % 10 === 0 || i === count) row.disk = await dirUsage(join(root, 'profile'));
    rows.push(row); await rec.log({ scenario, ...row });
    console.log(`[${label}] window ${i}/${count} ${phase} ${row.ok ? 'ok' : 'FAIL'} backendBefore=${row.backendBefore} exit=${code}${signal ? ' signal=' + signal : ''} wall=${wallMs}ms cpu=${row.cpuMs}ms peak=${kib(row.peakKB)}MiB newStaying=${row.newStaying.join('|')} appProcs=${row.appProcs}${row.ok ? '' : ' ' + row.stderr + ' after=' + JSON.stringify(row.after)}`);
    if (!row.ok && row.events?.length) console.log('  events: ' + row.events.map((e) => `${e.level}/${e.source}: ${e.message}`).join(' || ').slice(0, 1500));
  }
  await p.stop();
  const left = await leftovers(sampler, prefixes, { graceMs: 8000 });
  const good = rows.filter((r) => r.ok);
  return {
    planned: count, completed: rows.length, passed: good.length, failed: rows.length - good.length,
    failures: rows.filter((r) => !r.ok).slice(0, 15).map((r) => ({ i: r.i, phase: r.phase, code: r.code, signal: r.signal, success: r.success, storage: r.storage, stderr: r.stderr, after: r.after, events: r.events })),
    first: rows[0] && { wallMs: rows[0].wallMs, cpuMs: rows[0].cpuMs, peakKB: rows[0].peakKB },
    warm: { wallMs: stats(good.slice(1).map((r) => r.wallMs)), cpuMs: stats(good.slice(1).map((r) => r.cpuMs)), peakKB: stats(good.slice(1).map((r) => r.peakKB)) },
    trend: { wallMsPerCycle: slope(good.map((r) => [r.i, r.wallMs])), peakKBPerCycle: slope(good.map((r) => [r.i, r.peakKB])), appProcsPerCycle: slope(rows.map((r) => [r.i, r.appProcs])) },
    windowsLeavingProcesses: rows.filter((r) => r.newStaying.length).map((r) => ({ i: r.i, names: r.newStaying })),
    backendNeededRestartBefore: rows.filter((r) => r.restartedBefore).map((r) => ({ i: r.i, phase: r.phase, found: r.backendBefore })),
    disk: rows.filter((r) => r.disk).map((r) => ({ i: r.i, ...r.disk })), leftoversAfterStop: left,
  };
}

// The last diagnostic events written since `since` (performance.now() based
// start converted to wall time), messages sanitized.
async function recentEvents(profileDir, since) {
  const startedAt = Date.now() - (now() - since) - 2000;
  const out = [];
  for (const dir of [join(profileDir, 'logs'), join(profileDir, 'desktop-entry', 'logs')]) {
    let text = '';
    try { text = await readFile(join(dir, 'events.jsonl'), 'utf8'); } catch { continue; }
    for (const line of text.trim().split('\n').slice(-60)) {
      try { const e = JSON.parse(line); if (Date.parse(e.time) >= startedAt) out.push({ dir: dir.endsWith(join('desktop-entry', 'logs')) ? 'gateway' : 'workbench', level: e.level, source: e.source, message: sanitize(String(e.message)).slice(0, 300) }); } catch { /* partial */ }
    }
  }
  return out.slice(-20);
}

const scenarios = { 'win-smoke-loop': winSmokeLoop, 'win-gui-ab': winGuiAb, 'win-kill': winKill, 'linux-smoke-loop': linuxSmokeLoop };
if (!scenarios[scenario]) { console.error('scenario: ' + Object.keys(scenarios).join(' | ')); process.exit(2); }
await rec.init();
const sampler = await new Sampler().start();
const t0 = now();
let result, code = 0;
try { result = await scenarios[scenario](sampler); }
catch (error) { result = { fatal: sanitize(error.stack ?? error.message) }; code = 1; }
finally { sampler.stop(); for (const d of cleanup) await rm(d, { recursive: true, force: true }).catch(() => {}); }
const summary = { scenario, label, commit: process.env.HAVEN_COMMIT ?? null, packageSha256: process.env.HAVEN_PACKAGE_SHA256 ?? null, environment, environmentKind: process.env.HAVEN_ENV_KIND ?? 'local', durationMin: Math.round((now() - t0) / 600) / 100, result };
await writeJSON(join(out, `${tag}.json`), summary);
console.log(JSON.stringify(summary.result, null, 1).slice(0, 4000));
process.exit(code);
