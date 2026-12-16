// Drive one isolated Haven profile through the same entry points the native
// shells use: `<backend> desktop --json` (desktop gateway), session login,
// local workbench selection, local test account, and `prepare-update --json`.
// Profiles live under a disposable HOME. Only fictional usernames and random
// passwords are used; none of them is printed.
import { spawn } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { mkdir, readFile, writeFile, stat } from 'node:fs/promises';
import { join } from 'node:path';
import { now, sleep, digest, fail, sanitize } from './util.mjs';

export function newPassword() { return 'Fx-' + randomBytes(18).toString('base64url'); }

export function run(binary, args, { env, timeout = 120000 } = {}) {
  return new Promise((resolve) => {
    const started = now();
    const child = spawn(binary, args, { env, stdio: ['ignore', 'pipe', 'pipe'], windowsHide: true });
    let out = '', err = '';
    child.stdout.on('data', (d) => { out += d; if (out.length > 1 << 20) child.kill(); });
    child.stderr.on('data', (d) => { err = (err + d).slice(-4096); });
    const timer = setTimeout(() => { try { child.kill('SIGKILL'); } catch { /* gone */ } }, timeout);
    child.on('error', (error) => { clearTimeout(timer); resolve({ code: -1, signal: null, out, err: String(error.message), ms: now() - started, pid: child.pid }); });
    child.on('close', (code, signal) => { clearTimeout(timer); resolve({ code, signal, out, err, ms: now() - started, pid: child.pid }); });
  });
}

// One Haven profile. kind 'main' uses <home>/profile; kind 'env' creates an
// independent account environment <home>/.nativecage/a/<12 hex>/ the way the
// native launchers do (manifest id == directory name, version 1).
export class Profile {
  constructor({ home, backend, label, kind = 'main', extraEnv = {}, inheritEnv = false }) {
    Object.assign(this, { home, backend, label, kind, extraEnv, inheritEnv });
    this.password = newPassword();
    this.username = 'Fictional ' + label;
    this.cookie = null; this.origin = null; this.generation = null;
  }

  async prepare() {
    if (this.kind === 'env') {
      const id = randomBytes(6).toString('hex');
      this.dir = join(this.home, '.nativecage', 'a', id);
      await mkdir(this.dir, { recursive: true, mode: 0o700 });
      await writeFile(join(this.dir, 'account-environment.json'), JSON.stringify({ id, name: this.username, version: 1 }), { mode: 0o600 });
    } else {
      this.dir = join(this.home, 'profile');
      await mkdir(this.dir, { recursive: true, mode: 0o700 });
    }
    this.config = join(this.dir, 'config.json');
    return this;
  }

  env() {
    // GUI tests run the native window with the runner's own environment and
    // only NATIVECAGE_CONFIG changed, exactly as the build acceptance does, so
    // the harness must reach that window's backend with the same environment.
    if (this.inheritEnv) return { ...process.env, NATIVECAGE_CONFIG: this.config, ...this.extraEnv };
    const keep = ['SYSTEMROOT', 'WINDIR', 'SYSTEMDRIVE', 'PROGRAMFILES', 'PROGRAMFILES(X86)', 'PROGRAMDATA', 'COMSPEC', 'PATH', 'PATHEXT', 'TEMP', 'TMP', 'TMPDIR', 'LANG', 'LANGUAGE', 'USER', 'USERNAME', 'LOGNAME', 'DISPLAY', 'XDG_RUNTIME_DIR', 'DBUS_SESSION_BUS_ADDRESS', 'WAYLAND_DISPLAY'];
    const e = {};
    for (const [k, v] of Object.entries(process.env)) if (keep.includes(k.toUpperCase())) e[k] = v;
    // Same isolation as cmd/accountcheck: every per-user location points into
    // the disposable home, so nothing reads or writes the runner's own profile.
    Object.assign(e, { HOME: this.home, USERPROFILE: this.home, LOCALAPPDATA: join(this.home, 'AppData', 'Local'), APPDATA: join(this.home, 'AppData', 'Roaming'), NATIVECAGE_CONFIG: this.config }, this.extraEnv);
    return e;
  }

  async controlPid() {
    for (const file of [join(this.dir, 'desktop-entry', 'control.json'), join(this.dir, 'control.json')]) {
      try { const c = JSON.parse(await readFile(file, 'utf8')); const pid = c.pid ?? c.PID; if (pid) return { file: file.endsWith(join('desktop-entry', 'control.json')) ? 'gateway' : 'workload', pid }; } catch { /* absent */ }
    }
    return null;
  }

  async pids() {
    const out = {};
    for (const [name, file] of [['gateway', join(this.dir, 'desktop-entry', 'control.json')], ['workload', join(this.dir, 'control.json')]]) {
      try { const c = JSON.parse(await readFile(file, 'utf8')); out[name] = c.pid ?? c.PID ?? null; } catch { out[name] = null; }
    }
    return out;
  }

  // Start (or reuse) the desktop gateway. Returns timings; never the URL.
  async start({ timeout = 180000 } = {}) {
    const t0 = now();
    const r = await run(this.backend, ['desktop', '--json'], { env: this.env(), timeout });
    const timing = { desktopMs: Math.round(r.ms), code: r.code };
    let entry;
    try { entry = JSON.parse(r.out); } catch { throw fail(`${this.label}: desktop --json returned no JSON (exit ${r.code})`); }
    if (r.code !== 0 || entry.status !== 'ready') throw fail(`${this.label}: desktop --json status ${entry.status ?? 'unknown'} exit ${r.code}`);
    const url = new URL(entry.url);
    this.origin = url.origin;
    this.generation = null;
    const t1 = now();
    const res = await fetch(this.origin + '/api/session', { method: 'POST', redirect: 'error', headers: { Origin: this.origin, 'Content-Type': 'application/json' }, body: JSON.stringify({ token: url.hash.slice(1) }) });
    if (!res.ok) throw fail(`${this.label}: session login ${res.status}`);
    this.cookie = res.headers.get('set-cookie')?.split(';')[0];
    if (!this.cookie) throw fail(`${this.label}: no session cookie`);
    timing.sessionMs = Math.round(now() - t1);
    // Each launch starts at the environment picker; choose this computer, as
    // the native window does, and wait for the local workbench to connect.
    const t2 = now();
    await this.select(timing);
    timing.localMs = Math.round(now() - t2);
    timing.totalMs = Math.round(now() - t0);
    return timing;
  }

  // Choose "this computer" in the gateway, as the window does, or reconnect a
  // failed local connection. Fills timing.reconnect.
  async select(timing = {}) {
    let ctx = await this.api('client/context');
    // A window opened just before may still be choosing "this computer"
    // itself; the gateway then answers 409 to a second candidate. Wait for
    // the window's choice to settle instead of competing with it.
    const settle = now() + 60000;
    while (ctx.candidate && ctx.candidate.connection?.state !== 'failed' && now() < settle) { await sleep(250); ctx = await this.api('client/context'); }
    // A workbench that ended unexpectedly leaves the gateway in local mode with
    // a failed connection; the window then offers "reconnect", which is a new
    // local candidate. Do the same and record that it was needed.
    timing.reconnect = ctx.mode === 'local' && ctx.connection?.state !== 'connected';
    if (ctx.mode !== 'local' || timing.reconnect) {
      const pending = await this.api('client/candidate', { connection_id: ctx.connection_id, mode: 'local' });
      const deadline = now() + 60000;
      for (;;) {
        const c = await this.api('client/context');
        const state = c.candidate?.connection?.state;
        if (state === 'connected') break;
        if (state === 'failed' || now() > deadline) throw fail(`${this.label}: local workbench state ${state}`);
        await sleep(50);
      }
      ctx = await this.api('client/commit', { connection_id: ctx.connection_id, candidate_id: pending.id, local_action: 'auto' });
      if (ctx.mode !== 'local') throw fail(`${this.label}: local workbench not selected`);
    }
    this.generation = ctx.connection_id;
    return timing;
  }

  // After an unexpected exit the gateway can still report "connected" for a
  // moment (requests then fail with 502/409) before it marks the connection
  // failed. Wait for a usable workbench, reconnecting like the window does.
  // Returns { ms, reconnects, sawErrors }.
  async usable({ timeout = 30000 } = {}) {
    const t = now(); let reconnects = 0, sawErrors = 0;
    for (;;) {
      const who = await this.request('account', undefined, { raw: true }).catch(() => ({ status: 0 }));
      if (who.status === 200) return { ms: Math.round(now() - t), reconnects, sawErrors };
      sawErrors++;
      const ctx = await this.request('client/context', undefined, { raw: true }).catch(() => ({ status: 0 }));
      if (ctx.status === 200 && (ctx.data.mode !== 'local' || ctx.data.connection?.state === 'failed' || ctx.data.connection?.state === 'disconnected')) {
        reconnects++; this.generation = null; await this.select({});
      }
      if (now() - t > timeout) throw fail(`${this.label}: workbench not usable after ${timeout} ms`);
      await sleep(200);
    }
  }

  async request(path, body, { method, expect, raw = false, cookie } = {}) {
    const headers = { Origin: this.origin };
    const c = cookie === undefined ? this.cookie : cookie;
    if (c) headers.Cookie = c;
    if (body !== undefined) headers['Content-Type'] = 'application/json';
    if (this.generation) headers['X-Cage-Connection'] = this.generation;
    const t = now();
    const res = await fetch(this.origin + '/api/' + path, { method: method ?? (body === undefined ? 'GET' : 'POST'), redirect: 'error', headers, body: body === undefined ? undefined : JSON.stringify(body), signal: AbortSignal.timeout(30000) });
    const text = await res.text();
    const ms = now() - t;
    let data = null; try { data = JSON.parse(text); } catch { data = null; }
    if (expect !== undefined && res.status !== expect) throw fail(`${this.label}: ${path} returned ${res.status}, expected ${expect}`);
    return raw ? { status: res.status, data, ms } : data;
  }

  async api(path, body) {
    const r = await this.request(path, body, { raw: true });
    if (r.status < 200 || r.status >= 300) throw fail(`${this.label}: ${path} returned ${r.status}`);
    return r.data;
  }

  async ensureAccount() {
    const account = await this.api('account');
    if (!account.exists) {
      const created = await this.api('account/create', { username: this.username, password: this.password, confirm_password: this.password });
      if (!created.unlocked || created.username !== this.username) throw fail(`${this.label}: account not created`);
      return 'created';
    }
    if (!account.unlocked) await this.unlock();
    return 'unlocked';
  }

  async unlock(password = this.password) {
    // The backend refuses every attempt for one second after a wrong password.
    for (let attempt = 0; attempt < 3; attempt++) {
      const r = await this.request('account/unlock', { password }, { raw: true });
      if (r.status === 200) return r.data;
      if (password !== this.password) return r;
      await sleep(1100);
    }
    throw fail(`${this.label}: unlock failed`);
  }

  async lock() { return this.request('account/lock', {}, { raw: true }); }

  async whoami() {
    const r = await this.request('account', undefined, { raw: true });
    return { status: r.status, username: r.data?.username ?? null, unlocked: r.data?.unlocked ?? null, exists: r.data?.exists ?? null };
  }

  async writeProgress(n) {
    const value = `https://example.org/${encodeURIComponent(this.label)}/progress/${n}`;
    const r = await this.request('agent/settings', { patch: { browser_home_url: value } }, { raw: true });
    const ok = r.status === 200 && r.data?.browser_home_url === value;
    // Why a write was refused, so a failure can be told apart from a conflict.
    const reason = ok ? undefined : sanitize(String(r.data?.error ?? r.data?.message ?? (r.status === 200 ? 'value not stored' : ''))).slice(0, 200);
    return { status: r.status, ok, value, ms: r.ms, reason };
  }

  async readProgress() {
    const r = await this.request('settings', undefined, { raw: true });
    return { status: r.status, value: r.data?.browser_home_url ?? null };
  }

  async stop({ timeout = 120000 } = {}) {
    const r = await run(this.backend, ['prepare-update', '--json'], { env: this.env(), timeout });
    let status = null; try { status = JSON.parse(r.out).status ?? null; } catch { /* keep null */ }
    this.cookie = null; this.generation = null;
    return { ms: Math.round(r.ms), code: r.code, status };
  }

  async fingerprint() {
    const out = {};
    for (const name of ['account.json', 'workbench.json', 'config.json', 'environment.json', 'account-environment.json', 'account-owner.json', 'claude-accounts.json']) {
      try { out[name] = digest(await readFile(join(this.dir, name))); } catch { out[name] = null; }
    }
    return out;
  }

  async exists(path) { try { await stat(path); return true; } catch { return false; } }
}
