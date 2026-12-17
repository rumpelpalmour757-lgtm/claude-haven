#!/usr/bin/env node
// Run every scenario for every version on this one machine, interleaved
// (A B B A, or A A for a single version, which doubles as a noise check), so
// before/after numbers come from the same device under the same load.
//   node suite.mjs --platform linux|windows-2025|windows-2022|macos-arm64|macos-amd64 --packages <dir> --out <dir> [--scale small|full] [--only a,b]
import { spawn, spawnSync } from 'node:child_process';
import { mkdir, readFile, readdir, rm, stat } from 'node:fs/promises';
import { join, resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseArgs, dirUsage, now, sleep, writeJSON } from './lib/util.mjs';

const args = parseArgs(process.argv.slice(2));
const here = dirname(fileURLToPath(import.meta.url));
const platform = String(args.platform);
const family = platform.startsWith('windows') ? 'windows' : platform.startsWith('macos') ? 'macos' : 'linux';
const packages = JSON.parse(await readFile(join(resolve(String(args.packages)), 'packages.json'), 'utf8'));
const out = resolve(String(args.out ?? 'r3-results'));
const scale = args.scale && args.scale !== 'plan' ? String(args.scale) : String(packages.scale ?? 'small');
const only = args.only ? String(args.only).split(',').filter(Boolean) : null;
const temp = process.env.RUNNER_TEMP ?? '/tmp';
const counts = {
  small: { lifecycle: 6, ab: 6, kill: 6, soak: 2, 'win-smoke-loop': 6, 'win-gui-ab': 4, 'win-kill': 4, 'linux-smoke-loop': 6, 'ui-chromium': 30, 'ui-webview2': 30 },
  full: { lifecycle: 100, ab: 100, kill: 30, soak: 30, 'win-smoke-loop': 100, 'win-gui-ab': 100, 'win-kill': 20, 'linux-smoke-loop': 100, 'ui-chromium': 300, 'ui-webview2': 300 },
}[scale];
const pw = process.env.R3_PW ? resolve(process.env.R3_PW) : null;
const scenarios = { linux: ['lifecycle', 'ab', 'kill', 'linux-smoke-loop', 'ui-chromium', 'soak'], windows: ['lifecycle', 'ab', 'kill', 'win-smoke-loop', 'win-gui-ab', 'win-kill', 'ui-webview2', 'soak'], macos: ['lifecycle', 'ab', 'kill', 'ui-chromium', 'soak'] }[family].filter((s) => pw || !s.startsWith('ui-')).filter((s) => !only || only.includes(s));
const versions = packages.versions.filter((v) => v.package && !v.error);
const order = versions.length === 1 ? [[versions[0], 1], [versions[0], 2]] : versions.length === 2 ? [[versions[0], 1], [versions[1], 1], [versions[1], 2], [versions[0], 2]] : versions.flatMap((v) => [[v, 1]]);
const chunks = versions.length <= 2 ? 2 : 1;
const log = []; const installs = [];

function exec(cmd, argv, opts = {}) {
  return new Promise((r) => {
    const t = now();
    const child = spawn(cmd, argv, { stdio: 'inherit', ...opts });
    child.on('exit', (code) => r({ code, ms: Math.round(now() - t) }));
    child.on('error', (e) => r({ code: -1, ms: Math.round(now() - t), error: e.message }));
  });
}
const gone = async (p) => { try { await stat(p); return false; } catch { return true; } };

// Install one version and say where its binaries are.
async function install(v) {
  const rec = { label: v.label, family };
  if (family === 'linux') {
    const r = await exec('sudo', ['dpkg', '-i', v.package.path]);
    Object.assign(rec, { installCode: r.code, installMs: r.ms, size: await dirUsage('/usr/lib/<wsl-user>-cage') });
    installs.push(rec);
    return { backend: '/usr/lib/<wsl-user>-cage/cage', native: '/usr/lib/<wsl-user>-cage/cage-desktop', prefix: '/usr/lib/<wsl-user>-cage', ok: r.code === 0 };
  }
  if (family === 'windows') {
    const target = join(temp, 'hv-app');
    if (!(await gone(join(target, 'Uninstall.exe')))) await uninstall(target, rec);
    const diag = join(temp, `hv-install-${v.label}.json`);
    const line = ['/S', `/DIAGNOSTICS="${diag}"`, `/D=${target}`].join(' ');
    const r = await exec(`"${v.package.path}"`, [line], { shell: true, windowsVerbatimArguments: true });
    Object.assign(rec, { installCode: r.code, installMs: r.ms, size: await dirUsage(target).catch(() => null) });
    installs.push(rec);
    return { backend: join(target, 'resources', 'ncage.exe'), app: target, prefix: target, ok: r.code === 0 };
  }
  const target = join(temp, `hv-${v.label}`);
  await rm(target, { recursive: true, force: true }); await mkdir(target, { recursive: true });
  const r = await exec('tar', ['-xzf', v.package.path, '-C', target]);
  const app = (await readdir(target)).find((n) => n.endsWith('.app'));
  Object.assign(rec, { installCode: r.code, installMs: r.ms, size: await dirUsage(target) });
  installs.push(rec);
  return { backend: join(target, app ?? 'Cage.app', 'Contents', 'Resources', 'cage'), prefix: join(target, app ?? 'Cage.app'), ok: r.code === 0 && !!app };
}

async function uninstall(target, rec) {
  const r = await exec(`"${join(target, 'Uninstall.exe')}"`, ['/S'], { shell: true, windowsVerbatimArguments: true });
  const t = now();
  while (!(await gone(target)) && now() - t < 120000) await sleep(250);
  Object.assign(rec, { uninstallCode: r.code, uninstallMs: Math.round(now() - t + r.ms), uninstallLeftDir: !(await gone(target)) });
}

function invocation(scenario, where, label) {
  const n = counts[scenario];
  const per = scenario === 'soak' ? n : Math.max(1, Math.round(n / chunks));
  const common = ['--out', out, '--label', label, '--work', temp];
  const seed = String(1000 + log.length);
  switch (scenario) {
    case 'lifecycle': return ['harness.mjs', 'lifecycle', '--backend', where.backend, '--prefix', where.prefix, '--count', String(per), ...common];
    case 'ab': return ['harness.mjs', 'ab', '--backend', where.backend, '--prefix', where.prefix, '--switches', String(per), '--seed', seed, ...common];
    case 'kill': return ['harness.mjs', 'kill', '--backend', where.backend, '--prefix', where.prefix, '--count', String(per), '--seed', seed, ...common];
    case 'soak': return ['harness.mjs', 'soak', '--backend', where.backend, '--prefix', where.prefix, '--minutes', String(per), ...common];
    case 'win-smoke-loop': return ['gui.mjs', 'win-smoke-loop', '--app', where.app, '--count', String(per), ...common];
    case 'win-gui-ab': return ['gui.mjs', 'win-gui-ab', '--app', where.app, '--switches', String(per), ...common];
    case 'win-kill': return ['gui.mjs', 'win-kill', '--app', where.app, '--count', String(per), '--seed', seed, ...common];
    case 'ui-chromium': return ['ui-latency.mjs', 'chromium', '--backend', where.backend, '--prefix', where.prefix, '--rounds', String(per), '--seed', seed, '--pw', pw, ...common];
    case 'ui-webview2': return ['ui-latency.mjs', 'webview2', '--app', where.app, '--rounds', String(per), '--seed', seed, '--pw', pw, ...common];
    case 'linux-smoke-loop': return ['gui.mjs', 'linux-smoke-loop', '--native', where.native, '--backend', where.backend, '--prefix', where.prefix, '--count', String(per), ...common];
  }
}

await mkdir(out, { recursive: true });
const t0 = now();
for (const [v, chunk] of order) {
  const where = await install(v);
  if (!where.ok) { log.push({ version: v.label, chunk, scenario: 'install', code: 'failed' }); continue; }
  const env = { ...process.env, HAVEN_COMMIT: v.commit, HAVEN_PACKAGE_SHA256: v.package.sha256, HAVEN_ENV_KIND: `cloud ${platform} (GitHub-hosted runner)` };
  for (const scenario of scenarios) {
    if (scenario === 'soak' && chunk !== 1) continue;
    const label = `${v.label}-c${chunk}`;
    console.log(`\n=== ${scenario} ${label} (${scale}) ===`);
    const r = await exec(process.execPath, invocation(scenario, where, label), { cwd: here, env, timeout: (counts.soak + 60) * 60000 });
    log.push({ version: v.label, chunk, scenario, code: r.code, minutes: Math.round(r.ms / 600) / 100 });
  }
}
if (family === 'windows') { const rec = { label: 'final', family }; await uninstall(join(temp, 'hv-app'), rec); installs.push(rec); }
await writeJSON(join(out, `suite-${platform}.json`), { platform, family, scale, counts, order: order.map(([v, c]) => `${v.label}-c${c}`), packages: packages.versions.map((v) => ({ label: v.label, commit: v.commit, run: v.run, file: v.package?.file, sha256: v.package?.sha256, sumsMatch: v.sumsMatch, error: v.error })), installs, runs: log, minutes: Math.round((now() - t0) / 600) / 100 });
console.log(JSON.stringify(log));
process.exit(log.some((x) => x.code !== 0) ? 1 : 0);
