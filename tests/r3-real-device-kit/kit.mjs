#!/usr/bin/env node
// Haven R3 real-device verification kit (test-only, not product code).
//
// Runs by hand on an authorised, dedicated Windows 11 PC or Mac (Apple
// Silicon or Intel), or on a fresh local OS user created only for this test.
// It covers the seven items of the R3 real-device request:
//   双账户互不影响, 文件归属, 链接归属, 休眠唤醒, 后台任务, 日志占用, 数据保留
// What can be measured is automated. What only a person can see is asked and
// recorded as "人工确认" (or FAIL when the person reports the wrong outcome),
// never as an automatic pass. Anything not run is SKIP with a reason.
//
// Safety: fictional accounts ("Fictional <label>", random passwords that are
// never printed), every profile under a disposable HOME/USERPROFILE/
// LOCALAPPDATA/APPDATA, the package installed into a temporary folder and
// removed at the end. It stops before doing anything if it finds real Haven
// data in the default per-user locations (unless --dedicated-test-device),
// never reads or copies those locations, and only talks to 127.0.0.1.
//
// Usage (see README.md):
//   node kit.mjs --package <installer> [--older-package <installer>]
//                [--manifest manifest.json] [--expect-sha256 <hex>] [--commit <40 hex>]
//                [--older-expect-sha256 <hex>] [--older-commit <40 hex>]
//                [--out <dir>] [--switches 30] [--gui-switches 10] [--seed N]
//                [--sleep manual|auto|skip] [--sleep-wait-min 20]
//                [--device-kind physical|vm] [--dedicated-test-device]
//                [--with-vm] [--no-windows] [--cloud-smoke] [--kit-commit <hex>]
//                [--allow-modified-kit]
// Kit developers only: --dev-self-test --dev-backend <backend binary> runs the
// stages against a bare backend (any OS, Linux included) to check the kit's own
// code. Its result is labelled DEV-SELFTEST and is never an acceptance result.
import { spawn, execFile } from 'node:child_process';
import { createHash, randomBytes } from 'node:crypto';
import { createReadStream } from 'node:fs';
import { appendFile, mkdir, mkdtemp, readFile, readdir, realpath, rm, rmdir, stat, utimes, writeFile, lstat } from 'node:fs/promises';
import { arch, cpus, homedir, hostname, platform, release, tmpdir, totalmem, userInfo } from 'node:os';
import { basename, dirname, join, relative, resolve, sep } from 'node:path';
import { performance } from 'node:perf_hooks';
import { createInterface } from 'node:readline';
import { fileURLToPath } from 'node:url';
import { Profile } from './perf/lib/backend.mjs';
import { parseArgs, sleep } from './perf/lib/util.mjs';
import { readZip } from './lib/zip.mjs';

const KIT_VERSION = 1;
const KIT = dirname(fileURLToPath(import.meta.url));
const args = parseArgs(process.argv.slice(2));
const OS = platform();
const family = OS === 'win32' ? 'windows' : OS === 'darwin' ? 'macos' : 'other';
const cloud = args['cloud-smoke'] === true;
const dev = args['dev-self-test'] === true && typeof args['dev-backend'] === 'string';
const startedAt = new Date();
const stamp = startedAt.toISOString().replace(/[:.]/g, '-');
const out = resolve(String(args.out ?? join(process.cwd(), `haven-r3-kit-${stamp}`)));
const logFile = join(out, 'kit.log');
const HOME = homedir();
const USER = (() => { try { return userInfo().username; } catch { return ''; } })();
const HOST = hostname();
const num = (v, d) => (v === undefined || v === true ? d : Number(v));
const switches = num(args.switches, cloud ? 6 : 30);
const guiSwitches = num(args['gui-switches'], cloud ? 3 : 10);
const seed = num(args.seed, Date.now() % 1e9);
const sleepMode = cloud || dev ? 'skip' : String(args.sleep ?? 'manual');
const UNATTENDED = cloud ? '未测（云端无人值守）' : '未测（无人值守，无法人工确认）';
let work = null; // disposable root for homes and the install
let workReal = null; // the same folder as the OS resolves it (/private/var/... on macOS)
const installedPrefixes = new Set(); // Windows installs to uninstall at the end

// ---------------------------------------------------------------- output --
const esc = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
function clean(text) {
  let t = String(text ?? '');
  const reps = [];
  if (workReal && workReal !== work) reps.push([workReal, '<WORK>']);
  if (work) reps.push([work, '<WORK>']);
  reps.push([out, '<OUT>'], [HOME, '<HOME>']);
  for (const [from, to] of reps) if (from && from.length > 2) t = t.replace(new RegExp(esc(from), OS === 'win32' ? 'gi' : 'g'), to);
  if (USER.length >= 3) t = t.replace(new RegExp(`(?<![A-Za-z0-9])${esc(USER)}(?![A-Za-z0-9])`, 'gi'), '<USER>');
  if (HOST.length >= 3) t = t.replace(new RegExp(esc(HOST), 'gi'), '<HOST>');
  t = t.replace(/#[A-Za-z0-9_\-]{8,}/g, '#[redacted]')
    .replace(/([?&](?:token|key|code|session|sig|ticket)[^=]*=)[^&\s"']+/gi, '$1[redacted]')
    .replace(/(cookie|token|password|secret|authorization|ticket)("?\s*[:=]\s*"?)[^\s",}]+/gi, '$1$2[redacted]')
    .replace(/[A-Za-z]:\\Users\\[^\\\s"<]+/g, 'C:\\Users\\<USER>')
    .replace(/\/home\/[^/\s"<]+/g, '/home/<USER>')
    .replace(/\/Users\/[^/\s"<]+/g, '/Users/<USER>');
  return t;
}
const cleanDeep = (v) => (typeof v === 'string' ? clean(v) : Array.isArray(v) ? v.map(cleanDeep) : v && typeof v === 'object' ? Object.fromEntries(Object.entries(v).map(([k, x]) => [k, cleanDeep(x)])) : v);
async function log(message, data) {
  const line = `[${new Date().toISOString()}] ${clean(message)}${data === undefined ? '' : ' ' + JSON.stringify(cleanDeep(data))}`;
  console.log(line);
  await appendFile(logFile, line + '\n').catch(() => {});
}

const ITEMS = [
  ['dual-account', '双账户互不影响'], ['file-ownership', '文件归属'], ['link-ownership', '链接归属'],
  ['sleep-wake', '休眠唤醒'], ['background', '后台任务'], ['log-hold', '日志占用'], ['data-retention', '数据保留'],
];
const items = Object.fromEntries(ITEMS.map(([id, title]) => [id, { title, checks: [] }]));
const preflight = [];
const limits = [];
const needsReview = [];
const summary = { kit: { version: KIT_VERSION }, startedAt: startedAt.toISOString() };

// status: PASS | FAIL | SKIP | ERROR | MANUAL (人工确认: a person saw the expected outcome)
async function check(item, id, status, detail, extra = {}) {
  items[item].checks.push(cleanDeep({ id, status, kind: extra.manual ? '人工确认' : status === 'SKIP' ? '未测' : '自动', detail, ...extra }));
  await log(`${status.padEnd(6)} ${item}/${id}: ${detail}`);
}
async function pre(id, status, detail, extra = {}) {
  preflight.push(cleanDeep({ id, status, detail, ...extra }));
  await log(`${status.padEnd(6)} preflight/${id}: ${detail}`);
}

// ---------------------------------------------------------------- prompts --
let rl = null;
function prompt(text) {
  rl ??= createInterface({ input: process.stdin, output: process.stdout });
  return new Promise((r) => rl.question(text, (a) => r(a)));
}
async function ask(question, options) {
  if (cloud || dev || !process.stdin.isTTY) { await log(`[prompt skipped] ${question} -> ${UNATTENDED}`); return { answer: UNATTENDED, index: -1, unattended: true }; }
  console.log('\n' + question);
  options.forEach((o, i) => console.log(`  ${i + 1}. ${o}`));
  for (;;) {
    const a = (await prompt('请输入序号后按回车: ')).trim();
    const i = Number(a) - 1;
    if (Number.isInteger(i) && i >= 0 && i < options.length) { await log(`[prompt] ${question} -> ${options[i]}`); return { answer: options[i], index: i }; }
  }
}
async function pause(text) {
  if (cloud || dev || !process.stdin.isTTY) { await log(`[pause skipped] ${text}`); return false; }
  console.log('\n' + text);
  await prompt('完成后按回车继续: ');
  return true;
}

// ---------------------------------------------------------------- helpers --
const exists = async (p) => { try { await lstat(p); return true; } catch { return false; } };
const nonce = () => randomBytes(6).toString('hex');
async function sha256File(path) {
  const h = createHash('sha256');
  await new Promise((res, rej) => createReadStream(path).on('data', (d) => h.update(d)).on('end', res).on('error', rej));
  return h.digest('hex');
}
function exec(file, argv, { env, timeout = 120000, shell = false, input } = {}) {
  return new Promise((resolveExec) => {
    const t = performance.now();
    const child = spawn(file, argv, { env: env ?? process.env, shell, windowsVerbatimArguments: shell, windowsHide: true, stdio: [input === undefined ? 'ignore' : 'pipe', 'pipe', 'pipe'] });
    let so = '', se = '';
    child.stdout.on('data', (d) => { so = (so + d).slice(-(4 << 20)); });
    child.stderr.on('data', (d) => { se = (se + d).slice(-65536); });
    if (input !== undefined) child.stdin.end(input);
    const timer = setTimeout(() => { try { child.kill('SIGKILL'); } catch { /* gone */ } }, timeout);
    child.on('error', (e) => { clearTimeout(timer); resolveExec({ code: -1, out: so, err: String(e.message), ms: Math.round(performance.now() - t) }); });
    child.on('close', (code) => { clearTimeout(timer); resolveExec({ code, out: so, err: se, ms: Math.round(performance.now() - t) }); });
  });
}
const ps = (script, opts = {}) => exec('powershell.exe', ['-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-Command', script], opts);
async function walk(dir, limit = 20000) {
  const files = [];
  async function go(d) {
    let entries; try { entries = await readdir(d, { withFileTypes: true }); } catch { return; }
    for (const e of entries) {
      if (files.length >= limit) return;
      const p = join(d, e.name);
      if (e.isDirectory()) await go(p); else if (e.isFile()) files.push(p);
    }
  }
  await go(dir);
  return files;
}
// Which of the given strings occur in which files under dir (files <= 32 MiB).
async function grepTree(dir, needles) {
  const hits = Object.fromEntries(needles.map((n) => [n, []]));
  for (const f of await walk(dir)) {
    try {
      const s = await stat(f); if (s.size > 32 << 20) continue;
      const text = (await readFile(f)).toString('latin1');
      for (const n of needles) if (text.includes(n)) hits[n].push(relative(dir, f).split(sep).join('/'));
    } catch { /* unreadable or gone */ }
  }
  return hits;
}
// Serialise every request to one profile, so a readback never races a write.
const locks = new Map();
function exclusive(p, fn) { const prev = locks.get(p) ?? Promise.resolve(); const run = prev.then(fn, fn); locks.set(p, run.catch(() => {})); return run; }
async function postMarker(p, message) {
  return p.request('diagnostics/events', { source: 'frontend', level: 'info', message }, { raw: true }).catch((e) => ({ status: 0, error: e.message }));
}
async function killProfile(p) {
  const pids = await p.pids();
  for (const pid of [pids.workload, pids.gateway]) if (pid) { try { process.kill(pid, 'SIGKILL'); } catch { /* already gone */ } }
  return pids;
}
async function stopQuietly(...ps_) { for (const p of ps_) { try { if (p?.cookie || p?.origin) await p.stop(); } catch { /* best effort */ } } }

// A stand-in background job: writes a numbered progress value every interval.
class Writer {
  constructor(p, tag, interval = 2000) { Object.assign(this, { p, tag, interval }); this.n = 0; this.lastAck = null; this.inFlight = null; this.acks = []; this.fails = []; this.stopFlag = false; }
  start() {
    this.loop = (async () => {
      while (!this.stopFlag) {
        const n = ++this.n;
        await exclusive(this.p, async () => {
          this.inFlight = `https://example.org/${encodeURIComponent(this.p.label)}/progress/${this.tag}-${n}`;
          const w = await this.p.writeProgress(`${this.tag}-${n}`).catch((e) => ({ ok: false, status: String(e.message) }));
          if (w.ok) { this.lastAck = w.value; this.acks.push({ n, t: Date.now() }); } else this.fails.push({ n, t: Date.now(), status: String(w.status), reason: w.reason });
          this.inFlight = null;
        });
        await sleep(this.interval);
      }
    })();
    return this;
  }
  async stop() { this.stopFlag = true; await this.loop; }
}

// ------------------------------------------------------------- preflight --
async function verifyKit() {
  let sums;
  try { sums = await readFile(join(KIT, 'SHA256SUMS'), 'utf8'); } catch { await pre('kit-files', 'ERROR', 'SHA256SUMS 不在测试包里'); return false; }
  const bad = [];
  let n = 0;
  for (const line of sums.split('\n').map((l) => l.trim()).filter(Boolean)) {
    const [hex, name] = [line.slice(0, 64), line.slice(64).trim().replace(/^\*/, '')];
    n++;
    try { if ((await sha256File(join(KIT, ...name.split('/')))) !== hex) bad.push(name); } catch { bad.push(name + ' (missing)'); }
  }
  summary.kit.sumsSha256 = createHash('sha256').update(sums).digest('hex');
  summary.kit.files = n;
  if (bad.length && args['allow-modified-kit'] !== true) { await pre('kit-files', 'FAIL', `测试包文件与 SHA256SUMS 不符: ${bad.join(', ')}（用 --allow-modified-kit 才能继续，结果会注明）`); return false; }
  await pre('kit-files', bad.length ? 'ERROR' : 'PASS', bad.length ? `测试包被改动过，按 --allow-modified-kit 继续: ${bad.join(', ')}` : `${n} 个文件与 SHA256SUMS 一致`);
  return true;
}

async function kitCommit() {
  if (typeof args['kit-commit'] === 'string') return { commit: args['kit-commit'], source: 'argument' };
  const r = await exec('git', ['-C', KIT, 'rev-parse', 'HEAD'], { timeout: 10000 });
  if (r.code === 0 && /^[0-9a-f]{40}$/.test(r.out.trim())) {
    const dirty = await exec('git', ['-C', KIT, 'status', '--porcelain', '--', '.'], { timeout: 10000 });
    return { commit: r.out.trim(), source: 'git', dirty: dirty.out.trim().length > 0 };
  }
  return { commit: null, source: 'none (copied kit; the SHA256SUMS digest identifies it)' };
}

async function osInfo() {
  const info = { platform: OS, arch: arch(), release: release(), node: process.version, cpus: cpus().length, cpu: cpus()[0]?.model ?? null, memGB: Math.round(totalmem() / 2 ** 30) };
  if (family === 'windows') {
    const r = await ps("$o=Get-CimInstance Win32_OperatingSystem; $c=Get-CimInstance Win32_ComputerSystem; $r=Get-ItemProperty 'HKLM:\\SOFTWARE\\Microsoft\\Windows NT\\CurrentVersion'; [pscustomobject]@{caption=$o.Caption; version=$o.Version; build=$o.BuildNumber; ubr=$r.UBR; displayVersion=$r.DisplayVersion; productType=$o.ProductType; osArch=$o.OSArchitecture; manufacturer=$c.Manufacturer; model=$c.Model; hypervisorPresent=$c.HypervisorPresent} | ConvertTo-Json -Compress", { timeout: 60000 });
    try { Object.assign(info, JSON.parse(r.out)); } catch { info.error = 'Win32_OperatingSystem 读取失败'; }
    const build = Number(info.build);
    info.name = info.caption ?? 'Windows';
    if (info.productType === 1 && build >= 22000) info.row = 'Windows 11';
    else if (info.productType === 3 && build === 20348) info.row = 'Windows Server 2022';
    else if (info.productType === 3 && build >= 26100) info.row = 'Windows Server 2025';
    else info.row = `Windows (其他: ${info.caption ?? '?'} build ${info.build ?? '?'})`;
    info.virtualizationHints = { manufacturer: info.manufacturer ?? null, model: info.model ?? null, hypervisorPresent: info.hypervisorPresent ?? null, note: '开启 VBS 的物理 Windows 11 也会报告 hypervisorPresent=true；以型号和厂商为主要参考' };
  } else if (family === 'macos') {
    const q = async (f, a) => (await exec(f, a, { timeout: 15000 })).out.trim();
    info.name = await q('/usr/bin/sw_vers', ['-productName']);
    info.version = await q('/usr/bin/sw_vers', ['-productVersion']);
    info.build = await q('/usr/bin/sw_vers', ['-buildVersion']);
    info.machine = await q('/usr/bin/uname', ['-m']);
    info.cpu = await q('/usr/sbin/sysctl', ['-n', 'machdep.cpu.brand_string']) || info.cpu;
    info.model = await q('/usr/sbin/sysctl', ['-n', 'hw.model']);
    const optionalArm = await q('/usr/sbin/sysctl', ['-n', 'hw.optional.arm64']);
    const translated = await q('/usr/sbin/sysctl', ['-n', 'sysctl.proc_translated']);
    const vmm = await q('/usr/sbin/sysctl', ['-n', 'kern.hv_vmm_present']);
    info.appleSilicon = optionalArm === '1';
    info.nodeUnderRosetta = translated === '1';
    info.row = info.appleSilicon ? 'macOS Apple Silicon' : 'macOS Intel';
    info.virtualizationHints = { model: info.model, hvVmmPresent: vmm === '1' };
  } else {
    info.name = OS; info.row = `unsupported (${OS})`;
  }
  return info;
}

// Default per-user locations of a real Haven installation. Only existence is
// checked; nothing in them is opened, read or copied.
async function realDataCheck() {
  const found = [];
  const registered = [];
  const candidates = [join(HOME, '.nativecage'), join(HOME, '.agent-vm'), join(HOME, '.cage-run')];
  if (family === 'windows') {
    candidates.push(join(process.env.LOCALAPPDATA ?? join(HOME, 'AppData', 'Local'), 'Programs', 'NativeCage'));
    const r = await exec('reg.exe', ['query', 'HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\NativeCage'], { timeout: 15000 });
    if (r.code === 0) registered.push('HKCU\\...\\Uninstall\\NativeCage');
  } else if (family === 'macos') {
    candidates.push(join(HOME, '.nativecage-intel-test'), '/Applications/Cage.app', join(HOME, 'Applications', 'Cage.app'));
    for (const lib of ['WebKit', 'Caches', 'HTTPStorages', 'Application Support']) {
      try { for (const n of await readdir(join(HOME, 'Library', lib))) if (n.startsWith('io.github.rumpelpalmour757.nativecage')) found.push(`~/Library/${lib}/${n}`); } catch { /* none */ }
    }
  }
  for (const c of candidates) if (await exists(c)) found.push(c);
  return { found, registered };
}

// The expected package list. Each entry: {commit, run, platform, artifact, file, sha256, source}.
async function loadManifest() {
  const file = resolve(String(args.manifest ?? join(KIT, 'manifest.json')));
  const m = JSON.parse(await readFile(file, 'utf8'));
  return { file, packages: m.packages ?? [] };
}

const packagePattern = { windows: /^NativeCage-.*-windows-amd64-setup-unsigned\.exe$/, macos: /^Cage-.*-macos-(arm64|amd64)-test\.tar\.gz$/ };
async function identifyPackage(which, path, expectSha, expectCommit, manifest) {
  const file = resolve(String(path));
  if (!(await exists(file))) { await pre(`${which}-package`, 'FAIL', `找不到安装包 ${file}`); return null; }
  if (!packagePattern[family]?.test(basename(file))) { await pre(`${which}-package`, 'FAIL', `${basename(file)} 不是 ${family} 的测试安装包`); return null; }
  const sha256 = await sha256File(file);
  const entry = manifest.packages.find((p) => p.sha256 === sha256) ?? null;
  const info = { file: basename(file), path: file, bytes: (await stat(file)).size, sha256, manifestEntry: entry };
  if (entry) {
    if (expectSha && expectSha !== sha256) { await pre(`${which}-sha256`, 'FAIL', `SHA-256 ${sha256} 与 --expect-sha256 不符`); return null; }
    if (expectCommit && expectCommit !== entry.commit) { await pre(`${which}-sha256`, 'FAIL', `清单里这个安装包属于 ${entry.commit}，与 --commit ${expectCommit} 不符`); return null; }
    info.expectedCommit = entry.commit; info.expectedSource = 'manifest';
    await pre(`${which}-sha256`, 'PASS', `${info.file} SHA-256 ${sha256} 在清单里: 提交 ${entry.commit}，构建 ${entry.run}，${entry.artifact}`);
  } else if (expectSha) {
    if (expectSha !== sha256) { await pre(`${which}-sha256`, 'FAIL', `SHA-256 ${sha256} 与 --expect-sha256 ${expectSha} 不符`); return null; }
    info.expectedCommit = expectCommit ?? null; info.expectedSource = 'operator (--expect-sha256)';
    await pre(`${which}-sha256`, 'PASS', `${info.file} SHA-256 ${sha256} 与操作者给出的值一致（不在清单里）${expectCommit ? '，期望提交 ' + expectCommit : '，没有给出期望提交'}`);
  } else {
    await pre(`${which}-sha256`, 'FAIL', `${info.file} 的 SHA-256 ${sha256} 不在清单 ${basename(manifest.file)} 里。请核对下载来源；若来自新的修复构建，用 --expect-sha256 和 --commit 给出那次构建 SHA256SUMS 里的值`);
    return null;
  }
  if (family === 'macos') {
    const pkgArch = /-macos-(arm64|amd64)-/.exec(info.file)?.[1];
    info.packageArch = pkgArch;
    if (pkgArch === 'amd64' && summary.device.os.appleSilicon) { info.rosetta = true; limits.push('在 Apple Silicon 上运行 Intel (amd64) 安装包走的是 Rosetta，不能算 Intel Mac 的结果'); summary.device.os.row = 'macOS Apple Silicon (Rosetta 运行 amd64 包，不是 Intel Mac)'; }
    if (pkgArch === 'arm64' && !summary.device.os.appleSilicon) { await pre(`${which}-arch`, 'FAIL', 'arm64 安装包不能在 Intel Mac 上运行'); return null; }
  }
  return info;
}

// ---------------------------------------------------------------- install --
async function installWindows(pkg, target, tag) {
  // An upgrade or rollback runs the installer over the existing install, as a user would.
  installedPrefixes.add(target);
  const attempts = [];
  let r;
  for (let attempt = 1; attempt <= 2; attempt++) {
    const diag = join(work, `install-${tag}-${attempt}.json`);
    const line = ['/S', `/DIAGNOSTICS="${diag}"`, `/D=${target}`].join(' ');
    r = await exec(`"${pkg.path}"`, [line], { shell: true, timeout: 600000 });
    let diagnostic = null;
    try { diagnostic = JSON.parse(await readFile(diag, 'utf8')); } catch { /* none written */ }
    attempts.push({ attempt, code: r.code, ms: r.ms, diagnostic });
    await log(`install ${tag} attempt ${attempt}: exit ${r.code} in ${r.ms} ms`, diagnostic ?? {});
    if (diagnostic) await writeFile(join(out, `installer-${tag}-${attempt}.json`), JSON.stringify(cleanDeep(diagnostic), null, 2) + '\n').catch(() => {});
    // Exit 2 right after the kit's own uninstall can be the installation lock
    // the uninstaller still holds; wait once and try again, and report both.
    if (r.code !== 2 || attempt === 2) break;
    await sleep(20000);
  }
  const ok = r.code === 0 && (await exists(join(target, 'resources', 'ncage.exe'))) && (await exists(join(target, 'NativeCage.exe')));
  return { ok, code: r.code, ms: r.ms, attempts, backend: join(target, 'resources', 'ncage.exe'), app: target, prefix: target, exe: join(target, 'NativeCage.exe') };
}
async function uninstallWindows(target, tag) {
  const un = join(target, 'Uninstall.exe');
  if (!(await exists(un))) return { code: null, skipped: true };
  const r = await exec(`"${un}"`, ['/S'], { shell: true, timeout: 300000 });
  const t = performance.now();
  // The uninstaller copies itself to a temporary folder and returns at once;
  // it is finished when it has removed the install folder (as tests/r3-perf/suite.mjs waits).
  while ((await exists(target)) && performance.now() - t < 120000) await sleep(250);
  await sleep(3000);
  const key = await exec('reg.exe', ['query', 'HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\NativeCage'], { timeout: 15000 });
  const res = { code: r.code, ms: r.ms, uninstallerGone: !(await exists(un)), folderGone: !(await exists(target)), registrationGone: key.code !== 0 };
  await log(`uninstall ${tag}`, res);
  return res;
}
async function installMac(pkg, target, tag) {
  await rm(target, { recursive: true, force: true }); await mkdir(target, { recursive: true });
  const r = await exec('/usr/bin/tar', ['-xzf', pkg.path, '-C', target], { timeout: 300000 });
  const appName = (await readdir(target)).find((n) => n.endsWith('.app'));
  if (r.code !== 0 || !appName) return { ok: false, code: r.code };
  const app = join(target, appName);
  // Downloaded copies carry the quarantine flag; clear it on this temporary copy only.
  const x = await exec('/usr/bin/xattr', ['-dr', 'com.apple.quarantine', app], { timeout: 60000 });
  const exeName = (await exec('/usr/bin/plutil', ['-extract', 'CFBundleExecutable', 'raw', '-o', '-', join(app, 'Contents', 'Info.plist')], { timeout: 15000 })).out.trim() || 'Cage';
  const backend = join(app, 'Contents', 'Resources', 'cage');
  await log(`install ${tag}: extracted ${appName}, quarantine flag cleared on the temporary copy (exit ${x.code})`);
  return { ok: await exists(backend), code: r.code, ms: r.ms, backend, app, prefix: app, exe: join(app, 'Contents', 'MacOS', exeName) };
}
const install = (pkg, target, tag) => (family === 'windows' ? installWindows(pkg, target, tag) : installMac(pkg, target, tag));

async function reportedCommit(backend) {
  const h = join(work, `h-about-${nonce()}`);
  const p = await new Profile({ home: h, backend, label: 'About', kind: 'main' }).prepare();
  const res = { commit: null, modified: null, version: null, source: null };
  try {
    await p.start();
    const about = await p.request('client/about', undefined, { raw: true });
    if (about.status === 200 && about.data) Object.assign(res, { commit: about.data.commit ?? null, modified: about.data.modified ?? null, version: about.data.version ?? null, source: '/api/client/about' });
  } catch (e) { res.error = e.message; }
  await stopQuietly(p);
  if (!res.commit) {
    try {
      const text = (await readFile(backend)).toString('latin1');
      const m = /vcs\.revision[=\t]([0-9a-f]{40})/.exec(text);
      if (m) { res.commit = m[1]; res.modified = /vcs\.modified[=\t]true/.test(text); res.source = 'binary build info'; }
    } catch { /* unreadable */ }
  }
  await rm(h, { recursive: true, force: true }).catch(() => {});
  return res;
}

// ------------------------------------------------------------ perf reuse --
function runNode(script, argv, logName, extraEnv = {}) {
  return new Promise((resolveRun) => {
    const child = spawn(process.execPath, [join(KIT, 'perf', script), ...argv], { env: { ...process.env, ...extraEnv }, stdio: ['ignore', 'pipe', 'pipe'], windowsHide: true });
    const lines = [];
    const take = (d) => { for (const l of String(d).split(/\r?\n/)) if (l.trim()) { const c = clean(l); lines.push(c); console.log(`  [${logName}] ${c}`); } };
    child.stdout.on('data', take); child.stderr.on('data', take);
    child.on('close', async (code) => { await writeFile(join(out, 'perf', `${logName}.stdout.log`), lines.join('\n') + '\n').catch(() => {}); resolveRun(code); });
  });
}
async function readPerf(name) { try { return JSON.parse(await readFile(join(out, 'perf', name), 'utf8')); } catch { return null; } }
async function scrubPerf() {
  // The harness output is already free of tokens and home paths; pass it through the kit's own filter as well.
  // JSON is cleaned value by value, so Windows paths written as C:\\Users\\x inside JSON strings are caught too.
  const cleanLine = (l) => { try { return JSON.stringify(cleanDeep(JSON.parse(l))); } catch { return clean(l); } };
  for (const f of await walk(join(out, 'perf'))) {
    try {
      const text = await readFile(f, 'utf8');
      if (f.endsWith('.json')) await writeFile(f, JSON.stringify(cleanDeep(JSON.parse(text)), null, 1) + '\n');
      else if (f.endsWith('.jsonl')) await writeFile(f, text.split('\n').map((l) => (l.trim() ? cleanLine(l) : l)).join('\n'));
      else await writeFile(f, clean(text));
    } catch { await writeFile(f, clean(await readFile(f, 'utf8').catch(() => ''))).catch(() => {}); }
  }
}

// ================================================================ stages ==
async function stageDualAccountHarness(inst, perfEnv) {
  if (switches <= 0) { await check('dual-account', 'api-ab', 'SKIP', '--switches 0'); return; }
  const code = await runNode('harness.mjs', ['ab', '--backend', inst.backend, '--prefix', inst.prefix, '--switches', String(switches), '--seed', String(seed), '--out', join(out, 'perf'), '--label', 'kit', '--work', work], 'ab-kit', perfEnv);
  const s = await readPerf('ab-kit.json');
  const r = s?.result;
  const replay = `node kit.mjs --package <同一安装包> --seed ${seed} --switches ${switches}`;
  if (!r || r.fatal) { await check('dual-account', 'api-ab', 'ERROR', `harness ab 没有完成 (exit ${code}): ${r?.fatal ?? '无结果文件'}`, { seed }); await check('background', 'ab-steady-writer', 'ERROR', 'harness ab 没有完成', { seed }); return; }
  await check('dual-account', 'api-ab', r.violations === 0 ? 'PASS' : 'FAIL', `${r.completed}/${r.planned} 次切换（锁定/关闭/强杀 ${JSON.stringify(r.switchKinds)}），种子 ${seed}，违规 ${r.violations} ${JSON.stringify(r.violationsByInvariant)}`, { seed, switches: r.completed, violations: r.violations, firstViolations: r.firstViolations, replay });
  if (!r.backgroundWrites) await check('background', 'ab-steady-writer', 'ERROR', '另一账户切换期间后台写入次数为 0，不能算通过', { seed });
  else await check('background', 'ab-steady-writer', r.backgroundWriteFailures === 0 ? 'PASS' : 'FAIL', `另一账户切换期间常驻账户后台写入 ${r.backgroundWrites} 次，失败 ${r.backgroundWriteFailures} 次`, { seed });
  if (r.leftovers?.length) await check('dual-account', 'api-ab-leftovers', 'FAIL', `结束后残留进程: ${r.leftovers.join(', ')}`);
}

async function stageWindowsGui(inst, perfEnv, homeState) {
  if (family !== 'windows') return;
  if (guiSwitches <= 0) { await check('dual-account', 'win-gui-ab', 'SKIP', '--gui-switches 0'); return; }
  // The Windows window recognises an independent account environment only
  // under %USERPROFILE%\.nativecage\a; the harness creates one there and
  // removes it at the end (allowed only after the real-data check passed or
  // with --dedicated-test-device).
  homeState.guiUsedRealHome = true;
  const code = await runNode('gui.mjs', ['win-gui-ab', '--app', inst.app, '--switches', String(guiSwitches), '--out', join(out, 'perf'), '--label', 'kit', '--work', work], 'win-gui-ab-kit', perfEnv);
  const r = (await readPerf('win-gui-ab-kit.json'))?.result;
  if (!r || r.fatal) { await check('dual-account', 'win-gui-ab', 'ERROR', `窗口双账户测试没有完成 (exit ${code}): ${r?.fatal ?? '无结果文件'}`); return; }
  if (!r.completed) { await check('dual-account', 'win-gui-ab', 'ERROR', '窗口双账户测试执行次数为 0'); return; }
  await check('dual-account', 'win-gui-ab', r.violations === 0 ? 'PASS' : 'FAIL', `两个真实窗口（主账户 + 独立账户环境）轮流开关 ${r.completed}/${r.planned} 次，违规 ${r.violations} ${JSON.stringify(r.violationsByInvariant)}`, { firstViolations: r.firstViolations });
  await check('background', 'win-gui-steady-writer', r.backgroundWriteFailures === 0 && r.backgroundWrites > 0 ? 'PASS' : r.backgroundWrites ? 'FAIL' : 'ERROR', `另一窗口开关期间常驻窗口账户后台写入 ${r.backgroundWrites} 次，失败 ${r.backgroundWriteFailures} 次`);
}

// Two independent account environments A and B kept running for the later stages.
async function startPair(inst) {
  const h = join(work, 'h-pair');
  const A = await new Profile({ home: h, backend: inst.backend, label: 'A', kind: 'env' }).prepare();
  const B = await new Profile({ home: h, backend: inst.backend, label: 'B', kind: 'env' }).prepare();
  for (const p of [A, B]) { await p.start(); await p.ensureAccount(); }
  return { h, A, B };
}

async function stageFileOwnership(pair) {
  const { A, B, h } = pair;
  // Cross-session refusal both ways.
  const x = await A.request('account', undefined, { raw: true, cookie: B.cookie });
  const y = await B.request('account', undefined, { raw: true, cookie: A.cookie });
  await check('file-ownership', 'cross-session', x.status === 401 && y.status === 401 ? 'PASS' : 'FAIL', `用另一账户的会话访问: A 接受 B 的会话 → ${x.status}，B 接受 A 的会话 → ${y.status}（应为 401）`);
  // Own markers in each account's logs and settings.
  const nA = `r3kit-own-A-${nonce()}`, nB = `r3kit-own-B-${nonce()}`;
  const mA = await postMarker(A, nA), mB = await postMarker(B, nB);
  const wA = await exclusive(A, () => A.writeProgress(`file-${nA}`)), wB = await exclusive(B, () => B.writeProgress(`file-${nB}`));
  await log('markers', { A: mA.status, B: mB.status, progressA: wA.ok, progressB: wB.ok });
  // Diagnostics export of each account must carry its own marker and never the other's.
  const exportOf = async (p) => {
    const headers = { Origin: p.origin, Cookie: p.cookie };
    if (p.generation) headers['X-Cage-Connection'] = p.generation;
    const res = await fetch(p.origin + '/api/diagnostics/export', { headers, redirect: 'error', signal: AbortSignal.timeout(60000) });
    if (res.status !== 200) return { status: res.status };
    const entries = readZip(Buffer.from(await res.arrayBuffer()));
    const hits = { [nA]: [], [nB]: [] };
    for (const e of entries) { const t = e.data.toString('latin1'); for (const n of [nA, nB]) if (t.includes(n)) hits[n].push(e.name); }
    return { status: 200, files: entries.length, hits };
  };
  for (const [p, own, other, ownN, otherN] of [[A, 'A', 'B', nA, nB], [B, 'B', 'A', nB, nA]]) {
    const e = await exportOf(p).catch((err) => ({ status: 0, error: err.message }));
    if (e.status !== 200) { await check('file-ownership', `diagnostics-export-${own}`, 'ERROR', `${own} 的诊断包导出失败: ${e.status} ${e.error ?? ''}`); continue; }
    const foreign = e.hits[otherN].length, mine = e.hits[ownN].length;
    if (foreign) await check('file-ownership', `diagnostics-export-${own}`, 'FAIL', `${own} 的诊断包里出现了 ${other} 的记录: ${e.hits[otherN].join(', ')}`);
    else if (!mine) await check('file-ownership', `diagnostics-export-${own}`, 'SKIP', `${own} 的诊断包里也找不到 ${own} 自己刚写的记录，无法判断是否混入（对照失败，不算通过）`);
    else await check('file-ownership', `diagnostics-export-${own}`, 'PASS', `${own} 的诊断包（${e.files} 个文件）含 ${own} 自己的记录，不含 ${other} 的`);
  }
  // Every file of each account's directory: no marker of the other account.
  const needles = [nA, nB, '/A/progress/', '/B/progress/'];
  const inA = await grepTree(A.dir, needles), inB = await grepTree(B.dir, needles);
  for (const [own, other, hits, ownN, otherN] of [['A', 'B', inA, nA, nB], ['B', 'A', inB, nB, nA]]) {
    const foreign = [...hits[otherN], ...hits[`/${other}/progress/`]];
    const mine = hits[ownN].length + hits[`/${own}/progress/`].length;
    if (foreign.length) await check('file-ownership', `profile-files-${own}`, 'FAIL', `${own} 的账户目录里出现了 ${other} 的数据: ${[...new Set(foreign)].join(', ')}`);
    else if (!mine) await check('file-ownership', `profile-files-${own}`, 'SKIP', `${own} 的账户目录里找不到 ${own} 自己的明文数据（可能加密保存），无法用内容判断归属`);
    else await check('file-ownership', `profile-files-${own}`, 'PASS', `${own} 的账户目录里有 ${own} 自己的数据，没有 ${other} 的`);
  }
  // Shared per-user locations (outside both account directories): report only.
  const shared = await grepTree(h, [nA, nB]);
  const outside = (list) => list.filter((f) => !f.startsWith(relative(h, A.dir).split(sep).join('/') + '/') && !f.startsWith(relative(h, B.dir).split(sep).join('/') + '/'));
  await log('markers outside both account directories (information only)', { A: outside(shared[nA]), B: outside(shared[nB]) });
}

async function stageRetention(pair) {
  const { A, B } = pair;
  // A restarts while B keeps working, then B is killed while A keeps working.
  for (const [p, q, how] of [[A, B, 'restart'], [B, A, 'kill']]) {
    const writer = new Writer(q, `steady-${how}`, 1500).start();
    await sleep(2000);
    const beforeQ = await q.pids();
    const value = (await exclusive(p, () => p.writeProgress(`keep-${how}-${nonce()}`)));
    let ok = value.ok, detail = '';
    try {
      if (how === 'restart') { const s = await p.stop(); if (s.status !== 'prepared') detail += `prepare-update ${s.status}; `; await p.start(); }
      else { await killProfile(p); await sleep(800); let started = false, last = ''; for (let i = 0; i < 3 && !started; i++) { try { await p.start(); started = true; } catch (e) { last = e.message; await sleep(1000); } } if (!started) throw new Error('强杀后无法再启动: ' + last); await p.usable({ timeout: 60000 }); }
      await p.ensureAccount();
      const who = await p.whoami(); const pr = await exclusive(p, () => p.readProgress());
      const kept = pr.value === value.value && who.username === p.username;
      await check('data-retention', `${how}-${p.label}`, ok && kept ? 'PASS' : 'FAIL', `${p.label} ${how === 'restart' ? '正常退出再启动' : '被强行结束再启动'}后: 账户名${who.username === p.username ? '一致' : '不一致'}，退出前写入的值${pr.value === value.value ? '保留' : '丢失'}${String(pr.value).includes(`/${q.label}/`) ? '，且出现了另一账户的值' : ''} ${detail}`);
    } catch (e) { await check('data-retention', `${how}-${p.label}`, 'FAIL', `${p.label} ${how}: ${e.message}`); }
    await sleep(3000);
    await writer.stop();
    const who = await q.whoami(); const pr = await exclusive(q, () => q.readProgress());
    const afterQ = await q.pids();
    const steadyOk = who.status === 200 && who.username === q.username && who.unlocked === true && pr.value === writer.lastAck && beforeQ.gateway === afterQ.gateway && beforeQ.workload === afterQ.workload;
    await check('dual-account', `${how}-${p.label}-other-unaffected`, steadyOk ? 'PASS' : 'FAIL', `${p.label} ${how} 期间 ${q.label}: 账户${who.username === q.username ? '不变' : '变了'}、解锁=${who.unlocked}、进度${pr.value === writer.lastAck ? '连续' : '不一致'}、进程${beforeQ.workload === afterQ.workload ? '未变' : '变了'}`);
    await check('background', `${how}-${p.label}-other-writer`, writer.acks.length === 0 ? 'ERROR' : writer.fails.length === 0 ? 'PASS' : 'FAIL', `${p.label} ${how} 期间 ${q.label} 后台写入成功 ${writer.acks.length} 次，失败 ${writer.fails.length} 次`);
  }
}

// Windows: start the window with only NATIVECAGE_CONFIG changed. macOS: run the bundle's executable the same way.
function openWindow(inst, p) {
  // The runner's own environment with the profile's disposable per-user folders,
  // so the window attaches to the gateway the kit already started for that account.
  const pe = p.env();
  const env = { ...process.env, HOME: pe.HOME, USERPROFILE: pe.USERPROFILE, LOCALAPPDATA: pe.LOCALAPPDATA, APPDATA: pe.APPDATA, NATIVECAGE_CONFIG: p.config };
  const child = spawn(inst.exe, [], { env, cwd: dirname(inst.exe), stdio: 'ignore', detached: family !== 'windows' });
  child.on('error', () => {});
  return child;
}
// After a window closes (it may stop its backend), bring the account back for the next stage.
async function revive(p) {
  try { await p.usable({ timeout: 15000 }); await p.ensureAccount(); return 'still running'; }
  catch { await p.start(); await p.ensureAccount(); return 'restarted'; }
}

async function stageWindowsManual(inst, pair) {
  const { A, B } = pair;
  const manualOk = !cloud && !dev && process.stdin.isTTY && args['no-windows'] !== true && inst.exe;
  if (!manualOk) {
    for (const [item, id] of [['dual-account', 'window-identity'], ['link-ownership', 'vm-link'], ['file-ownership', 'vm-upload-download']]) await check(item, id, 'SKIP', `${UNATTENDED}: 需要人在窗口里查看`);
    return;
  }
  const wins = [];
  try {
    for (const p of [A, B]) {
      wins.push(openWindow(inst, p));
      await sleep(4000);
      const a = await ask(`已经打开账户 ${p.label} 的窗口。窗口里显示的账户名是“${p.username}”吗？`, [`是，显示 ${p.username}`, `不是，显示的是另一个账户（${p === A ? B.username : A.username}）`, '窗口没有打开或一直白屏', '看不出账户名', '跳过']);
      const st = a.index === 0 ? 'MANUAL' : a.index === 1 || a.index === 2 ? 'FAIL' : 'SKIP';
      await check('dual-account', `window-identity-${p.label}`, st, `账户 ${p.label} 的窗口: ${a.answer}`, { manual: true });
    }
    if (args['with-vm'] !== true) {
      await check('file-ownership', 'vm-upload-download', 'SKIP', '没有加 --with-vm：虚拟机里的上传下载（files.sock）没有测');
      await check('link-ownership', 'vm-link', 'SKIP', '没有加 --with-vm：链接要在虚拟机里的 Claude Desktop 或终端打开，没有测');
    } else await stageVmGuided(pair);
  } finally {
    await pause('请关闭刚才打开的两个窗口（点窗口的关闭按钮）。');
    for (const w of wins) { try { w.kill(); } catch { /* closed */ } }
    for (const p of [A, B]) { try { await log(`${p.label} after its window closed: ${await revive(p)}`); } catch (e) { await log(`${p.label} after its window closed: ${e.message}`); } }
  }
}

async function stageVmGuided(pair) {
  const { A, B } = pair;
  const dir = join(out, 'vm-files'); await mkdir(dir, { recursive: true });
  const files = {};
  for (const p of [A, B]) {
    const n = nonce(); const name = `r3kit-${p.label}-${n}.txt`; const content = `R3 kit test file for fictional account ${p.label}, ${n}\n`;
    await writeFile(join(dir, name), content); files[p.label] = { name, n, content };
  }
  console.log(`\n测试文件已生成在: ${dir}`);
  for (const [p, q] of [[A, B], [B, A]]) {
    const f = files[p.label], g = files[q.label];
    await pause(`在账户 ${p.label} 的窗口里启动虚拟机环境，用窗口的上传功能把 ${f.name} 传进虚拟机；然后在 ${p.label} 的终端里执行:\n  echo r3kit-${p.label}-down-${f.n} > ~/r3kit-${p.label}-down.txt\n再用窗口的下载功能把 ~/r3kit-${p.label}-down.txt 下载到这台电脑。`);
    const up = await ask(`账户 ${p.label} 的上传和下载是否都成功？`, ['都成功', '上传失败', '下载失败', '下载对话框出现在另一个账户的窗口', '跳过']);
    await check('file-ownership', `vm-upload-download-${p.label}`, up.index === 0 ? 'MANUAL' : up.index === 4 || up.unattended ? 'SKIP' : 'FAIL', `账户 ${p.label}: ${up.answer}`, { manual: true });
    const see = await ask(`在账户 ${p.label} 的终端里执行 ls ~ ，能看到账户 ${q.label} 的文件 ${g.name} 吗？（${q.label} 还没上传时请选“跳过”）`, ['看不到（正确）', '能看到（错误）', '跳过']);
    if (see.index !== 2 && !see.unattended) await check('file-ownership', `vm-cross-visibility-${p.label}`, see.index === 0 ? 'MANUAL' : 'FAIL', `账户 ${p.label} 的虚拟机里${see.index === 0 ? '看不到' : '能看到'} ${q.label} 的文件`, { manual: true });
    const url = `https://example.invalid/r3kit/${p.label}/${f.n}`;
    await pause(`在账户 ${p.label} 的终端里执行:\n  xdg-open ${url}\n（这个地址不会真正打开网页，只看它在哪里打开）`);
    const link = await ask(`这个链接在哪里打开了？`, [`账户 ${p.label} 自己的窗口`, `账户 ${q.label} 的窗口`, '系统浏览器', '哪里都没有打开', '跳过']);
    const st = link.index === 0 ? 'MANUAL' : link.index === 1 || link.index === 3 ? 'FAIL' : link.index === 2 ? 'MANUAL' : 'SKIP';
    if (link.index === 2) needsReview.push(`账户 ${p.label} 的链接在系统浏览器打开，需按产品设计判断是否符合“链接在本账户窗口打开”`);
    await check('link-ownership', `vm-link-${p.label}`, st, `账户 ${p.label} 打开的链接: ${link.answer}`, { manual: true });
  }
  // Automatic part: the uploaded file content must not be stored under the other account.
  const hits = await grepTree(pair.h, [files.A.content.trim(), files.B.content.trim()]);
  const under = (p, list) => list.filter((f) => f.startsWith(relative(pair.h, p.dir).split(sep).join('/') + '/'));
  const cross = [...under(B, hits[files.A.content.trim()]), ...under(A, hits[files.B.content.trim()])];
  await check('file-ownership', 'vm-upload-placement', cross.length ? 'FAIL' : 'SKIP', cross.length ? `上传的文件出现在另一账户的目录里: ${cross.join(', ')}` : `没有在另一账户的目录里发现对方的上传文件（找到的位置: A→${under(A, hits[files.A.content.trim()]).length} 处, B→${under(B, hits[files.B.content.trim()]).length} 处）；文件可能只在虚拟机磁盘里，按人工确认为准`);
}

// Sleep and wake detection from the OS power log after `since`.
async function powerEvents(since) {
  if (family === 'macos') {
    const r = await exec('/usr/bin/pmset', ['-g', 'log'], { timeout: 120000 });
    const events = [];
    for (const line of r.out.split('\n')) {
      const m = /^(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d [+-]\d{4})\s+(Sleep|Wake|DarkWake)\s/.exec(line);
      if (!m) continue;
      const t = new Date(m[1].replace(' ', 'T').replace(/ ([+-]\d\d)(\d\d)$/, '$1:$2'));
      if (t >= since) events.push({ t: t.toISOString(), kind: m[2] });
    }
    return { source: 'pmset -g log', events, ok: r.code === 0 };
  }
  if (family === 'windows') {
    const iso = since.toISOString();
    const r = await ps(`$s=[datetime]::Parse('${iso}').ToLocalTime(); try { Get-WinEvent -FilterHashtable @{LogName='System'; StartTime=$s} -ErrorAction Stop | Where-Object { ($_.ProviderName -eq 'Microsoft-Windows-Kernel-Power' -and $_.Id -in 42,107,506,507) -or ($_.ProviderName -eq 'Microsoft-Windows-Power-Troubleshooter' -and $_.Id -eq 1) } | ForEach-Object { [pscustomobject]@{t=$_.TimeCreated.ToUniversalTime().ToString('o'); id=$_.Id; provider=$_.ProviderName} } | ConvertTo-Json -Compress } catch { '[]' }`, { timeout: 120000 });
    let list = []; try { list = JSON.parse(r.out || '[]'); if (!Array.isArray(list)) list = [list]; } catch { list = []; }
    const kind = (e) => (e.id === 42 || e.id === 506 ? 'Sleep' : 'Wake');
    return { source: 'Windows System event log (Kernel-Power 42/107/506/507, Power-Troubleshooter 1)', events: list.map((e) => ({ t: e.t, kind: kind(e), id: e.id })), ok: r.code === 0 };
  }
  return { source: 'none', events: [], ok: false };
}

async function stageSleep(pair) {
  const { A, B } = pair;
  const ids = ['sleep-detected', 'wake-usable-A', 'wake-usable-B'];
  if (sleepMode === 'skip') {
    for (const id of ids) await check('sleep-wake', id, 'SKIP', cloud ? '云端机器不能睡眠，未测' : '--sleep skip');
    await check('background', 'across-sleep', 'SKIP', '没有睡眠，未测');
    await check('data-retention', 'across-sleep', 'SKIP', '没有睡眠，未测');
    return;
  }
  const writers = [new Writer(A, 'sleep').start(), new Writer(B, 'sleep').start()];
  const ticks = []; const timer = setInterval(() => ticks.push({ wall: Date.now(), mono: performance.now() }), 1000);
  await sleep(6000);
  const since = new Date(Date.now() - 2000);
  const pidsBefore = { A: await A.pids(), B: await B.pids() };
  let triggered = false;
  if (sleepMode === 'auto') {
    console.log('\n注意: 自动睡眠会让整台电脑立刻睡眠。部分 Windows 电脑（现代待机）可能改为休眠或不睡眠；Mac 需要你按键或开盖唤醒。');
    const go = await ask('现在让电脑自动睡眠吗？', ['是，现在睡眠（我会在 1 分钟后手动唤醒）', '改为我自己手动让它睡眠', '跳过睡眠测试']);
    if (go.index === 0) {
      triggered = true;
      if (family === 'macos') await exec('/usr/bin/pmset', ['sleepnow'], { timeout: 30000 });
      else await ps("Add-Type -AssemblyName System.Windows.Forms; [void][System.Windows.Forms.Application]::SetSuspendState('Suspend', $false, $false)", { timeout: 60000 });
      await sleep(15000);
      await pause('唤醒电脑并回到这个窗口后');
    } else if (go.index === 2) { triggered = null; }
  }
  if (triggered === false) {
    await pause(`请现在让电脑睡眠：${family === 'macos' ? '苹果菜单 > 睡眠' : '开始 > 电源 > 睡眠'}。\n至少等 1 分钟再唤醒电脑，回到这个窗口。不要关机或注销。`);
  }
  await sleep(3000);
  clearInterval(timer);
  let maxGap = 0, maxSkew = 0;
  for (let i = 1; i < ticks.length; i++) { maxGap = Math.max(maxGap, ticks[i].wall - ticks[i - 1].wall); maxSkew = Math.max(maxSkew, (ticks[i].wall - ticks[i - 1].wall) - (ticks[i].mono - ticks[i - 1].mono)); }
  const pe = await powerEvents(since);
  const osSleep = pe.events.filter((e) => e.kind === 'Sleep').length;
  const detected = triggered !== null && (osSleep > 0 || maxGap >= 30000);
  const evidence = { osEvents: pe.events.slice(0, 20), source: pe.source, maxTickGapMs: maxGap, wallMinusMonotonicMaxMs: Math.round(maxSkew) };
  summary.sleep = evidence;
  if (!detected) {
    await check('sleep-wake', 'sleep-detected', 'SKIP', `没有检测到睡眠（系统电源日志 ${osSleep} 次 Sleep，计时最大间隔 ${Math.round(maxGap / 1000)} 秒），不能算通过`, evidence);
    for (const w of writers) await w.stop();
    for (const id of ['wake-usable-A', 'wake-usable-B']) await check('sleep-wake', id, 'SKIP', '没有检测到睡眠');
    await check('background', 'across-sleep', 'SKIP', '没有检测到睡眠');
    await check('data-retention', 'across-sleep', 'SKIP', '没有检测到睡眠');
    return;
  }
  await check('sleep-wake', 'sleep-detected', 'PASS', `检测到睡眠: 系统电源日志 ${osSleep} 次 Sleep / ${pe.events.length - osSleep} 次 Wake，进程计时最大停顿 ${Math.round(maxGap / 1000)} 秒`, evidence);
  const wakeAt = Date.now();
  for (const [p, q, w] of [[A, B, writers[0]], [B, A, writers[1]]]) {
    try {
      const u = await p.usable({ timeout: 120000 });
      let who = await p.whoami();
      const lockedAfterWake = who.unlocked === false;
      if (lockedAfterWake) {
        const wrong = await p.unlock('wrong-' + nonce());
        if (wrong.status === 200) await check('sleep-wake', `wrong-password-${p.label}`, 'FAIL', `${p.label} 唤醒后锁定，但错误密码被接受`);
        await sleep(1100); await p.unlock(); who = await p.whoami();
      }
      const okWho = who.status === 200 && who.username === p.username && who.unlocked === true;
      await check('sleep-wake', `wake-usable-${p.label}`, okWho ? 'PASS' : 'FAIL', `${p.label} 唤醒后 ${Math.round(u.ms / 1000)} 秒可用（重连 ${u.reconnects} 次），账户${who.username === p.username ? '是自己' : who.username === q.username ? '变成了另一账户' : '不对'}${lockedAfterWake ? '，唤醒后已锁定并用本账户密码解锁' : ''}`);
      const pidsAfter = await p.pids();
      await log(`${p.label} processes across sleep`, { sameGateway: pidsAfter.gateway === pidsBefore[p.label].gateway, sameWorkload: pidsAfter.workload === pidsBefore[p.label].workload });
    } catch (e) { await check('sleep-wake', `wake-usable-${p.label}`, 'FAIL', `${p.label} 唤醒后 120 秒内不可用: ${e.message}`); }
  }
  await sleep(10000);
  for (const w of writers) await w.stop();
  const bg = [], keep = [];
  for (const [p, q, w] of [[A, B, writers[0]], [B, A, writers[1]]]) {
    const pr = await exclusive(p, () => p.readProgress());
    const after = w.acks.filter((a) => a.t > wakeAt).length;
    const lateFails = w.fails.filter((f) => f.t > wakeAt + 120000).length;
    keep.push(`${p.label}: 读回${pr.value === w.lastAck ? '等于最后确认的写入' : '不等于最后确认的写入'}${String(pr.value).includes(`/${q.label}/`) ? '，出现另一账户的值' : ''}`);
    const keptOk = pr.status === 200 && pr.value === w.lastAck;
    bg.push({ p: p.label, ok: after > 0 && lateFails === 0, after, lateFails, total: w.acks.length, fails: w.fails.length });
    await check('data-retention', `across-sleep-${p.label}`, keptOk ? 'PASS' : 'FAIL', keep.at(-1));
  }
  for (const b of bg) await check('background', `across-sleep-${b.p}`, b.after === 0 ? 'FAIL' : b.ok ? 'PASS' : 'FAIL', `${b.p} 的后台写入: 共成功 ${b.total} 次（唤醒后 ${b.after} 次），失败 ${b.fails} 次（唤醒 2 分钟后仍失败 ${b.lateFails} 次）`);
}

// ---------------------------------------------------------- log holding --
async function holdFile(path) {
  if (family === 'windows') {
    // Same hold as the 8bf07d9 retest: open for read and share read+write but not delete,
    // so appending still works while rename and delete are refused.
    const script = "$f = [System.IO.File]::Open($env:R3_HOLD_PATH, 'Open', 'Read', 'ReadWrite'); [Console]::Out.WriteLine('held'); [Console]::Out.Flush(); [void][Console]::In.ReadLine(); $f.Close()";
    const child = spawn('powershell.exe', ['-NoProfile', '-NonInteractive', '-Command', script], { env: { ...process.env, R3_HOLD_PATH: path }, stdio: ['pipe', 'pipe', 'pipe'], windowsHide: true });
    await new Promise((res, rej) => {
      const t = setTimeout(() => rej(new Error('hold helper did not start')), 60000);
      child.stdout.on('data', (d) => { if (String(d).includes('held')) { clearTimeout(t); res(); } });
      child.on('exit', (c) => { clearTimeout(t); rej(new Error('hold helper exited ' + c)); });
    });
    return async () => { child.stdin.end('\n'); await new Promise((r) => { if (child.exitCode !== null) r(); else child.on('exit', r); setTimeout(r, 10000); }); };
  }
  if (family !== 'macos') { limits.push('开发自测: Linux 上没有占用文件，只检查测试流程本身'); return async () => {}; }
  // macOS: an open handle does not stop rename, so use the Finder "Locked"
  // flag (uchg). It also refuses appends, which is stricter than Windows.
  const r = await exec('/usr/bin/chflags', ['uchg', path], { timeout: 15000 });
  if (r.code !== 0) throw new Error('chflags uchg failed');
  return async () => { await exec('/usr/bin/chflags', ['nouchg', path], { timeout: 15000 }); };
}
async function readLogLines(dirs) {
  const lines = [];
  for (const d of dirs) {
    let names = []; try { names = await readdir(d); } catch { continue; }
    for (const n of names) {
      if (n !== 'events.jsonl' && !(n.startsWith('events') && n.endsWith('.jsonl'))) continue;
      try { for (const l of (await readFile(join(d, n), 'utf8')).split('\n')) if (l.trim()) lines.push({ dir: d, file: n, line: l }); } catch { /* unreadable */ }
    }
  }
  return lines;
}
const count = (lines, s, file) => lines.filter((x) => (!file || x.file === file) && x.line.includes(s)).length;

async function logCase(inst, kind) {
  const h = join(work, `h-log-${kind}`);
  const M = await new Profile({ home: h, backend: inst.backend, label: `Log-${kind}`, kind: 'main' }).prepare();
  const tag = `r3kit-${kind}-${nonce()}`;
  const releases = [];
  const realHold = family === 'windows' || family === 'macos';
  try {
    await M.start(); await M.ensureAccount();
    const probe = `${tag}-probe`;
    await postMarker(M, probe); await M.stop();
    const dirs = [];
    for (const d of [join(M.dir, 'logs'), join(M.dir, 'desktop-entry', 'logs')]) if (await exists(join(d, 'events.jsonl'))) dirs.push(d);
    const before = await readLogLines(dirs);
    if (!dirs.length || !count(before, probe)) { await check('log-hold', `${kind}-setup`, 'ERROR', `找不到写入测试记录的日志目录（${dirs.length} 个 events.jsonl）`); return; }
    const startsBefore = count(before, 'service starting');
    for (const d of dirs) {
      const active = join(d, 'events.jsonl');
      if (kind === 'cross-day') { const y = new Date(Date.now() - 26 * 3600e3); await utimes(active, y, y); }
      else {
        const pad = JSON.stringify({ time: new Date().toISOString(), level: 'info', source: 'r3', message: 'r3kit padding ' + 'x'.repeat(900) }) + '\n';
        const s = await stat(active); const need = Math.ceil((5 * 1024 * 1024 + 65536 - s.size) / pad.length);
        if (need > 0) await appendFile(active, pad.repeat(need));
      }
      const expired = join(d, 'events-1-1.jsonl');
      const at = new Date(Date.now() - 20 * 24 * 3600e3);
      await writeFile(expired, JSON.stringify({ time: at.toISOString(), level: 'info', source: 'r3', message: `${tag}-expired`, pid: 1 }) + '\n');
      await utimes(expired, at, at);
      releases.push(await holdFile(active), await holdFile(expired));
    }
    let started = false, startError = '';
    // A fresh start is locked, and a locked account refuses diagnostics records (423); unlock as the window would.
    let unlockHeld = '';
    try { await M.start(); started = true; } catch (e) { startError = e.message + (await startReason(M)); }
    if (started) { try { await M.ensureAccount(); } catch (e) { unlockHeld = e.message; } }
    const statuses = [];
    if (started) { for (let i = 0; i < 5; i++) statuses.push((await postMarker(M, `${tag}-held-${i}`)).status); await M.stop().catch(() => {}); }
    const held = await readLogLines(dirs);
    for (const r of releases.splice(0)) await r();
    let restarted = false, restartError = '';
    let unlockAfter = '';
    try { await M.start(); restarted = true; } catch (e) { restartError = e.message; }
    if (restarted) { try { await M.ensureAccount(); } catch (e) { unlockAfter = e.message; } }
    const after = [];
    if (restarted) { for (let i = 0; i < 5; i++) after.push((await postMarker(M, `${tag}-after-${i}`)).status); await M.stop().catch(() => {}); }
    const fin = await readLogLines(dirs);
    const heldFound = [0, 1, 2, 3, 4].filter((i) => count(held, `${tag}-held-${i}`)).length;
    const afterFound = [0, 1, 2, 3, 4].filter((i) => count(fin, `${tag}-after-${i}`)).length;
    const name = kind === 'cross-day' ? '跨日的 events.jsonl' : '超过 5 MiB 的 events.jsonl';
    await check('log-hold', `${kind}-start-while-held`, started ? 'PASS' : 'FAIL', `${name}和一个过期日志被占用时${started ? '能启动' : '启动失败: ' + startError}`);
    if (started) {
      await check('log-hold', `${kind}-records-while-held`, heldFound === 5 ? 'PASS' : 'FAIL', `占用期间写 5 条，日志里找到 ${heldFound} 条（接口返回 ${statuses.join('/')}），丢失 ${5 - heldFound} 条${unlockHeld ? '；解锁失败: ' + unlockHeld : ''}`);
      const startsHeld = count(held, 'service starting');
      if (startsBefore === 0) await check('log-hold', `${kind}-start-recorded`, 'SKIP', '这个版本在这些目录里不写“service starting”，无法检查启动记录');
      else await check('log-hold', `${kind}-start-recorded`, startsHeld > startsBefore ? 'PASS' : 'FAIL', `占用期间的这次启动${startsHeld > startsBefore ? '有' : '没有'}写进日志`);
      // Same assertion as the 1340e08 test: the expired log could not be removed, and that warning is kept.
      const warn = count(held, 'log cleanup skipped a file');
      if (!realHold) await check('log-hold', `${kind}-cleanup-warning`, 'SKIP', '没有真正占用过期日志（开发自测），无法检查删不掉时的警告');
      else await check('log-hold', `${kind}-cleanup-warning`, warn ? 'PASS' : 'FAIL', warn ? '过期日志删不掉的警告已写进日志' : `过期日志删不掉的警告没有写进日志${heldFound === 0 ? '（占用期间日志完全写不进去）' : ''}`);
    } else await check('log-hold', `${kind}-records-while-held`, 'FAIL', '没能启动，占用期间的记录无法写入');
    await check('log-hold', `${kind}-after-release`, restarted && afterFound === 5 ? 'PASS' : 'FAIL', restarted ? `解除占用后写 5 条，找到 ${afterFound} 条（接口返回 ${after.join('/')}）${unlockAfter ? '；解锁失败: ' + unlockAfter : ''}` : `解除占用后启动失败: ${restartError}`);
    const fresh = kind === 'cross-day' ? count(fin, probe, 'events.jsonl') === 0 && count(fin, `${tag}-after-0`, 'events.jsonl') > 0 && (startsBefore === 0 || count(fin, 'service starting', 'events.jsonl') > 0) : await (async () => { for (const d of dirs) { const s = await stat(join(d, 'events.jsonl')).catch(() => null); if (s && s.size >= 5 * 1024 * 1024) return false; } return count(fin, `${tag}-after-0`, 'events.jsonl') > 0; })();
    await check('log-hold', `${kind}-rotated-after-release`, restarted && fresh ? 'PASS' : 'FAIL', `解除占用后${fresh ? '已换用新的' : '没有换用新的'} events.jsonl`);
    await check('log-hold', `${kind}-old-records-kept`, count(fin, probe) ? 'PASS' : 'FAIL', `占用前的旧记录${count(fin, probe) ? '保留' : '丢失'}`);
    await log(`log ${kind}: expired record still present after release = ${count(fin, `${tag}-expired`) > 0}`);
  } catch (e) {
    await check('log-hold', `${kind}-error`, 'ERROR', e.message);
  } finally {
    for (const r of releases) await r().catch(() => {});
    await stopQuietly(M);
  }
}

async function stageLogHold(inst) {
  if (family === 'macos') limits.push('macOS 上打开的文件挡不住改名，测试用“已锁定”(chflags uchg) 代替占用；它同时挡住追加写入，比 Windows 的占用更严格');
  for (const kind of ['cross-day', 'over-cap']) await logCase(inst, kind);
}

// ------------------------------------------------- upgrade and rollback --
async function stageUpgrade(newPkg, oldPkg, mainInst) {
  if (!oldPkg) { await check('data-retention', 'upgrade-rollback', 'SKIP', '没有提供 --older-package，升级和回滚没有测'); return; }
  const target = join(work, family === 'windows' ? 'app-upgrade' : 'app-upgrade-old');
  const h = join(work, 'h-upgrade');
  const old = await install(oldPkg, target, 'older');
  if (!old.ok) { await check('data-retention', 'upgrade-install-older', 'ERROR', `旧版本安装失败 (exit ${old.code}，尝试 ${old.attempts?.length ?? 1} 次；安装程序的诊断在 installer-older-*.json)`); return; }
  const oc = await reportedCommit(old.backend);
  summary.olderPackage.reportedCommit = oc.commit; summary.olderPackage.commitSource = oc.source;
  if (oldPkg.expectedCommit && oc.commit && oc.commit !== oldPkg.expectedCommit) { await check('data-retention', 'upgrade-older-commit', 'ERROR', `旧版本报告提交 ${oc.commit}，与期望的 ${oldPkg.expectedCommit} 不符，升级回滚没有测`); return; }
  await log(`older package reports commit ${oc.commit ?? 'none'} (expected ${oldPkg.expectedCommit ?? 'not given'})`);
  const mk = (backend) => [new Profile({ home: h, backend, label: 'UM', kind: 'main' }), new Profile({ home: h, backend, label: 'UE', kind: 'env' })];
  const [M, E] = mk(old.backend); await M.prepare(); await E.prepare();
  const values = new Map();
  for (const p of [M, E]) { await p.start(); await p.ensureAccount(); const w = await p.writeProgress(`old-${nonce()}`); values.set(p.label, w.value); await p.stop(); }
  const step = async (inst, phase) => {
    for (const p of [M, E]) {
      p.backend = inst.backend;
      try {
        await p.start(); await p.unlock();
        const who = await p.whoami(); const pr = await p.readProgress();
        const ok = who.username === p.username && pr.value === values.get(p.label);
        await check('data-retention', `${phase}-${p.label}`, ok ? 'PASS' : 'FAIL', `${phase === 'upgrade' ? '升级' : '回滚'}后 ${p.label === 'UM' ? '主账户' : '独立账户'}: 账户${who.username === p.username ? '一致' : '不一致'}，之前写入的值${pr.value === values.get(p.label) ? '保留' : '丢失'}`);
        const w = await p.writeProgress(`${phase}-${nonce()}`); if (w.ok) values.set(p.label, w.value);
        await p.stop();
      } catch (e) { await check('data-retention', `${phase}-${p.label}`, 'FAIL', `${phase} 后 ${p.label} 无法使用: ${e.message}`); await stopQuietly(p); }
    }
  };
  let newer = mainInst;
  if (family === 'windows') { newer = await install(newPkg, target, 'upgrade'); if (!newer.ok) { await check('data-retention', 'upgrade-install', 'FAIL', `在旧版本上安装新版本失败 (exit ${newer.code})`); } }
  if (newer.ok) await step(newer, 'upgrade');
  let back = old;
  if (family === 'windows') { back = await install(oldPkg, target, 'rollback'); if (!back.ok) await check('data-retention', 'rollback-install', 'FAIL', `在新版本上重新安装旧版本（回滚）失败 (exit ${back.code})`); }
  if (back.ok) await step(back, 'rollback');
  if (family === 'windows') await uninstallWindows(target, 'upgrade-prefix');
  if (family === 'macos') limits.push('macOS 的升级和回滚是换用同一资料目录下另一版本的 Cage.app，不经过应用内更新');
}

// ================================================================== main ==
const t0 = performance.now();
let inst = null, pair = null, exitCode = 0;
const homeState = { nativecageBefore: null, aBefore: null, guiUsedRealHome: false };

async function finish(stopped) {
  if (rl) rl.close();
  const counts = {}; const totals = { PASS: 0, FAIL: 0, SKIP: 0, ERROR: 0, 人工确认: 0 };
  for (const [id, it] of Object.entries(items)) {
    const c = { PASS: 0, FAIL: 0, SKIP: 0, ERROR: 0, 人工确认: 0 };
    for (const x of it.checks) { const k = x.status === 'MANUAL' ? '人工确认' : x.status; c[k]++; totals[k]++; }
    const result = c.FAIL || c.ERROR ? 'FAIL' : c.PASS + c.人工确认 === 0 ? 'NOT TESTED' : c.SKIP ? 'PARTIAL' : 'PASS';
    counts[id] = { title: it.title, result, ...c };
  }
  const preBad = preflight.some((p) => p.status === 'FAIL' || p.status === 'ERROR');
  const result = stopped ? 'STOPPED' : totals.FAIL || totals.ERROR || preBad ? 'FAIL' : totals.SKIP || Object.values(counts).some((c) => c.result !== 'PASS') ? 'INCOMPLETE' : 'PASS';
  const overall = dev ? `DEV-SELFTEST-${result}` : result;
  Object.assign(summary, {
    endedAt: new Date().toISOString(), minutes: Math.round((performance.now() - t0) / 600) / 100,
    overall, stoppedReason: stopped || null, counts, totals, items, preflight, limits: [...new Set(limits)], needsReview,
    evidenceType: dev ? '开发自测（不是验收结果）' : summary.device?.declaration === '云端虚拟机' ? '云端测试（不是真机）' : summary.device?.declaration === '虚拟机' ? '真实虚拟机测试（不是物理设备）' : summary.device?.declaration === '物理设备' ? '物理设备测试（操作者声明）' : '未声明',
    seeds: { ab: seed },
  });
  await writeFile(join(out, 'summary.json'), JSON.stringify(cleanDeep(summary), null, 2) + '\n');
  console.log(`\n结果: ${overall}  PASS ${totals.PASS} / FAIL ${totals.FAIL} / SKIP ${totals.SKIP} / ERROR ${totals.ERROR} / 人工确认 ${totals.人工确认}`);
  for (const c of Object.values(counts)) console.log(`  ${c.title}: ${c.result} (PASS ${c.PASS}, FAIL ${c.FAIL}, SKIP ${c.SKIP}, ERROR ${c.ERROR}, 人工确认 ${c.人工确认})`);
  console.log(`汇总文件: ${join(out, 'summary.json')}\n日志: ${logFile}`);
  return result === 'STOPPED' ? 2 : result === 'FAIL' ? 1 : result === 'INCOMPLETE' ? 3 : 0;
}

async function cleanup() {
  await stopQuietly(pair?.A, pair?.B);
  if (family === 'windows') { summary.uninstall = []; for (const t of installedPrefixes) summary.uninstall.push({ prefix: t, ...(await uninstallWindows(t, 'cleanup')) }); }
  if (work) {
    if (family === 'macos') await exec('/usr/bin/chflags', ['-R', 'nouchg', work], { timeout: 60000 });
    await sleep(1000);
    await rm(work, { recursive: true, force: true, maxRetries: 5, retryDelay: 500 }).catch((e) => log('temporary folder not fully removed: ' + e.message));
  }
  // The Windows window test adds an account environment under the real
  // %USERPROFILE%\.nativecage\a and removes it; remove the folders the kit created.
  if (homeState.guiUsedRealHome) {
    const nc = join(HOME, '.nativecage'), a = join(nc, 'a');
    if (homeState.nativecageBefore === false) await rm(nc, { recursive: true, force: true }).catch(() => {});
    else if (homeState.aBefore === false) await rmdir(a).catch(() => {});
  }
  // Anything that appeared in the default per-user locations during the run is reported (and removed when the kit made it).
  const appeared = [];
  for (const [path, before] of Object.entries(homeState.defaults ?? {})) {
    if (before || !(await exists(path))) continue;
    appeared.push(path);
    if ([join(HOME, '.nativecage'), join(HOME, '.agent-vm'), join(HOME, '.cage-run')].includes(path)) await rm(path, { recursive: true, force: true }).catch(() => {});
  }
  summary.defaultLocationsCreatedDuringRun = cleanDeep(appeared);
  if (appeared.length) await log('default per-user locations created during the run (removed when made by the kit)', appeared);
}

// When a start fails, ask the backend once more and keep what it says (status and message only).
async function startReason(p) {
  const r = await exec(p.backend, ['desktop', '--json'], { env: p.env(), timeout: 180000 });
  try {
    const j = JSON.parse(r.out);
    if (j.status === 'ready') { await p.stop().catch(() => {}); return '（第二次启动成功）'; }
    return `（第二次启动: status ${j.status ?? '?'}${j.error || j.message ? '，' + clean(String(j.error ?? j.message)).slice(0, 300) : ''}）`;
  } catch { return `（第二次启动 exit ${r.code}: ${clean(r.err || r.out).slice(-300)}）`; }
}

// Kit developers only: run the stages against a bare backend binary, no install.
async function devSelfTest() {
  summary.device = { declaration: '开发自测（不是验收结果）', os: await osInfo() };
  await pre('dev', 'SKIP', '开发自测模式: 不核对安装包，不安装，结果不能用于验收');
  work = await mkdtemp(join(tmpdir(), 'hv-kit-'));
  workReal = await realpath(work).catch(() => work);
  const backend = resolve(String(args['dev-backend']));
  inst = { ok: true, backend, app: dirname(backend), prefix: dirname(backend), exe: null };
  const rc = await reportedCommit(backend);
  summary.product = { reportedCommit: rc.commit, modified: rc.modified, version: rc.version, source: rc.source };
  await pre('commit', 'SKIP', `开发构建报告提交 ${rc.commit ?? 'none'}（${rc.source ?? '无'}）`);
  const perfEnv = { HAVEN_COMMIT: rc.commit ?? '', HAVEN_PACKAGE_SHA256: '', HAVEN_ENV_KIND: 'dev-self-test' };
  await stageDualAccountHarness(inst, perfEnv);
  try {
    pair = await startPair(inst);
    await stageFileOwnership(pair);
    await stageRetention(pair);
    await stageWindowsManual(inst, pair);
    await stageSleep(pair);
  } catch (e) { await check('dual-account', 'pair-error', 'ERROR', `双账户阶段异常: ${e.stack ?? e.message}`); }
  await stopQuietly(pair?.A, pair?.B);
  await stageLogHold(inst);
  await stageUpgrade(null, null, inst);
  await scrubPerf();
  return finish(null);
}

async function main() {
  await mkdir(join(out, 'perf'), { recursive: true });
  await writeFile(logFile, '');
  console.log('Haven R3 真机验证包（测试专用）。只使用虚构账户和临时目录，不连接 GitHub。');
  summary.kit.commit = await kitCommit();
  summary.command = clean(['node', 'kit.mjs', ...process.argv.slice(2)].join(' '));
  if (!(await verifyKit())) return finish('测试包文件校验未通过');
  if (family === 'other' && !dev) { await pre('platform', 'FAIL', `这个测试包只支持 Windows 和 macOS，当前是 ${OS}`); return finish('平台不支持'); }
  if (dev) return devSelfTest();

  // Device declaration.
  let declaration;
  if (cloud) declaration = '云端虚拟机';
  else if (args['device-kind'] === 'physical') declaration = '物理设备';
  else if (args['device-kind'] === 'vm') declaration = '虚拟机';
  else {
    const a = await ask('这台设备是：', ['物理设备（我自己的 Windows 11 电脑或 Mac）', '虚拟机', '云端机器']);
    declaration = a.index === 0 ? '物理设备' : a.index === 1 ? '虚拟机' : a.index === 2 ? '云端虚拟机' : '未声明';
  }
  summary.device = { declaration, declaredBy: cloud ? '--cloud-smoke' : args['device-kind'] ? '--device-kind' : 'operator prompt', dedicatedFlag: args['dedicated-test-device'] === true };
  if (!cloud && args['dedicated-test-device'] === true) summary.device.confirmedDedicated = 'flag --dedicated-test-device';
  else if (!cloud) {
    const ok = await ask('确认这是经授权的专用测试设备，或专门为测试新建的本地系统用户（不是日常使用的账户）？', ['是', '不是，退出']);
    if (ok.index !== 0) { await pre('authorised-device', 'FAIL', '操作者没有确认这是专用测试设备或测试用户'); return finish('不是专用测试设备'); }
    summary.device.confirmedDedicated = true;
  }
  summary.device.os = await osInfo();
  await pre('os', 'PASS', `${summary.device.os.name} ${summary.device.os.version ?? ''} build ${summary.device.os.build ?? '?'} ${summary.device.os.arch}，归入“${summary.device.os.row}”，设备类型（声明）: ${declaration}`);
  if (declaration === '物理设备' && (summary.device.os.virtualizationHints?.hvVmmPresent || /virtual|vmware|qemu|parallels|kvm/i.test(`${summary.device.os.model} ${summary.device.os.manufacturer ?? ''}`))) {
    needsReview.push('声明为物理设备，但系统信息看起来像虚拟机，请核对'); summary.device.declarationConflict = true;
  }
  if (family === 'windows' && summary.device.os.row !== 'Windows 11') limits.push(`这台是 ${summary.device.os.row}，结果不能当作 Windows 11 的结果`);

  // Real data in the default per-user locations.
  const real = await realDataCheck();
  homeState.nativecageBefore = await exists(join(HOME, '.nativecage'));
  homeState.defaults = {};
  for (const d of [join(HOME, '.nativecage'), join(HOME, '.agent-vm'), join(HOME, '.cage-run'), join(process.env.LOCALAPPDATA ?? join(HOME, 'AppData', 'Local'), 'Programs', 'NativeCage')]) homeState.defaults[d] = await exists(d);
  homeState.aBefore = await exists(join(HOME, '.nativecage', 'a'));
  if (real.registered.length) { await pre('real-data', 'FAIL', '这台电脑已经安装并登记了 Haven（NativeCage）。测试安装会覆盖它的登记信息，请先卸载，或换一台专用设备/新建的系统用户'); return finish('已有 Haven 安装'); }
  if (real.found.length && args['dedicated-test-device'] !== true) { await pre('real-data', 'FAIL', `在默认位置发现 Haven 资料: ${real.found.join(', ')}。没有读取它们。请换一个新建的系统用户，或确认是专用测试设备后加 --dedicated-test-device`); return finish('默认位置有 Haven 资料'); }
  await pre('real-data', 'PASS', real.found.length ? `默认位置有 Haven 资料（${real.found.join(', ')}），按 --dedicated-test-device 继续，测试不读取、不修改它们` : '默认位置没有 Haven 资料');

  // Packages.
  const manifest = await loadManifest();
  summary.manifest = { file: basename(manifest.file), sha256: await sha256File(manifest.file), entries: manifest.packages.length };
  const pkg = await identifyPackage('package', args.package ?? '', typeof args['expect-sha256'] === 'string' ? args['expect-sha256'].toLowerCase() : null, typeof args.commit === 'string' ? args.commit : null, manifest);
  if (!pkg) return finish('安装包校验未通过');
  let oldPkg = null;
  if (typeof args['older-package'] === 'string') {
    oldPkg = await identifyPackage('older-package', args['older-package'], typeof args['older-expect-sha256'] === 'string' ? args['older-expect-sha256'].toLowerCase() : null, typeof args['older-commit'] === 'string' ? args['older-commit'] : null, manifest);
    if (!oldPkg) return finish('旧版本安装包校验未通过');
  }
  summary.package = { file: pkg.file, bytes: pkg.bytes, sha256: pkg.sha256, expectedCommit: pkg.expectedCommit, expectedSource: pkg.expectedSource, manifestEntry: pkg.manifestEntry };
  if (oldPkg) summary.olderPackage = { file: oldPkg.file, sha256: oldPkg.sha256, expectedCommit: oldPkg.expectedCommit, expectedSource: oldPkg.expectedSource };

  // Install into a temporary folder and check the commit the build reports.
  work = await mkdtemp(join(tmpdir(), 'hv-kit-'));
  workReal = await realpath(work).catch(() => work);
  inst = await install(pkg, join(work, 'app'), 'main');
  if (!inst.ok) { await pre('install', 'FAIL', `安装失败 (exit ${inst.code})`); return finish('安装失败'); }
  await pre('install', 'PASS', `安装到临时目录用时 ${Math.round(inst.ms / 1000)} 秒`);
  const rc = await reportedCommit(inst.backend);
  summary.product = { expectedCommit: pkg.expectedCommit, reportedCommit: rc.commit, modified: rc.modified, version: rc.version, source: rc.source };
  if (pkg.expectedCommit && rc.commit && rc.commit !== pkg.expectedCommit) { await pre('commit', 'FAIL', `安装后的程序报告提交 ${rc.commit}，与期望的 ${pkg.expectedCommit} 不符`); return finish('提交号不符'); }
  if (!rc.commit) await pre('commit', 'SKIP', `安装后的程序没有报告提交号${rc.error ? '（' + rc.error + '）' : ''}；期望 ${pkg.expectedCommit ?? '未给出'}`);
  else if (!pkg.expectedCommit) await pre('commit', 'SKIP', `程序报告提交 ${rc.commit}，但没有期望值可比`);
  else await pre('commit', 'PASS', `程序报告提交 ${rc.commit}（来自 ${rc.source}）与期望一致${rc.modified ? '，但构建标记为有未提交改动' : ''}`);
  if (rc.modified) needsReview.push('构建信息标记 vcs.modified=true');
  if (oldPkg) summary.olderPackage.note = '旧版本的提交号在升级阶段它自己的临时安装里核对';

  const perfEnv = { HAVEN_COMMIT: rc.commit ?? '', HAVEN_PACKAGE_SHA256: pkg.sha256, HAVEN_ENV_KIND: declaration };
  await stageDualAccountHarness(inst, perfEnv);
  await stageWindowsGui(inst, perfEnv, homeState);
  try {
    pair = await startPair(inst);
    await stageFileOwnership(pair);
    await stageRetention(pair);
    await stageWindowsManual(inst, pair);
    await stageSleep(pair);
  } catch (e) { await check('dual-account', 'pair-error', 'ERROR', `双账户阶段异常: ${e.message}`); }
  await stopQuietly(pair?.A, pair?.B);
  await stageLogHold(inst);
  if (family === 'macos') await check('link-ownership', 'macos-note', 'SKIP', 'macOS 窗口的链接归属需要虚拟机里的 Claude Desktop，只能按 --with-vm 的人工步骤确认');
  if (oldPkg && family === 'windows') { summary.uninstallBeforeUpgrade = await uninstallWindows(inst.app, 'main-before-upgrade'); }
  await stageUpgrade(pkg, oldPkg, inst);
  await scrubPerf();
  limits.push('文件和链接在虚拟机里的归属（files.sock、桌面会话总线、VNC、Claude Desktop 打开的链接）需要虚拟机和真实的 Claude Desktop，本测试包只能引导人工确认');
  limits.push('后台任务用测试自己的定时写入代替；虚拟机里真实的 Claude 任务不在自动检查范围内');
  limits.push('dd174c1 的中继恢复测试是源码内的 Go 测试，不能在安装好的程序上运行；这里用强杀、重启和睡眠后的账户与进度检查代替');
  limits.push('Windows 安装到临时目录（/D=），不是默认的 %LOCALAPPDATA%\\Programs\\NativeCage');
  if (family === 'macos') limits.push('macOS 窗口使用系统默认的 WebKit 资料位置（每个系统用户一份），所以必须在专用设备或新建系统用户上运行');
  return finish(null);
}

try { exitCode = await main(); }
catch (e) { await log('fatal: ' + (e.stack ?? e.message)); await pre('fatal', 'ERROR', `测试包内部错误: ${e.message}`); exitCode = await finish(null).catch(() => 1); }
finally { await cleanup().catch((e) => log('cleanup: ' + e.message)); await writeFile(join(out, 'summary.json'), JSON.stringify(cleanDeep(summary), null, 2) + '\n').catch(() => {}); }
process.exit(exitCode);
