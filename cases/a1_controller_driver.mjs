#!/usr/bin/env node
/**
 * Controllable-order driver for A1 (#19) using REAL account-lock.mjs, REAL api.js,
 * REAL client-context.mjs, and a real EventTarget window boundary.
 *
 * Only network boundary (fetch, XMLHttpRequest) and optional native bridge
 * (window.cageNativeBridge) are controllable test doubles. Product controller,
 * api.js event dispatch, and client-context logic execute untouched.
 *
 * Usage:
 *   node cases/a1_controller_driver.mjs --worktree <dir> --phase <before|candidate|neg_control> --round <2|3|4|9> --batch <id> --out-runs <jsonl> --out-log <log> [--only <caseId>] [--seed <int>]
 */
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { pathToFileURL } from "node:url";

function parseArgs(argv) {
  const out = {};
  for (let i = 0; i < argv.length; i++) {
    if (argv[i].startsWith("--")) {
      const k = argv[i].slice(2);
      const v = argv[i + 1];
      if (!v || v.startsWith("--")) out[k] = true;
      else { out[k] = v; i++; }
    }
  }
  return out;
}

const CLI = parseArgs(process.argv.slice(2));
const WORKTREE = path.resolve(CLI.worktree);
const PHASE = CLI.phase || "candidate";
const ROUND = Number(CLI.round || 3);
const BATCH_ID = CLI.batch || `batch-r${ROUND}-${PHASE}`;
const SEED = Number(CLI.seed || 2026121801);
const COMMIT = CLI.commit || "0a9f2a3d609cd27f724a75d500eb4ce5c84e4707";
const PATCH_HASH = CLI["patch-hash"] || "none";
const ONLY = CLI.only || null;

const deferred = () => {
  let resolve, reject;
  const promise = new Promise((ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
};
const settled = () => new Promise((r) => setTimeout(r, 0));
const hashStr = (s) => crypto.createHash("sha256").update(String(s)).digest("hex").slice(0, 16);

// Install controllable browser-like globals BEFORE importing real api.js & client-context.mjs
const winTarget = new EventTarget();
const dispatchedEvents = [];
const origDispatch = winTarget.dispatchEvent.bind(winTarget);
winTarget.dispatchEvent = (ev) => {
  dispatchedEvents.push({
    type: ev.type,
    detail: ev.detail ? { ...ev.detail } : null,
    ts: Date.now(),
  });
  return origDispatch(ev);
};
globalThis.window = winTarget;
globalThis.location = { origin: "http://127.0.0.1:4173", protocol: "http:", host: "127.0.0.1:4173", pathname: "/", hash: "" };
globalThis.document = { hidden: false };
globalThis.localStorage = { getItem: () => null, setItem: () => {} };

const pendingFetches = [];
const pendingXhrs = [];
const fetchHistory = [];
let nativeHandler = null;

function makeResponse(status, body, contentType = "application/json") {
  const text = typeof body === "string" ? body : JSON.stringify(body);
  return {
    ok: status >= 200 && status < 300,
    status,
    headers: { get: (k) => (k.toLowerCase() === "content-type" ? contentType : "") },
    text: async () => text,
    json: async () => JSON.parse(text),
  };
}

globalThis.fetch = (url, options = {}) => {
  const d = deferred();
  const entry = {
    url: String(url),
    method: options.method || "GET",
    headers: options.headers || {},
    body: options.body,
    signal: options.signal,
    respond: (status, body, ct) => d.resolve(makeResponse(status, body, ct)),
    failNetwork: (err) => d.reject(err),
  };
  if (options.signal) {
    if (options.signal.aborted) {
      d.reject(options.signal.reason || new DOMException("Aborted", "AbortError"));
      return d.promise;
    }
    options.signal.addEventListener("abort", () => {
      d.reject(options.signal.reason || new DOMException("Aborted", "AbortError"));
    }, { once: true });
  }
  pendingFetches.push(entry);
  fetchHistory.push({ url: entry.url, method: entry.method, conn: entry.headers["X-Cage-Connection"] || "" });
  return d.promise;
};

globalThis.XMLHttpRequest = class MockXHR {
  constructor() {
    this.headers = {};
    this.upload = {};
    this.status = 0;
    this.responseText = "";
    this.aborted = false;
  }
  open(method, url) { this.method = method; this.url = String(url); }
  setRequestHeader(k, v) { this.headers[k] = v; }
  getResponseHeader(k) { return k.toLowerCase() === "content-type" ? "application/json" : ""; }
  abort() {
    this.aborted = true;
    this.onabort?.();
  }
  send(file) {
    this.file = file;
    pendingXhrs.push({
      xhr: this,
      url: this.url,
      headers: this.headers,
      respond: (status, body) => {
        if (this.aborted) return;
        this.status = status;
        this.responseText = typeof body === "string" ? body : JSON.stringify(body);
        this.onload?.();
      },
      failNetwork: () => {
        if (this.aborted) return;
        this.onerror?.();
      },
    });
  }
};

function setNativeBridge(fn) {
  nativeHandler = fn;
  if (fn) {
    winTarget.cageNativeBridge = { postMessage: (msg) => fn(msg) };
  } else {
    delete winTarget.cageNativeBridge;
  }
}

// Import REAL product modules from target worktree
const clientCtxMod = await import(pathToFileURL(path.join(WORKTREE, "ui/src/client-context.mjs")).href);
const accountLockMod = await import(pathToFileURL(path.join(WORKTREE, "ui/src/account-lock.mjs")).href);
const apiMod = await import(pathToFileURL(path.join(WORKTREE, "ui/src/api.js")).href);

function nextFetch(urlMatch) {
  const idx = pendingFetches.findIndex((f) => (typeof urlMatch === "string" ? f.url === urlMatch : urlMatch.test(f.url)));
  if (idx === -1) throw new Error(`No pending fetch matching ${urlMatch}; pending=${JSON.stringify(pendingFetches.map((x) => x.url))}`);
  return pendingFetches.splice(idx, 1)[0];
}
function nextXhr(urlMatch) {
  const idx = pendingXhrs.findIndex((x) => (typeof urlMatch === "string" ? x.url === urlMatch : urlMatch.test(x.url)));
  if (idx === -1) throw new Error(`No pending XHR matching ${urlMatch}`);
  return pendingXhrs.splice(idx, 1)[0];
}

function resetNetwork() {
  pendingFetches.length = 0;
  pendingXhrs.length = 0;
  fetchHistory.length = 0;
  dispatchedEvents.length = 0;
  setNativeBridge(null);
}

// Mount a REAL AccountProvider-equivalent runtime (identical wiring to account.jsx!)
function mountRealController(connectionId = "conn-1") {
  resetNetwork();
  clientCtxMod.setClientContext({ mode: "local", connection_id: connectionId, desktop_gateway: true, client_platform: "windows" });

  let account = null;
  let error = "";
  let recovery = null;
  let missedRecovery = null;
  let deviceCheck = { key: "k", value: { supported: true } };
  let deviceNotice = "existing-device-notice";
  let logoutNotice = "existing-logout-notice";
  const frames = [];
  const update = (cur, next) => (typeof next === "function" ? next(cur) : next);

  const recordFrame = (tag) => {
    const scope = accountLockMod.accountFormScope(ctrl.state, account);
    frames.push({
      tag,
      unlocked: Boolean(account?.unlocked),
      binding: account?.device_binding ?? null,
      accountNull: account === null,
      recoveryVisible: Boolean(accountLockMod.visibleRecovery(ctrl.state, recovery, account)),
      deviceNotice,
      logoutNotice,
      formScope: scope,
      epoch: ctrl.state.epoch,
      generation: ctrl.state.generation ?? null,
      seq: ctrl.state.sequence,
    });
  };

  const ctrl = accountLockMod.createAccountController({
    api: apiMod.api,
    getConnectionId: () => clientCtxMod.getClientContext().connection_id,
    setAccount: (next) => { account = update(account, next); recordFrame("setAccount"); },
    setError: (next) => { error = update(error, next); },
    setRecovery: (next) => { recovery = update(recovery, next); recordFrame("setRecovery"); },
    setMissedRecovery: (next) => { missedRecovery = update(missedRecovery, next); },
    setDeviceCheck: (next) => { deviceCheck = update(deviceCheck, next); },
    setDeviceNotice: (next) => { deviceNotice = update(deviceNotice, next); },
    setLogoutNotice: (next) => { logoutNotice = update(logoutNotice, next); },
  });

  const unregister = accountLockMod.registerActiveAccountSession
    ? accountLockMod.registerActiveAccountSession(() => ({
        connectionId: clientCtxMod.getClientContext().connection_id,
        epoch: ctrl.state.epoch,
        generation: ctrl.state.generation,
        binding: ctrl.state.binding,
        unlocked: ctrl.state.unlocked,
      }))
    : () => {};

  const onLocked = (ev) => ctrl.locked(ev);
  const onExpired = (ev) => ctrl.expired?.(ev);
  winTarget.addEventListener("cage-account-locked", onLocked);
  if (ctrl.expired) winTarget.addEventListener("cage-session-expired", onExpired);

  return {
    ctrl,
    frames,
    get account() { return account; },
    get error() { return error; },
    get recovery() { return recovery; },
    get missedRecovery() { return missedRecovery; },
    get deviceCheck() { return deviceCheck; },
    get deviceNotice() { return deviceNotice; },
    get logoutNotice() { return logoutNotice; },
    get formScope() { return accountLockMod.accountFormScope(ctrl.state, account); },
    snapshot(point) {
      return {
        point,
        accountNull: account === null,
        unlocked: Boolean(account?.unlocked),
        binding: account?.device_binding ?? null,
        formScope: accountLockMod.accountFormScope(ctrl.state, account),
        recoveryNull: recovery === null,
        deviceCheckNull: deviceCheck === null,
        deviceNotice,
        logoutNotice,
        error,
        eventsCount: dispatchedEvents.length,
      };
    },
    async prime(view) {
      const p = ctrl.refresh();
      nextFetch("/api/account").respond(200, view);
      await p;
    },
    unmount() {
      unregister();
      ctrl.setActive?.(false);
      ctrl.state.sequence++;
      winTarget.removeEventListener("cage-account-locked", onLocked);
      if (ctrl.expired) winTarget.removeEventListener("cage-session-expired", onExpired);
    },
  };
}

const acctA_locked = { exists: true, unlocked: false, device_binding: "synth-binding-A", username: "", recovery_ready: true };
const acctA_unlocked = { exists: true, unlocked: true, device_binding: "synth-binding-A", username: "synth-user-A", recovery_ready: true };
const acctA_new = { exists: false, unlocked: false, device_binding: "synth-binding-A", username: "", recovery_ready: false };
const acctB_unlocked = { exists: true, unlocked: true, device_binding: "synth-binding-B", username: "synth-user-B", recovery_ready: true };
const acctB_locked = { exists: true, unlocked: false, device_binding: "synth-binding-B", username: "", recovery_ready: true };

const cases = [];

// --- Round 2 Harness Sanity ---
cases.push({
  case_id: "R2-HARNESS-CTRL",
  round: 2,
  domain: "401_renew",
  assertion_id: "A-R2-CTRL",
  event_order: "T0:prime->T1:refresh_start->T2:resolve->T3:idle->T4:second_refresh",
  expected: "T0..T4 snapshots captured with real api.js & real controller",
  async run() {
    const m = mountRealController("conn-r2");
    try {
      const t0 = m.snapshot("T0");
      await m.prime(acctA_locked);
      const t1 = m.snapshot("T1");
      const r = m.ctrl.refresh();
      const req = nextFetch("/api/account");
      const t2 = m.snapshot("T2");
      req.respond(200, acctA_unlocked);
      await r;
      const t4 = m.snapshot("T4");
      const ok = t0.accountNull && !t1.unlocked && t1.binding === "synth-binding-A" && !t2.unlocked && t4.unlocked && t4.binding === "synth-binding-A";
      return { ok, observed: { t0: t0.accountNull, t1: t1.binding, t4: t4.unlocked } };
    } finally { m.unmount(); }
  },
});

// --- Round 3: Final 401 + Stale In-Flight unlocked=true Refresh across ALL 3 Real Entrypoints ---
for (const entry of [
  { id: "R3-401-CREATE-REBOUND", action: "create", init: acctA_new, payload: { username: "synth-new", password: "SYNTH_PW_1", confirm_password: "SYNTH_PW_1" }, assertId: "A-R3-401-CREATE" },
  { id: "R3-401-UNLOCK-REBOUND", action: "unlock", init: acctA_locked, payload: { password: "SYNTH_PW_1" }, assertId: "A-R3-401-UNLOCK" },
  { id: "R3-401-RESET-REBOUND", action: "recovery-reset", init: acctA_locked, payload: { recovery_key: "SYNTH-REC-KEY", password: "SYNTH_PW_2", confirm_password: "SYNTH_PW_2" }, assertId: "A-R3-401-RESET" },
]) {
  cases.push({
    case_id: entry.id,
    round: 3,
    domain: "401_renew",
    assertion_id: entry.assertId,
    event_order: `T0:init->act(${entry.action})->inflight_refresh(/account)->T1:act_final_401->T2:stale_refresh_unlocked_true->T3:pre_next_poll->T4:fresh_login_refresh`,
    expected: "T1 immediately clears account/form/device; T2 stale unlocked=true NEVER exposes workspace; T4 fresh refresh recovers",
    async run() {
      const m = mountRealController("conn-r3");
      try {
        await m.prime(entry.init);
        const t0 = m.snapshot("T0");
        // Step 1: start real operation, hold reply
        const actPromise = m.ctrl.act(entry.action, entry.payload).then(() => ({ ok: true }), (e) => ({ ok: false, status: e.status }));
        const actReq = nextFetch(`/api/account/${entry.action}`);
        // Step 2: start /account status read while operation in flight, hold reply
        const staleRead = m.ctrl.refresh().catch(() => {});
        const staleReq = nextFetch("/api/account");
        // Step 3: finish operation with FINAL 401
        actReq.respond(401, "会话已失效", "text/plain");
        const actRes = await actPromise;
        await settled();
        const t1 = m.snapshot("T1");
        const frameMark = m.frames.length;
        // Step 5: release stale in-flight refresh with unlocked=true
        staleReq.respond(200, acctA_unlocked);
        await staleRead;
        await settled();
        const t2 = m.snapshot("T2");
        const exposedAfter401 = m.frames.slice(frameMark).some((f) => f.unlocked === true || f.accountNull === false);
        const t3 = m.snapshot("T3");
        // Step 7: fresh valid refresh recovers
        const freshRead = m.ctrl.refresh();
        nextFetch("/api/account").respond(200, acctB_unlocked);
        await freshRead;
        const t4 = m.snapshot("T4");

        const ok =
          !actRes.ok &&
          actRes.status === 401 &&
          t1.accountNull === true &&
          t1.formScope === null &&
          t1.deviceCheckNull === true &&
          t2.accountNull === true &&
          t2.unlocked === false &&
          exposedAfter401 === false &&
          t3.unlocked === false &&
          t4.unlocked === true &&
          t4.binding === "synth-binding-B";
        return { ok, observed: { actStatus: actRes.status, t0Unlocked: t0.unlocked, t1Null: t1.accountNull, t1Scope: t1.formScope, t2Null: t2.accountNull, t2Unlocked: t2.unlocked, exposedAfter401, t4Binding: t4.binding, t4Unlocked: t4.unlocked } };
      } finally { m.unmount(); }
    },
  });
}

// --- Round 3 Edge Matrix (8 cases: renew OK, renew->401, renew fails, no native, early read before action, multi reads, late 401 after new login, unmount/abort) ---
const r3Edges = [
  {
    name: "renew_succeeds_positive",
    order: "act(unlock)->401->native(refreshSession)->POST(/session 200)->retry_unlock(200)",
    expected: "valid renewal does NOT clear session and unlocks cleanly",
    async run() {
      const m = mountRealController("conn-r3e1");
      try {
        setNativeBridge(async (msg) => {
          if (msg.action === "refreshSession") return { url: "http://127.0.0.1:4173/#fresh-token-1" };
          return {};
        });
        await m.prime(acctA_locked);
        const p = m.ctrl.act("unlock", { password: "SYNTH_PW" });
        const req1 = nextFetch("/api/account/unlock");
        req1.respond(401, "expired", "text/plain");
        await settled();
        await settled();
        nextFetch("/api/session").respond(200, { ok: true });
        await settled();
        await settled();
        nextFetch("/api/account/unlock").respond(200, acctA_unlocked);
        await p;
        const ok = m.account?.unlocked === true && m.account?.device_binding === "synth-binding-A" && !dispatchedEvents.some((e) => e.type === "cage-session-expired");
        return { ok, observed: { unlocked: m.account?.unlocked, expiredEvents: dispatchedEvents.filter((e) => e.type === "cage-session-expired").length } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "renew_succeeds_then_final_401_blocks_stale_refresh",
    order: "act(unlock)->401->refresh->renew(200)->retry_unlock(401)->stale_refresh(unlocked=true)",
    expected: "second 401 after renewal clears session and blocks stale unlocked=true refresh",
    async run() {
      const m = mountRealController("conn-r3e2");
      try {
        setNativeBridge(async (msg) => msg.action === "refreshSession" ? { url: "http://127.0.0.1:4173/#fresh-token-2" } : {});
        await m.prime(acctA_locked);
        const p = m.ctrl.act("unlock", { password: "SYNTH_PW" }).catch((e) => e);
        const req1 = nextFetch("/api/account/unlock");
        const stale = m.ctrl.refresh().catch(() => {});
        const staleReq = nextFetch("/api/account");
        req1.respond(401, "expired", "text/plain");
        await settled(); await settled();
        nextFetch("/api/session").respond(200, { ok: true });
        await settled(); await settled();
        nextFetch("/api/account/unlock").respond(401, "still expired", "text/plain");
        await p;
        await settled();
        const t1Null = m.account === null;
        staleReq.respond(200, acctA_unlocked);
        await stale;
        await settled();
        const ok = t1Null && m.account === null && !m.account?.unlocked;
        return { ok, observed: { t1Null, t2Null: m.account === null, t2Unlocked: Boolean(m.account?.unlocked) } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "renew_fails_native_error_clears_session_blocks_stale",
    order: "act(unlock)->401->refresh->native(refreshSession rejects)->stale_refresh(unlocked=true)",
    expected: "failed native renewal invalidates session and blocks stale unlocked=true refresh",
    async run() {
      const m = mountRealController("conn-r3e3");
      try {
        setNativeBridge(async (msg) => {
          if (msg.action === "refreshSession") throw new Error("bridge refresh failed");
          return {};
        });
        await m.prime(acctA_locked);
        const p = m.ctrl.act("unlock", { password: "SYNTH_PW" }).catch((e) => e);
        const req1 = nextFetch("/api/account/unlock");
        const stale = m.ctrl.refresh().catch(() => {});
        const staleReq = nextFetch("/api/account");
        req1.respond(401, "expired", "text/plain");
        await p;
        await settled();
        const t1Null = m.account === null;
        staleReq.respond(200, acctA_unlocked);
        await stale;
        await settled();
        const ok = t1Null && m.account === null;
        return { ok, observed: { t1Null, t2Null: m.account === null } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "early_refresh_before_action_then_action_401",
    order: "refresh1_start->act(unlock)_start->act_401->refresh1(unlocked=true)",
    expected: "read begun before action cannot rebound unlocked workspace after 401",
    async run() {
      const m = mountRealController("conn-r3e4");
      try {
        await m.prime(acctA_locked);
        const early = m.ctrl.refresh().catch(() => {});
        const earlyReq = nextFetch("/api/account");
        const p = m.ctrl.act("unlock", { password: "SYNTH_PW" }).catch((e) => e);
        nextFetch("/api/account/unlock").respond(401, "expired", "text/plain");
        await p;
        earlyReq.respond(200, acctA_unlocked);
        await early;
        const ok = m.account === null;
        return { ok, observed: { accountNull: m.account === null, unlocked: Boolean(m.account?.unlocked) } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "multiple_interleaved_reads_all_blocked_by_401",
    order: "act->r1->r2->r3->act_401->r2(unlocked)->r1(unlocked)->r3(unlocked)",
    expected: "all 3 interleaved stale reads ignored after final 401",
    async run() {
      const m = mountRealController("conn-r3e5");
      try {
        await m.prime(acctA_locked);
        const p = m.ctrl.act("unlock", { password: "SYNTH_PW" }).catch((e) => e);
        const actReq = nextFetch("/api/account/unlock");
        const r1 = m.ctrl.refresh().catch(() => {}); const q1 = nextFetch("/api/account");
        const r2 = m.ctrl.refresh().catch(() => {}); const q2 = nextFetch("/api/account");
        const r3 = m.ctrl.refresh().catch(() => {}); const q3 = nextFetch("/api/account");
        actReq.respond(401, "expired", "text/plain");
        await p;
        q2.respond(200, acctA_unlocked);
        q1.respond(200, acctA_unlocked);
        q3.respond(200, acctA_unlocked);
        await Promise.all([r1, r2, r3]);
        const ok = m.account === null;
        return { ok, observed: { accountNull: m.account === null } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "post_401_new_refresh_succeeds",
    order: "act_401->new_refresh_start->stale_refresh(unlocked_A)->new_refresh(unlocked_B)",
    expected: "read started after 401 applies B while older read for A is dropped",
    async run() {
      const m = mountRealController("conn-r3e6");
      try {
        await m.prime(acctA_locked);
        const p = m.ctrl.act("unlock", { password: "SYNTH_PW" }).catch((e) => e);
        const actReq = nextFetch("/api/account/unlock");
        const stale = m.ctrl.refresh().catch(() => {}); const qStale = nextFetch("/api/account");
        actReq.respond(401, "expired", "text/plain");
        await p;
        const fresh = m.ctrl.refresh(); const qFresh = nextFetch("/api/account");
        qStale.respond(200, acctA_unlocked);
        await stale;
        const midNull = m.account === null;
        qFresh.respond(200, acctB_unlocked);
        await fresh;
        const ok = midNull && m.account?.unlocked === true && m.account?.device_binding === "synth-binding-B";
        return { ok, observed: { midNull, finalBinding: m.account?.device_binding, finalUnlocked: m.account?.unlocked } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "late_401_from_old_session_never_wipes_new_logged_in_account",
    order: "A_act_start->refresh(B_unlocked)->A_late_401",
    expected: "stale 401 from old session A MUST NOT clear new logged-in account B",
    async run() {
      const m = mountRealController("conn-r3e7");
      try {
        await m.prime(acctA_locked);
        const oldAct = m.ctrl.act("unlock", { password: "SYNTH_PW" }).catch((e) => e);
        const oldReq = nextFetch("/api/account/unlock");
        const sw = m.ctrl.refresh();
        nextFetch("/api/account").respond(200, acctB_unlocked);
        await sw;
        // Now B is validly logged in; A's old request returns late 401
        oldReq.respond(401, "old session expired", "text/plain");
        await oldAct;
        await settled();
        const ok = m.account?.unlocked === true && m.account?.device_binding === "synth-binding-B";
        return { ok, observed: { unlocked: m.account?.unlocked, binding: m.account?.device_binding } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "unmount_and_abort_ignore_late_replies",
    order: "act_start->refresh_start->unmount->late_401_and_late_200",
    expected: "no state frames written after provider unmount",
    async run() {
      const m = mountRealController("conn-r3e8");
      await m.prime(acctA_locked);
      const p = m.ctrl.act("unlock", { password: "SYNTH_PW" }).catch(() => {});
      const actReq = nextFetch("/api/account/unlock");
      const r = m.ctrl.refresh().catch(() => {});
      const rReq = nextFetch("/api/account");
      const mark = m.frames.length;
      m.unmount();
      actReq.respond(401, "expired", "text/plain");
      rReq.respond(200, acctA_unlocked);
      await Promise.all([p, r]);
      await settled();
      const postUnmountFrames = m.frames.length - mark;
      return { ok: postUnmountFrames === 0, observed: { postUnmountFrames } };
    },
  },
];

for (const e of r3Edges) {
  cases.push({
    case_id: "R3-401-RENEW-MATRIX",
    sub_id: e.name,
    round: 3,
    domain: "401_renew",
    assertion_id: "A-R3-RENEW",
    event_order: e.order,
    expected: e.expected,
    run: e.run,
  });
}

// --- Round 4: Real-Event 423 Attribution via api.js & uploadFile -> window -> listener -> controller ---
cases.push({
  case_id: "R4-423-SAMECONN-A-TO-B",
  round: 4,
  domain: "423_event_source",
  assertion_id: "A-R4-423-AB",
  event_order: "same_conn:A_locked->A_unlock_pending->refresh(B_unlocked)->A_unlock_returns_423_via_api_js->pre_next_refresh->post_next_refresh",
  expected: "A's stale 423 through api.js + cage-account-locked MUST NOT lock B, cover workspace, or trigger spurious lock refresh",
  async run() {
    const m = mountRealController("conn-shared");
    try {
      await m.prime(acctA_locked);
      const t0 = m.snapshot("T0");
      const unlockA = m.ctrl.act("unlock", { password: "SYNTH_PW" }).catch((e) => e);
      const unlockAReq = nextFetch("/api/account/unlock");
      // Switch to B unlocked on SAME connection
      const sw = m.ctrl.refresh();
      nextFetch("/api/account").respond(200, acctB_unlocked);
      await sw;
      const t1 = m.snapshot("T1");
      const frameMark = m.frames.length;
      const fetchCountBefore = fetchHistory.length;
      // Release A's stale 423 through REAL api.js!
      unlockAReq.respond(423, "账户已锁定", "text/plain");
      await unlockA;
      await settled();
      const t2 = m.snapshot("T2");
      const coveredFrames = m.frames.slice(frameMark).filter((f) => !f.unlocked || f.binding !== "synth-binding-B");
      const spuriousFetches = fetchHistory.length - fetchCountBefore;
      // Next valid refresh for B keeps B unlocked (drain any spurious /account refresh spawned by locked())
      const after = m.ctrl.refresh();
      while (pendingFetches.some((f) => f.url === "/api/account")) {
        nextFetch("/api/account").respond(200, acctB_unlocked);
      }
      await after;
      const t4 = m.snapshot("T4");
      const ok =
        t1.unlocked && t1.binding === "synth-binding-B" &&
        t2.unlocked && t2.binding === "synth-binding-B" &&
        coveredFrames.length === 0 &&
        spuriousFetches === 0 &&
        t4.unlocked && t4.binding === "synth-binding-B";
      return { ok, observed: { t0Binding: t0.binding, t1Unlocked: t1.unlocked, t2Unlocked: t2.unlocked, t2Binding: t2.binding, coveredFrames: coveredFrames.length, spuriousFetches, dispatched423: dispatchedEvents.filter((e) => e.type === "cage-account-locked").length } };
    } finally { m.unmount(); }
  },
});

cases.push({
  case_id: "R4-423-REAL-CURRENT-POS",
  sub_id: "current_account_http_423",
  round: 4,
  domain: "423_event_source",
  assertion_id: "A-R4-423-POS",
  event_order: "B_unlocked->api(/projects)->returns_423->immediate_cover_before_refresh",
  expected: "real 423 on current valid account B immediately covers workspace",
  async run() {
    const m = mountRealController("conn-pos1");
    try {
      await m.prime(acctB_unlocked);
      const reqP = apiMod.api("/projects").catch((e) => e);
      nextFetch("/api/projects").respond(423, "账户已锁定", "text/plain");
      await reqP;
      await settled();
      const t2 = m.snapshot("T2");
      // Confirm refresh spawned by locked() (if any)
      if (pendingFetches.some((f) => f.url === "/api/account")) {
        nextFetch("/api/account").respond(200, acctB_locked);
        await settled();
      }
      const t4 = m.snapshot("T4");
      const ok = t2.unlocked === false && t2.accountNull === false && t4.unlocked === false && t4.binding === "synth-binding-B";
      return { ok, observed: { t2Unlocked: t2.unlocked, t4Unlocked: t4.unlocked, t4Binding: t4.binding } };
    } finally { m.unmount(); }
  },
});

cases.push({
  case_id: "R4-423-REAL-CURRENT-POS",
  sub_id: "current_account_upload_423",
  round: 4,
  domain: "423_event_source",
  assertion_id: "A-R4-423-POS",
  event_order: "B_unlocked->uploadFile(/input/files/browser/u1)->returns_423->immediate_cover",
  expected: "real 423 from uploadFile on current valid account B immediately covers workspace",
  async run() {
    const m = mountRealController("conn-pos2");
    try {
      await m.prime(acctB_unlocked);
      const upP = apiMod.uploadFile("/input/files/browser/u1?name=a.txt", { size: 5 }).catch((e) => e);
      nextXhr(/\/api\/input\/files\/browser\/u1/).respond(423, "账户已锁定");
      await upP;
      await settled();
      const t2 = m.snapshot("T2");
      if (pendingFetches.some((f) => f.url === "/api/account")) {
        nextFetch("/api/account").respond(200, acctB_locked);
        await settled();
      }
      const ok = t2.unlocked === false && m.account?.unlocked === false;
      return { ok, observed: { t2Unlocked: t2.unlocked, finalUnlocked: m.account?.unlocked } };
    } finally { m.unmount(); }
  },
});

// 12 comprehensive Round 4 matrix scenarios
const r4Matrix = [
  {
    name: "ABA_same_conn_stale_A1_423_does_not_lock_A2_api",
    order: "A1_locked->A1_req->B_unlocked->A2_unlocked->A1_req_423",
    async run() {
      const m = mountRealController("conn-aba");
      try {
        await m.prime(acctA_locked);
        const rA1 = apiMod.api("/projects").catch(() => {});
        const fA1 = nextFetch("/api/projects");
        await m.prime(acctB_unlocked);
        await m.prime(acctA_unlocked);
        fA1.respond(423, "locked", "text/plain");
        await rA1; await settled();
        return { ok: m.account?.unlocked === true && m.account?.device_binding === "synth-binding-A", observed: { unlocked: m.account?.unlocked, binding: m.account?.device_binding } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "ABA_same_conn_stale_A1_upload_423_does_not_lock_A2",
    order: "A1_unlocked->A1_upload->B_unlocked->A2_unlocked->A1_upload_423",
    async run() {
      const m = mountRealController("conn-aba-up");
      try {
        await m.prime(acctA_unlocked);
        const uA1 = apiMod.uploadFile("/input/files/browser/u2?name=a.txt", { size: 10 }).catch(() => {});
        const xA1 = nextXhr(/u2/);
        await m.prime(acctB_unlocked);
        await m.prime(acctA_unlocked);
        xA1.respond(423, "locked");
        await uA1; await settled();
        return { ok: m.account?.unlocked === true && m.account?.device_binding === "synth-binding-A", observed: { unlocked: m.account?.unlocked } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "same_account_relogin_stale_pre_unlock_423_does_not_relock",
    order: "A_locked->req_during_lock->A_unlocked->stale_423",
    async run() {
      const m = mountRealController("conn-relogin");
      try {
        await m.prime(acctA_locked);
        const old = apiMod.api("/projects").catch(() => {});
        const fOld = nextFetch("/api/projects");
        const u = m.ctrl.act("unlock", { password: "SYNTH" });
        nextFetch("/api/account/unlock").respond(200, acctA_unlocked);
        await u;
        fOld.respond(423, "locked", "text/plain");
        await old; await settled();
        return { ok: m.account?.unlocked === true, observed: { unlocked: m.account?.unlocked } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "conn_switch_api_423_ignored",
    order: "conn1_A_req->switch_conn2_B_unlocked->conn1_423",
    async run() {
      const m = mountRealController("conn-1");
      try {
        await m.prime(acctA_unlocked);
        const old = apiMod.api("/projects").catch(() => {});
        const fOld = nextFetch("/api/projects");
        clientCtxMod.setClientContext({ mode: "local", connection_id: "conn-2", desktop_gateway: true, client_platform: "windows" });
        await m.prime(acctB_unlocked);
        fOld.respond(423, "locked", "text/plain");
        await old; await settled();
        return { ok: m.account?.unlocked === true && m.account?.device_binding === "synth-binding-B", observed: { unlocked: m.account?.unlocked, binding: m.account?.device_binding } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "conn_switch_upload_423_ignored",
    order: "conn1_upload->switch_conn2_B_unlocked->conn1_upload_423",
    async run() {
      const m = mountRealController("conn-1");
      try {
        await m.prime(acctA_unlocked);
        const old = apiMod.uploadFile("/input/files/browser/u3?name=a.txt", { size: 4 }).catch(() => {});
        const xOld = nextXhr(/u3/);
        clientCtxMod.setClientContext({ mode: "local", connection_id: "conn-2", desktop_gateway: true, client_platform: "windows" });
        await m.prime(acctB_unlocked);
        xOld.respond(423, "locked");
        await old; await settled();
        return { ok: m.account?.unlocked === true && m.account?.device_binding === "synth-binding-B", observed: { unlocked: m.account?.unlocked } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "same_conn_A_upload_423_after_switch_to_B_ignored",
    order: "conn1_A_upload->switch_B_unlocked->A_upload_423",
    async run() {
      const m = mountRealController("conn-same-up");
      try {
        await m.prime(acctA_unlocked);
        const old = apiMod.uploadFile("/input/files/browser/u4?name=a.txt", { size: 4 }).catch(() => {});
        const xOld = nextXhr(/u4/);
        await m.prime(acctB_unlocked);
        xOld.respond(423, "locked");
        await old; await settled();
        return { ok: m.account?.unlocked === true && m.account?.device_binding === "synth-binding-B", observed: { unlocked: m.account?.unlocked } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "repeated_423_on_locked_same_account_preserves_form_scope",
    order: "A_locked->req1_423->req2_423->scope_unchanged",
    async run() {
      const m = mountRealController("conn-rep");
      try {
        await m.prime(acctA_locked);
        const scopeBefore = m.formScope;
        const r1 = apiMod.api("/projects").catch(() => {});
        nextFetch("/api/projects").respond(423, "locked", "text/plain");
        await r1; await settled();
        while (pendingFetches.some((f) => f.url === "/api/account")) nextFetch("/api/account").respond(200, acctA_locked);
        await settled();
        const r2 = apiMod.api("/projects").catch(() => {});
        nextFetch("/api/projects").respond(423, "locked", "text/plain");
        await r2; await settled();
        while (pendingFetches.some((f) => f.url === "/api/account")) nextFetch("/api/account").respond(200, acctA_locked);
        await settled();
        return { ok: m.formScope === scopeBefore && m.formScope !== null, observed: { scopeBefore, scopeAfter: m.formScope } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "final_401_on_locked_same_account_clears_form_scope",
    order: "A_locked->req_401->scope_null",
    async run() {
      const m = mountRealController("conn-401clear");
      try {
        await m.prime(acctA_locked);
        const scopeBefore = m.formScope;
        const r = apiMod.api("/projects").catch(() => {});
        nextFetch("/api/projects").respond(401, "expired", "text/plain");
        await r; await settled();
        return { ok: scopeBefore !== null && m.formScope === null && m.account === null, observed: { scopeBefore, scopeAfter: m.formScope } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "interleaved_stale_200_403_401_423_never_corrupt_B",
    order: "A_reqs(200,403,401,423)->switch_B_unlocked->release_all_stale",
    async run() {
      const m = mountRealController("conn-mix");
      try {
        await m.prime(acctA_unlocked);
        const p403 = apiMod.api("/projects").catch(() => {}); const f403 = nextFetch("/api/projects");
        const p401 = apiMod.api("/projects").catch(() => {}); const f401 = nextFetch("/api/projects");
        const p423 = apiMod.api("/projects").catch(() => {}); const f423 = nextFetch("/api/projects");
        const pOk = m.ctrl.refresh().catch(() => {}); const fOk = nextFetch("/api/account");
        await m.prime(acctB_unlocked);
        f403.respond(403, "forbidden", "text/plain");
        f401.respond(401, "expired", "text/plain");
        f423.respond(423, "locked", "text/plain");
        fOk.respond(200, acctA_locked);
        await Promise.all([p403, p401, p423, pOk]);
        await settled();
        return { ok: m.account?.unlocked === true && m.account?.device_binding === "synth-binding-B", observed: { unlocked: m.account?.unlocked, binding: m.account?.device_binding } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "get_account_423_does_not_infinite_spin_loop",
    order: "refresh(/account)->423->no_recursive_refresh_storm",
    async run() {
      const m = mountRealController("conn-noloop");
      try {
        await m.prime(acctA_unlocked);
        const beforeCount = fetchHistory.length;
        const r = m.ctrl.refresh().catch(() => {});
        nextFetch("/api/account").respond(423, "locked", "text/plain");
        await r;
        await settled();
        const extraFetches = fetchHistory.length - beforeCount;
        // Must have issued ONLY the 1 /account request, NOT triggered recursive locked()->refresh()!
        return { ok: extraFetches === 1 && m.account?.unlocked === false, observed: { extraFetches, unlocked: m.account?.unlocked } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "unattributed_manual_423_event_conservatively_locks",
    order: "B_unlocked->window.dispatchEvent(new Event('cage-account-locked'))->immediately_locked",
    async run() {
      const m = mountRealController("conn-cons");
      try {
        await m.prime(acctB_unlocked);
        winTarget.dispatchEvent(new Event("cage-account-locked"));
        await settled();
        const lockedNow = m.account?.unlocked === false;
        while (pendingFetches.some((f) => f.url === "/api/account")) nextFetch("/api/account").respond(200, acctB_locked);
        await settled();
        return { ok: lockedNow && m.account?.unlocked === false, observed: { lockedNow } };
      } finally { m.unmount(); }
    },
  },
  {
    name: "client_path_423_still_suppressed_for_remote_local_stop",
    order: "B_unlocked->api(/client/local-stop)->423->B_stays_unlocked",
    async run() {
      const m = mountRealController("conn-client");
      try {
        await m.prime(acctB_unlocked);
        const p = apiMod.api("/client/local-stop", {}).catch(() => {});
        nextFetch("/api/client/local-stop").respond(423, "local locked", "text/plain");
        await p; await settled();
        return { ok: m.account?.unlocked === true, observed: { unlocked: m.account?.unlocked } };
      } finally { m.unmount(); }
    },
  },
];

for (const c of r4Matrix) {
  cases.push({
    case_id: "R4-423-FULL-MATRIX",
    sub_id: c.name,
    round: 4,
    domain: "423_event_source",
    assertion_id: "A-R4-423-MAT",
    event_order: c.order,
    expected: c.name,
    run: c.run,
  });
}

// Execute selected cases
const selected = cases.filter((c) => {
  if (ONLY) return c.case_id === ONLY || `${c.case_id}:${c.sub_id}` === ONLY;
  if (CLI.round) return c.round === ROUND;
  return true;
});

const runRows = [];
const logLines = [];
let pass = 0, fail = 0, err = 0;

for (let i = 0; i < selected.length; i++) {
  const c = selected[i];
  const t0 = performance.now();
  let status = "fail", observed = {};
  try {
    const res = await c.run();
    status = res.ok ? "pass" : "fail";
    observed = res.observed;
  } catch (e) {
    status = "error";
    observed = { error: e?.message || String(e) };
  }
  const dur = Number((performance.now() - t0).toFixed(2));
  if (status === "pass") pass++;
  else if (status === "fail") fail++;
  else err++;

  const label = c.sub_id ? `${c.case_id}:${c.sub_id}` : c.case_id;
  logLines.push(`[${status.toUpperCase()}] ${label} (${dur}ms) observed=${JSON.stringify(observed)}`);
  runRows.push({
    run_id: `${BATCH_ID}-${String(i + 1).padStart(4, "0")}`,
    case_id: c.case_id,
    sub_id: c.sub_id || "",
    round: c.round,
    domain: c.domain,
    commit: COMMIT,
    patch_hash: PATCH_HASH,
    seed: SEED,
    input_hash: hashStr(`${label}:${c.event_order}:${PHASE}`),
    semantic_key: `${c.case_id}:${c.sub_id || "main"}`,
    event_order: c.event_order,
    entrypoint: "cases/a1_controller_driver.mjs",
    assertion_id: c.assertion_id,
    expected: c.expected,
    observed: JSON.stringify(observed),
    status,
    duration_ms: dur,
    batch_id: BATCH_ID,
    evidence_ref: CLI["evidence-ref"] || `evidence/${BATCH_ID}.log`,
    phase: PHASE,
    execution_layer: "real_controller_and_events",
  });
}

if (CLI["out-log"]) {
  fs.mkdirSync(path.dirname(CLI["out-log"]), { recursive: true });
  fs.writeFileSync(CLI["out-log"], logLines.join("\n") + "\n", "utf8");
}
const logSha = CLI["out-log"] ? crypto.createHash("sha256").update(fs.readFileSync(CLI["out-log"])).digest("hex") : "";
for (const r of runRows) {
  if (logSha) r.evidence_sha256 = logSha;
}
if (CLI["out-runs"]) {
  fs.mkdirSync(path.dirname(CLI["out-runs"]), { recursive: true });
  const lines = runRows.map((r) => JSON.stringify(r)).join("\n") + "\n";
  if (CLI.append) fs.appendFileSync(CLI["out-runs"], lines, "utf8");
  else fs.writeFileSync(CLI["out-runs"], lines, "utf8");
}
if (CLI["out-meta"]) {
  fs.mkdirSync(path.dirname(CLI["out-meta"]), { recursive: true });
  fs.writeFileSync(CLI["out-meta"], JSON.stringify({
    batch_id: BATCH_ID,
    round: ROUND,
    phase: PHASE,
    log_path: CLI["evidence-ref"] || `evidence/${BATCH_ID}.log`,
    log_sha256: logSha,
    counts: { pass, fail, error: err, skip: 0, blocked: 0, not_run: 0 },
  }, null, 2) + "\n", "utf8");
}

console.log(JSON.stringify({ batch: BATCH_ID, phase: PHASE, round: ROUND, total: runRows.length, pass, fail, error: err }, null, 2));
if (CLI["expect-pass"] && (fail > 0 || err > 0)) process.exit(1);
