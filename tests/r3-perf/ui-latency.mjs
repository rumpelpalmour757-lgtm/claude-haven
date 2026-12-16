#!/usr/bin/env node
// Click latency and page responsiveness of the real workbench page.
//   Windows (the native window's own WebView2, through its debugging port):
//     node ui-latency.mjs webview2 --app <install dir> --rounds 300 --out <dir> --label <name> --pw <playwright-core dir>
//   Linux/macOS (the same page in Chromium, as a browser user would see it):
//     node ui-latency.mjs chromium --backend <cage> --prefix <dir> --rounds 300 --out <dir> --label <name> --pw <playwright-core dir>
// Each round clicks a randomly chosen visible, harmless control with real
// mouse input, then reads the browser's own Event Timing entry for that click
// (input delay + handlers + next paint), so the number is what a user feels.
// A background task writes progress every 1.5 s throughout (same load for
// every version). The JS heap and DOM size are sampled to spot UI leaks.
import { spawn } from 'node:child_process';
import { mkdtemp, readFile, stat } from 'node:fs/promises';
import { tmpdir, platform, release, cpus, totalmem, arch } from 'node:os';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import { Profile, run } from './lib/backend.mjs';
import { Sampler, Tracker } from './lib/procs.mjs';
import { parseArgs, rng, stats, slope, sleep, now, Recorder, writeJSON, sanitize } from './lib/util.mjs';

const args = parseArgs(process.argv.slice(2));
const mode = args._[0];
const out = resolve(String(args.out ?? 'r3-results'));
const label = String(args.label ?? 'target');
const tag = `ui-${mode}-${label}`;
const rec = new Recorder(join(out, `${tag}.jsonl`));
const rounds = Number(args.rounds ?? 300);
const seed = Number(args.seed ?? 4242); const r = rng(seed);
const work = String(args.work ?? process.env.RUNNER_TEMP ?? tmpdir());
const { chromium } = await import(pathToFileURL(join(resolve(String(args.pw)), 'node_modules', 'playwright-core', 'index.mjs')).href);

// Controls that could change data, start work, leave the page or open a
// native dialog are never clicked.
const BLOCK = /删除|移除|锁定|退出|关闭|重启|停止|归档|创建|新建|清除|重置|卸载|更新|升级|登录|注销|导出|导入|恢复|生成|密钥|密码|头像|上传|下载|选择文件|打开文件|文件夹|保存|应用|安装|连接|断开|暂停|继续|启动|发送|提交|确定|确认|分享|复制|粘贴|网页|浏览器|后退|前进|重新加载|检测|拆分|调整|全屏|最小化|最大化|切换环境|环境|账号|账户菜单|Desktop|终端|唤醒|代理|网络出口|sign|log ?out|delete|remove|lock|quit|close|restart|stop|create|new|reset|update|install|connect|send|submit|save|apply|upload|download|export|import/i;
const CANDIDATES = `(() => {
  const out = [];
  const seen = new Set();
  for (const el of document.querySelectorAll('button, [role="tab"], [role="menuitem"], [role="option"], summary, a[href^="#"]')) {
    if (el.disabled || el.getAttribute('aria-disabled') === 'true' || el.closest('[inert]')) continue;
    if (el.matches('[role="switch"], input, [type="checkbox"], [type="file"]')) continue;
    const box = el.getBoundingClientRect();
    if (box.width < 4 || box.height < 4 || box.bottom < 0 || box.right < 0 || box.top > innerHeight || box.left > innerWidth) continue;
    const style = getComputedStyle(el); if (style.visibility === 'hidden' || style.pointerEvents === 'none' || Number(style.opacity) === 0) continue;
    const name = (el.getAttribute('aria-label') || el.title || el.textContent || '').replace(/\\s+/g, ' ').trim().slice(0, 40);
    if (!name) continue;
    const x = Math.round(box.left + box.width / 2), y = Math.round(box.top + box.height / 2);
    const hit = document.elementFromPoint(x, y); if (!hit || !(hit === el || el.contains(hit))) continue;
    const key = name + '|' + x + '|' + y; if (seen.has(key)) continue; seen.add(key);
    out.push({ name, x, y, role: el.getAttribute('role') || el.tagName.toLowerCase() });
  }
  return out;
})()`;
const OBSERVE = `(() => {
  if (window.__r3) return true;
  window.__r3 = { events: [], longtasks: [], downs: [] };
  new PerformanceObserver((l) => { for (const e of l.getEntries()) if (['pointerdown','pointerup','click','keydown'].includes(e.name)) window.__r3.events.push({ name: e.name, start: e.startTime, duration: e.duration, delay: e.processingStart - e.startTime, processing: e.processingEnd - e.processingStart, id: e.interactionId }); }).observe({ type: 'event', durationThreshold: 16, buffered: true });
  try { new PerformanceObserver((l) => { for (const e of l.getEntries()) window.__r3.longtasks.push({ start: e.startTime, duration: e.duration }); }).observe({ type: 'longtask', buffered: true }); } catch {}
  addEventListener('pointerdown', (e) => window.__r3.downs.push(e.timeStamp), true);
  return true;
})()`;
const AFTER = `new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => { const d = window.__r3.downs.at(-1); done({ frameAfterDown: d ? performance.now() - d : null }); })))`;

const exists = async (f) => { try { await stat(f); return true; } catch { return false; } };

// Open the native window first, as a user does, so it owns its backend; the
// harness then signs in to the same gateway. The port the window's WebView2
// really listens on is read from its DevToolsActivePort file when present.
async function openWebView2(p) {
  const app = resolve(String(args.app));
  const port = 9300 + Math.floor(r.next() * 300);
  const env = { ...process.env, NATIVECAGE_CONFIG: p.config, WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS: `--remote-debugging-port=${port}` };
  const child = spawn(join(app, 'NativeCage.exe'), [], { env, cwd: app, stdio: 'ignore' });
  const state = { exited: null };
  child.on('exit', (code, signal) => { state.exited = { code, signal, afterMs: Math.round(now() - t0) }; });
  const t0 = now();
  while (now() - t0 < 120000 && !state.exited) { if (await exists(join(p.dir, 'desktop-entry', 'control.json'))) break; await sleep(200); }
  if (state.exited) throw new Error(`the window exited before its backend started (code ${state.exited.code})`);
  // Give the window the same head start as the A/B check before signing in.
  await sleep(3000);
  return { child, state, port, t0 };
}

async function attachWebView2(p, w) {
  const { child, state, t0 } = w;
  let port = w.port; let browser; let portFile = null;
  while (now() - t0 < 120000 && !state.exited) {
    try { browser = await chromium.connectOverCDP(`http://127.0.0.1:${port}`); break; } catch { /* not yet */ }
    for (const f of [join(p.dir, 'webview2', 'EBWebView', 'DevToolsActivePort'), join(p.dir, 'webview2', 'DevToolsActivePort')]) {
      try { const n = Number((await readFile(f, 'utf8')).split(/\r?\n/)[0]); if (n > 0) { port = n; portFile = f.endsWith(join('EBWebView', 'DevToolsActivePort')) ? 'EBWebView' : 'root'; } } catch { /* absent */ }
    }
    await sleep(500);
  }
  if (!browser) {
    const browsers = (await sampler.snapshot()).filter((x) => !x.exited && /msedgewebview2/i.test(x.name)).length;
    throw new Error(`the window's WebView2 debugging port did not open (window ${state.exited ? `exited code ${state.exited.code} after ${state.exited.afterMs}ms` : 'still running'}, msedgewebview2 processes ${browsers}, port file ${portFile ?? 'none'})`);
  }
  let page;
  while (now() - t0 < 150000 && !page) { for (const c of browser.contexts()) for (const pg of c.pages()) if (pg.url().startsWith(p.origin)) page = pg; if (!page) await sleep(500); }
  if (!page) throw new Error('the workbench page did not load in the window');
  return { browser, page, child, close: async () => { await browser.close().catch(() => {}); try { child.kill(); } catch { /* gone */ } } };
}

async function launchChromium(p) {
  const fresh = await run(p.backend, ['desktop', '--json'], { env: p.env() });
  const url = JSON.parse(fresh.out).url;
  const browser = await chromium.launch({ headless: false, args: ['--no-first-run', '--disable-background-timer-throttling'] });
  const context = await browser.newContext({ viewport: { width: 1360, height: 860 } });
  const page = await context.newPage();
  await page.goto(url);
  return { browser, page, close: () => browser.close().catch(() => {}) };
}

await rec.init();
const sampler = await new Sampler().start();
const root = await mkdtemp(join(work, 'hv-ui-'));
const backend = mode === 'webview2' ? join(resolve(String(args.app)), 'resources', 'ncage.exe') : resolve(String(args.backend));
const p = await new Profile({ home: root, backend, label: 'UI', kind: 'main', inheritEnv: mode === 'webview2' }).prepare();
const summary = { scenario: `ui-${mode}`, label, commit: process.env.HAVEN_COMMIT ?? null, packageSha256: process.env.HAVEN_PACKAGE_SHA256 ?? null, environmentKind: process.env.HAVEN_ENV_KIND ?? 'local', environment: { platform: platform(), arch: arch(), release: release(), cpus: cpus().length, memGB: Math.round(totalmem() / 2 ** 30) }, seed };
let handle, stop = false, exitCode = 0;
try {
  const opened = mode === 'webview2' ? await openWebView2(p) : null;
  await p.start(); await p.ensureAccount(); await p.writeProgress('ui-start');
  handle = mode === 'webview2' ? await attachWebView2(p, opened) : await launchChromium(p);
  const { page } = handle;
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('Performance.enable');
  const metrics = async () => Object.fromEntries((await cdp.send('Performance.getMetrics')).metrics.map((m) => [m.name, m.value]));
  await page.waitForLoadState('load');
  await sleep(4000);
  await page.evaluate(OBSERVE);
  const home = new URL(page.url()).origin;
  // Same load for every version: progress written every 1.5 s.
  const writer = (async () => { let n = 0; while (!stop) { await p.writeProgress(`ui-${++n}`).catch(() => {}); await sleep(1500); } })();
  // Idle responsiveness: long tasks while nothing is clicked.
  const idle = async (ms) => { const before = await page.evaluate('window.__r3.longtasks.length'); await sleep(ms); const lt = await page.evaluate(`window.__r3.longtasks.slice(${before})`); return { ms, longTasks: lt.length, longTaskMs: Math.round(lt.reduce((a, b) => a + b.duration, 0)) }; };
  summary.idleStart = await idle(30000);
  const discovered = new Map(); const rows = []; const heap = []; let escapes = 0, navigations = 0, errors = 0;
  const tracker = new Tracker(sampler, { prefixes: [mode === 'webview2' ? resolve(String(args.app)) : String(args.prefix ?? '')].filter(Boolean), roots: handle.child ? [handle.child.pid] : [], intervalMs: 1000 });
  tracker.begin();
  for (let i = 1; i <= rounds; i++) {
    let list = (await page.evaluate(CANDIDATES)).filter((c) => !BLOCK.test(c.name));
    for (const c of list) discovered.set(c.name, (discovered.get(c.name) ?? 0));
    if (!list.length) { await page.keyboard.press('Escape'); escapes++; await sleep(300); list = (await page.evaluate(CANDIDATES)).filter((c) => !BLOCK.test(c.name)); }
    if (!list.length) { rows.push({ i, skipped: 'no safe control visible' }); continue; }
    const c = r.pick(list); discovered.set(c.name, discovered.get(c.name) + 1);
    const mark = await page.evaluate('performance.now()');
    const t = now();
    try { await page.mouse.click(c.x, c.y); } catch { errors++; }
    const after = await page.evaluate(AFTER).catch(() => ({ frameAfterDown: null }));
    const wall = now() - t;
    await sleep(120);
    const ev = await page.evaluate(`window.__r3.events.filter((e) => e.start >= ${mark})`).catch(() => []);
    const worst = ev.reduce((a, e) => (e.duration > (a?.duration ?? -1) ? e : a), null);
    const row = { i, name: c.name, eventMs: worst ? Math.round(worst.duration) : '<16', delayMs: worst ? Math.round(worst.delay) : null, processingMs: worst ? Math.round(worst.processing) : null, frameAfterDownMs: after.frameAfterDown == null ? null : Math.round(after.frameAfterDown), clickRoundTripMs: Math.round(wall) };
    rows.push(row); await rec.log({ scenario: `ui-${mode}`, ...row });
    if (new URL(page.url()).origin !== home) { navigations++; await page.goBack().catch(() => {}); await sleep(500); await page.evaluate(OBSERVE).catch(() => {}); }
    if (r.next() < 0.5) { await page.keyboard.press('Escape').catch(() => {}); escapes++; }
    if (i === 1 || i % 25 === 0 || i === rounds) { const m = await metrics(); heap.push({ i, heapMB: Math.round(m.JSHeapUsedSize / 2 ** 20 * 10) / 10, nodes: m.Nodes, listeners: m.JSEventListeners, layouts: m.LayoutCount }); }
    await sleep(r.int(150, 600));
  }
  const res = await tracker.end();
  summary.idleEnd = await idle(30000);
  stop = true; await writer;
  const measured = rows.filter((x) => !x.skipped);
  const ms = measured.map((x) => (typeof x.eventMs === 'number' ? x.eventMs : 8));
  summary.result = {
    planned: rounds, completed: measured.length, skipped: rows.length - measured.length, errors, navigations, escapes,
    // Event Timing reports only interactions of 16 ms or more; shorter ones count as 8 ms here.
    eventMs: stats(ms), over100ms: ms.filter((x) => x > 100).length, over200ms: ms.filter((x) => x > 200).length, under16ms: measured.filter((x) => x.eventMs === '<16').length,
    frameAfterDownMs: stats(measured.map((x) => x.frameAfterDownMs).filter((x) => x != null)),
    slowest: [...measured].filter((x) => typeof x.eventMs === 'number').sort((a, b) => b.eventMs - a.eventMs).slice(0, 8),
    heap, heapMBPerRound: slope(heap.map((h) => [h.i, h.heapMB])), nodesPerRound: slope(heap.map((h) => [h.i, h.nodes])),
    processes: { cpuMs: res.cpuMs, peakKB: res.peakConcurrentKB, byName: res.byName },
    controls: Object.fromEntries([...discovered.entries()].sort((a, b) => b[1] - a[1]).slice(0, 60)),
  };
} catch (error) { summary.result = { fatal: sanitize(error.stack ?? error.message) }; exitCode = 1; }
finally {
  stop = true;
  if (handle) await handle.close();
  await p.stop().catch(() => {});
  sampler.stop();
}
await writeJSON(join(out, `${tag}.json`), summary);
console.log(JSON.stringify(summary.result, null, 1).slice(0, 3000));
process.exit(exitCode);
