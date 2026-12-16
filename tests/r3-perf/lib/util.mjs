// Shared helpers for the Haven R3 performance and stability harness.
// Test-only code: it never touches a real account, a real home directory or
// the network outside 127.0.0.1. Output is meant for public CI logs, so it
// carries no tokens, cookies, passwords or absolute paths.
import { createHash } from 'node:crypto';
import { mkdir, readdir, lstat, writeFile, appendFile } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { performance } from 'node:perf_hooks';

export const now = () => performance.now();
export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

export function parseArgs(argv) {
  const out = { _: [] };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a.startsWith('--')) {
      const [k, v] = a.slice(2).split('=', 2);
      if (v !== undefined) out[k] = v;
      else if (i + 1 < argv.length && !argv[i + 1].startsWith('--')) out[k] = argv[++i];
      else out[k] = true;
    } else out._.push(a);
  }
  return out;
}

// Deterministic PRNG so a failing random sequence can be replayed by seed.
export function rng(seed) {
  let s = (Number(seed) >>> 0) || 1;
  const next = () => {
    s = (s + 0x6D2B79F5) >>> 0;
    let t = s;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  return {
    next,
    int: (lo, hi) => lo + Math.floor(next() * (hi - lo + 1)),
    pick: (list) => list[Math.floor(next() * list.length)],
    weighted: (pairs) => {
      const total = pairs.reduce((n, [, w]) => n + w, 0);
      let x = next() * total;
      for (const [v, w] of pairs) { if ((x -= w) < 0) return v; }
      return pairs[pairs.length - 1][0];
    },
  };
}

export function stats(values) {
  const v = values.filter((x) => typeof x === 'number' && Number.isFinite(x)).sort((a, b) => a - b);
  if (!v.length) return { n: 0 };
  const q = (p) => {
    const i = (v.length - 1) * p;
    const lo = Math.floor(i), hi = Math.ceil(i);
    return v[lo] + (v[hi] - v[lo]) * (i - lo);
  };
  const mean = v.reduce((a, b) => a + b, 0) / v.length;
  const sd = Math.sqrt(v.reduce((a, b) => a + (b - mean) ** 2, 0) / Math.max(1, v.length - 1));
  const r = (x) => Math.round(x * 10) / 10;
  return { n: v.length, min: r(v[0]), p50: r(q(0.5)), p90: r(q(0.9)), p99: r(q(0.99)), max: r(v[v.length - 1]), mean: r(mean), sd: r(sd) };
}

// Least-squares slope of y over x (per unit of x), plus r^2, for leak checks.
export function slope(points) {
  const n = points.length;
  if (n < 3) return { n, slope: null, r2: null };
  const mx = points.reduce((a, p) => a + p[0], 0) / n;
  const my = points.reduce((a, p) => a + p[1], 0) / n;
  let sxy = 0, sxx = 0, syy = 0;
  for (const [x, y] of points) { sxy += (x - mx) * (y - my); sxx += (x - mx) ** 2; syy += (y - my) ** 2; }
  const b = sxx ? sxy / sxx : 0;
  return { n, slope: Math.round(b * 1000) / 1000, r2: sxx && syy ? Math.round(((sxy * sxy) / (sxx * syy)) * 1000) / 1000 : 0 };
}

export async function dirUsage(root) {
  let bytes = 0, files = 0, dirs = 0;
  async function walk(p) {
    let entries;
    try { entries = await readdir(p, { withFileTypes: true }); } catch { return; }
    for (const e of entries) {
      const full = join(p, e.name);
      try {
        const s = await lstat(full);
        if (s.isDirectory()) { dirs++; await walk(full); }
        else { files++; bytes += s.size; }
      } catch { /* raced with deletion */ }
    }
  }
  await walk(root);
  return { bytes, files, dirs };
}

export function digest(text) { return createHash('sha256').update(text).digest('hex').slice(0, 16); }

// Remove anything that could identify a machine, a session or a secret.
const secretPatterns = [
  [/#[A-Za-z0-9_\-]{8,}/g, '#[redacted]'],
  [/([?&](?:token|key|code|session|sig)[^=]*=)[^&\s"']+/gi, '$1[redacted]'],
  [/(cookie|token|password|secret|authorization)("?\s*[:=]\s*"?)[^\s",}]+/gi, '$1$2[redacted]'],
  [/[A-Za-z]:\\Users\\[^\\\s"]+/g, 'C:\\Users\\[user]'],
  [/\/home\/[^/\s"]+/g, '/home/[user]'],
  [/\/Users\/[^/\s"]+/g, '/Users/[user]'],
];
export function sanitize(text) {
  let t = String(text ?? '');
  for (const [re, rep] of secretPatterns) t = t.replace(re, rep);
  return t.length > 2000 ? t.slice(0, 2000) + '…' : t;
}

export class Recorder {
  constructor(file) { this.file = file; this.events = []; }
  async init() { await mkdir(dirname(this.file), { recursive: true }); await writeFile(this.file, ''); }
  async log(event) {
    const line = JSON.stringify({ t: new Date().toISOString(), ...event });
    this.events.push(line);
    await appendFile(this.file, line + '\n');
  }
}

export async function writeJSON(file, value) {
  await mkdir(dirname(file), { recursive: true });
  await writeFile(file, JSON.stringify(value, null, 2) + '\n');
}

export function fail(message) { const e = new Error(message); e.harness = true; return e; }
