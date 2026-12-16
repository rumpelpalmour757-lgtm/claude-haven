// Cross-platform process sampling for the harness. Every snapshot returns
// processes as { key, pid, ppid, name, path, cpuMs, rssKB, peakKB, privKB,
// handles, threads, exited }. Linux reads /proc, macOS runs ps, Windows keeps a
// PowerShell helper (win-sampler.ps1) that also reports the final counters of
// processes that exited between samples.
import { readdir, readFile, readlink } from 'node:fs/promises';
import { spawn, execFile } from 'node:child_process';
import { basename, dirname, join, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
import { createInterface } from 'node:readline';
import { now, sleep } from './util.mjs';

const here = dirname(fileURLToPath(import.meta.url));
let clockTicks = 100, pageKB = 4;

async function linuxSnapshot() {
  const out = [];
  for (const name of await readdir('/proc')) {
    if (!/^\d+$/.test(name)) continue;
    try {
      const stat = await readFile(`/proc/${name}/stat`, 'utf8');
      const r = stat.slice(stat.lastIndexOf(')') + 2).split(' ');
      // Fields after "pid (comm) ": state=0 ppid=1 ... utime=11 stime=12 ... starttime=19 vsize=20 rss=21
      const p = { pid: Number(name), ppid: Number(r[1]), cpuMs: ((Number(r[11]) + Number(r[12])) * 1000) / clockTicks, rssKB: Number(r[21]) * pageKB, start: r[19], created: Number(r[19]) || 0, exited: false };
      p.key = `${p.pid}:${p.start}`;
      p.name = stat.slice(stat.indexOf('(') + 1, stat.lastIndexOf(')'));
      try { p.path = await readlink(`/proc/${name}/exe`); } catch { p.path = ''; }
      out.push(p);
    } catch { /* exited during the scan */ }
  }
  return out;
}

async function linuxDetails(p) {
  try {
    const status = await readFile(`/proc/${p.pid}/status`, 'utf8');
    const m = (k) => { const x = status.match(new RegExp(`^${k}:\\s+(\\d+)`, 'm')); return x ? Number(x[1]) : null; };
    p.peakKB = m('VmHWM'); p.threads = m('Threads'); p.privKB = (m('RssAnon') ?? 0) + (m('RssShmem') ?? 0);
    p.handles = (await readdir(`/proc/${p.pid}/fd`)).length;
  } catch { /* exited */ }
}

function macCPU(text) {
  // ps time: [[dd-]hh:]mm:ss.cc
  let days = 0, t = text.trim();
  if (t.includes('-')) { const [d, rest] = t.split('-'); days = Number(d); t = rest; }
  const parts = t.split(':').map(Number);
  let sec = 0; for (const x of parts) sec = sec * 60 + x;
  return (days * 86400 + sec) * 1000;
}

function macSnapshot() {
  return new Promise((resolve) => {
    execFile('/bin/ps', ['-axww', '-o', 'pid=,ppid=,rss=,time=,lstart=,comm='], { maxBuffer: 16 << 20 }, (error, stdout) => {
      const out = [];
      if (!error) for (const line of stdout.split('\n')) {
        // lstart is 5 tokens: "Wed Dec 16 16:01:02 2026"
        const m = line.trim().match(/^(\d+)\s+(\d+)\s+(\d+)\s+(\S+)\s+(\S+\s+\S+\s+\d+\s+\S+\s+\d+)\s+(.*)$/);
        if (!m) continue;
        const path = m[6];
        out.push({ pid: Number(m[1]), ppid: Number(m[2]), rssKB: Number(m[3]), cpuMs: macCPU(m[4]), key: `${m[1]}:${m[5]}`, created: Date.parse(m[5]) || 0, path, name: basename(path), exited: false });
      }
      resolve(out);
    });
  });
}

class WindowsHelper {
  async start() {
    this.child = spawn('pwsh', ['-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', join(here, 'win-sampler.ps1')], { stdio: ['pipe', 'pipe', 'inherit'], windowsHide: true });
    this.lines = createInterface({ input: this.child.stdout });
    this.queue = [];
    this.lines.on('line', (line) => { const w = this.queue.shift(); if (w) w(line); });
    const first = await new Promise((r) => this.queue.push(r));
    if (first.trim() !== 'ready') throw new Error('Windows sampler did not start');
  }
  async snapshot() {
    const line = await new Promise((r) => { this.queue.push(r); this.child.stdin.write('s\n'); });
    const rows = JSON.parse(line);
    return rows.map(([pid, ppid, name, path, created, cpuMs, rssKB, peakKB, privKB, handles, threads, exited]) => ({ key: `${pid}:${created}`, created: Number(created) || 0, pid, ppid, name, path, cpuMs: cpuMs < 0 ? null : cpuMs, rssKB, peakKB, privKB, handles, threads, exited: exited === 1 }));
  }
  async command(text) {
    const line = await new Promise((r) => { this.queue.push(r); this.child.stdin.write(text + '\n'); });
    return JSON.parse(line);
  }
  stop() { try { this.child.stdin.write('q\n'); this.child.stdin.end(); } catch { /* gone */ } }
}

export class Sampler {
  async start() {
    if (process.platform === 'win32') { this.win = new WindowsHelper(); await this.win.start(); }
    if (process.platform === 'linux') {
      await new Promise((r) => execFile('getconf', ['CLK_TCK'], (e, o) => { if (!e) clockTicks = Number(o) || 100; r(); }));
      await new Promise((r) => execFile('getconf', ['PAGESIZE'], (e, o) => { if (!e) pageKB = (Number(o) || 4096) / 1024; r(); }));
    }
    return this;
  }
  async snapshot() {
    if (process.platform === 'win32') return this.win.snapshot();
    if (process.platform === 'darwin') return macSnapshot();
    return linuxSnapshot();
  }
  // Windows only: { alive, window, responding, titled }.
  async window(pid, close = false) { return this.win ? this.win.command(`${close ? 'c' : 'w'} ${pid}`) : null; }
  // Windows only: the plain words of a process's command line, nothing else.
  async args(pid) { return this.win ? ((await this.win.command(`a ${pid}`))?.args ?? []) : []; }
  stop() { this.win?.stop(); }
}

const lower = (s) => (process.platform === 'win32' || process.platform === 'darwin' ? String(s || '').toLowerCase() : String(s || ''));

// Follows the application's processes: everything whose image lives under one
// of `prefixes`, every descendant of `roots` (pids the harness spawned), and
// every descendant of a tracked process. Processes listed in `exclude` (keys)
// are ignored, so a long-running peer (A in an A/B test) can be left out.
// True when parent was created no later than child (both times known).
function bornBefore(parent, child) {
  return parent.created > 0 && child.created > 0 && parent.created <= child.created;
}

export class Tracker {
  constructor(sampler, { prefixes = [], roots = [], intervalMs = 200, detail = true } = {}) {
    this.sampler = sampler;
    this.prefixes = prefixes.map((p) => lower(p.endsWith(sep) ? p : p + sep));
    this.roots = new Set(roots);
    this.intervalMs = intervalMs; this.detail = detail;
    this.reset();
  }
  reset() {
    this.procs = new Map(); this.series = []; this.peakConcurrentKB = 0; this.samples = 0; this.exclude = this.exclude ?? new Set();
  }
  addRoot(pid) { this.roots.add(pid); }
  owns(p) { return this.prefixes.some((x) => lower(p.path).startsWith(x)); }
  async sample() {
    const list = await this.sampler.snapshot();
    const byPid = new Map(list.filter((p) => !p.exited).map((p) => [p.pid, p]));
    const tracked = new Set();
    for (const p of list) {
      if (this.exclude.has(p.key)) continue;
      if (this.procs.has(p.key) || this.roots.has(p.pid) || this.owns(p)) tracked.add(p.key);
    }
    // Descendants: walk parents until a tracked ancestor is found.
    for (const p of list) {
      if (tracked.has(p.key) || this.exclude.has(p.key)) continue;
      // A process id can be reused: on Windows csrss.exe and wininit.exe keep
      // the id of a parent that exited at boot, and a later process of ours can
      // get that id. Only follow a parent created no later than its child.
      let child = p, q = byPid.get(p.ppid), hops = 0;
      while (q && hops++ < 32) {
        if (!bornBefore(q, child)) break;
        if (tracked.has(q.key) || this.roots.has(q.pid)) { tracked.add(p.key); break; }
        child = q; q = byPid.get(q.ppid);
      }
    }
    let concurrent = 0;
    const t = now();
    for (const p of list) {
      if (!tracked.has(p.key)) continue;
      if (process.platform === 'linux' && !p.exited && this.detail) await linuxDetails(p);
      let rec = this.procs.get(p.key);
      if (!rec) { rec = { name: p.name, pid: p.pid, ppid: p.ppid ?? null, firstMs: t, cpu0: p.cpuMs ?? 0, cpu: p.cpuMs ?? 0, rssKB: 0, peakKB: 0, privKB: 0, handles: 0, threads: 0, alive: true, firstSample: this.samples }; this.procs.set(p.key, rec); }
      if (p.cpuMs != null) rec.cpu = Math.max(rec.cpu, p.cpuMs);
      if (!p.exited) {
        rec.rssKB = p.rssKB; rec.lastMs = t; concurrent += p.rssKB || 0;
        rec.peakKB = Math.max(rec.peakKB, p.peakKB ?? 0, p.rssKB ?? 0);
        rec.privKB = Math.max(rec.privKB, p.privKB ?? 0);
        rec.handles = Math.max(rec.handles, p.handles ?? 0);
        rec.threads = Math.max(rec.threads, p.threads ?? 0);
        rec.curHandles = p.handles ?? null; rec.curThreads = p.threads ?? null;
      } else {
        rec.peakKB = Math.max(rec.peakKB, p.peakKB ?? 0);
        rec.alive = false;
      }
    }
    // Linux and macOS report nothing for a process that has gone: mark it.
    if (process.platform !== 'win32') {
      const live = new Set(list.map((p) => p.key));
      for (const [key, rec] of this.procs) if (!live.has(key)) rec.alive = false;
    }
    this.samples++;
    this.peakConcurrentKB = Math.max(this.peakConcurrentKB, concurrent);
    const watched = {};
    if (this.watch) for (const p of list) if (!p.exited && this.watch.has(p.pid)) watched[p.pid] = { rssKB: p.rssKB, handles: p.handles ?? null, threads: p.threads ?? null };
    this.series.push({ t, watched, concurrentKB: concurrent, count: [...this.procs.values()].filter((r) => r.alive).length, handles: [...this.procs.values()].filter((r) => r.alive).reduce((a, r) => a + (r.curHandles ?? 0), 0), threads: [...this.procs.values()].filter((r) => r.alive).reduce((a, r) => a + (r.curThreads ?? 0), 0) });
    return concurrent;
  }
  begin() {
    this.reset();
    this.running = true;
    this.loop = (async () => { while (this.running) { const t = now(); await this.sample(); await sleep(Math.max(0, this.intervalMs - (now() - t))); } })();
  }
  async end() {
    this.running = false; await this.loop; await this.sample();
    return this.summary();
  }
  summary() {
    const byName = {};
    let cpuMs = 0;
    const startedHere = (r) => r.firstSample > 0;
    for (const r of this.procs.values()) {
      // A process first seen after the window opened started inside it: count
      // all its CPU. One that existed already: count only what it used since.
      const used = startedHere(r) ? r.cpu : r.cpu - r.cpu0;
      cpuMs += used;
      const b = (byName[r.name] ??= { count: 0, cpuMs: 0, peakKB: 0, privKB: 0, handles: 0, threads: 0, alive: 0 });
      b.count++; b.cpuMs += used; b.peakKB = Math.max(b.peakKB, r.peakKB); b.privKB = Math.max(b.privKB, r.privKB); b.handles = Math.max(b.handles, r.handles); b.threads = Math.max(b.threads, r.threads); if (r.alive) b.alive++;
    }
    for (const b of Object.values(byName)) b.cpuMs = Math.round(b.cpuMs);
    return { samples: this.samples, processes: this.procs.size, cpuMs: Math.round(cpuMs), peakConcurrentKB: this.peakConcurrentKB, aliveAtEnd: [...this.procs.values()].filter((r) => r.alive).map((r) => r.name), aliveDetail: [...this.procs.values()].filter((r) => r.alive).map((r) => ({ name: r.name, pid: r.pid, ppid: r.ppid })), byName };
  }
}

// Processes from the given install prefixes that are still alive, e.g. after a
// stop: leftovers. Returns names only.
export async function leftovers(sampler, prefixes, { exclude = new Set(), graceMs = 3000 } = {}) {
  const t = new Tracker(sampler, { prefixes, detail: false });
  t.exclude = exclude;
  const deadline = now() + graceMs;
  let names = [];
  for (;;) {
    const list = await sampler.snapshot();
    names = list.filter((p) => !p.exited && !exclude.has(p.key) && t.owns(p)).map((p) => p.name);
    if (!names.length || now() > deadline) return names;
    await sleep(250);
  }
}

export async function keysOf(sampler, pids) {
  const list = await sampler.snapshot();
  return new Set(list.filter((p) => pids.includes(p.pid) && !p.exited).map((p) => p.key));
}
