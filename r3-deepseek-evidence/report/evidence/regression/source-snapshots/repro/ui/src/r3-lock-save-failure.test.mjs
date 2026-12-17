// Independent R3 checks for draft PRs #9 and #13 (test branch only, not for
// merging). They run the account status logic AccountProvider uses
// (account-lock.mjs) with a controlled API, and read the result through a
// model of what AccountGate renders (account.jsx, AccountGate): the recovery
// key page, the workspace, or the lock screen with its notices.
//
// The caller of act() is AccountMenu inside the workspace. Once the workspace
// is covered, AccountGate unmounts it, so an error thrown to that caller is
// not on screen (main.jsx: App's toast lives inside AccountGate). Only what
// the lock screen renders counts as visible here.
//
// Save-failure texts are the exact replies of the real handlers at 5e531de
// (see tests/r3-pr9-pr13/fixtures). All accounts and keys are fictitious.
import assert from "node:assert/strict";
import { writeFileSync, mkdirSync } from "node:fs";
import test from "node:test";
import {
  createAccountController,
  staleRecoveryNotice,
  staleResetNotice,
  visibleMissedRecovery,
  visibleRecovery,
} from "./account-lock.mjs";

const LOCK_SAVE_FAILED = "当前账户已锁定，但未能保存锁定状态。重启 Cage 后可能需要再锁定一次";
const LOGOUT_SAVE_FAILED = "当前账户已锁定，但未能保存退出状态。重启后快捷登录可能仍有效，请检查存储后重新登录并退出";
const OFFLINE = "无法连接 Cage 后台，请检查连接后重试。";

const A = "a".repeat(64);
const B = "b".repeat(64);
const view = (binding, unlocked, extra = {}) => ({
  exists: true,
  unlocked,
  device_binding: binding,
  username: unlocked ? (binding === A ? "测试账户甲" : "测试账户乙") : "",
  require_authentication: !unlocked,
  ...extra,
});
const httpError = (status, message) => Object.assign(new Error(message), { status });
const offline = () => Object.assign(new TypeError("fetch failed"), { message: OFFLINE });

const deferred = () => {
  let resolve, reject;
  const promise = new Promise((ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
};
const flush = async (rounds = 4) => {
  for (let i = 0; i < rounds; i++) await new Promise((resolve) => setTimeout(resolve, 0));
};

// One AccountProvider: the controller, its React state as plain values, and
// the screen AccountGate would draw from them.
function provider(initial = view(A, true)) {
  const calls = [];
  let tick = 0;
  const ui = { account: initial, error: "", logoutNotice: "", recovery: null, missed: null, deviceNotice: "", deviceCheck: undefined };
  const set = (key) => (next) => { ui[key] = typeof next === "function" ? next(ui[key]) : next; };
  const api = (path, body) => {
    const call = { path, body, start: ++tick, ...deferred() };
    calls.push(call);
    return call.promise;
  };
  const controller = createAccountController({
    api,
    setAccount: set("account"),
    setError: set("error"),
    setRecovery: set("recovery"),
    setMissedRecovery: set("missed"),
    setDeviceCheck: set("deviceCheck"),
    setDeviceNotice: set("deviceNotice"),
    setLogoutNotice: set("logoutNotice"),
  });
  // AccountGate for an account that is not a passwordless local workspace:
  // recovery page first, then the workspace, else the lock screen with
  // logoutNotice, the stale-key notice and the connection error.
  const screen = () => {
    const recovery = visibleRecovery(controller.state, ui.recovery, ui.account);
    if (recovery) return { kind: "recovery", key: recovery.key, binding: recovery.binding };
    if (ui.account?.unlocked) return { kind: "workspace", binding: ui.account.device_binding, username: ui.account.username };
    const texts = [];
    if (ui.logoutNotice) texts.push(ui.logoutNotice);
    const missed = visibleMissedRecovery(ui.missed, ui.account);
    if (missed) texts.push(missed.action === "recovery-reset" ? staleResetNotice : staleRecoveryNotice);
    if (ui.error && ui.account && !ui.account.trusted_local) texts.push(ui.error);
    if (ui.error && !ui.account) texts.push(ui.error);
    return { kind: "lock", texts, binding: ui.account?.device_binding, username: ui.account?.username || "" };
  };
  const take = (path) => {
    const index = calls.findIndex((call) => call.path === path);
    assert.notEqual(index, -1, `no pending ${path}; pending: ${calls.map((c) => c.path).join(", ")}`);
    return calls.splice(index, 1)[0];
  };
  // act() as AccountMenu calls it: the error goes to the (unmounted) menu.
  const menu = (action) => {
    const outcome = { error: null, value: null, done: false };
    outcome.promise = controller.act(action).then(
      (value) => { outcome.value = value; outcome.done = true; },
      (error) => { outcome.error = error; outcome.done = true; },
    );
    return outcome;
  };
  return { controller, ui, screen, take, calls, menu, refresh: () => controller.refresh().catch(() => {}) };
}

const savedWarning = (texts) => texts.some((text) => /未能?保存|未保存/.test(text) && /重启/.test(text));

// --- A. A failed save must stay visible on the lock screen -----------------

test("R3-A1 lock: save fails, then the status read says locked: the lock screen says the lock was not saved", async () => {
  const p = provider();
  const run = p.menu("lock");
  await flush();
  assert.equal(p.screen().kind, "lock", "workspace covered while the request is in flight");
  p.take("/account/lock").reject(httpError(400, LOCK_SAVE_FAILED));
  await flush();
  p.take("/account").resolve(view(A, false));
  await run.promise;
  assert.equal(run.error?.message, LOCK_SAVE_FAILED, "the caller receives the save failure");
  const screen = p.screen();
  assert.equal(screen.kind, "lock");
  assert.ok(savedWarning(screen.texts), `lock screen shows no unsaved-lock warning; texts: ${JSON.stringify(screen.texts)}`);
});

test("R3-A2 lock: a still valid unsaved-lock warning survives later status polls", async () => {
  const p = provider();
  const run = p.menu("lock");
  await flush();
  p.take("/account/lock").reject(httpError(400, LOCK_SAVE_FAILED));
  await flush();
  p.take("/account").resolve(view(A, false));
  await run.promise;
  for (let i = 0; i < 5; i++) {
    p.refresh();
    await flush();
    p.take("/account").resolve(view(A, false));
    await flush();
  }
  const screen = p.screen();
  assert.equal(screen.kind, "lock");
  assert.ok(savedWarning(screen.texts), `warning missing after 5 polls; texts: ${JSON.stringify(screen.texts)}`);
});

test("R3-A3 logout: save fails: the lock screen says the logout was not saved and needs checking after restart", async () => {
  const p = provider();
  const run = p.menu("logout");
  await flush();
  assert.equal(p.screen().kind, "lock");
  p.take("/account/logout").reject(httpError(400, LOGOUT_SAVE_FAILED));
  await flush();
  // lockAccount reconciles, then act() reads the status once more.
  while (p.calls.some((c) => c.path === "/account")) {
    p.take("/account").resolve(view(A, false));
    await flush();
  }
  await run.promise;
  const screen = p.screen();
  assert.equal(screen.kind, "lock");
  assert.ok(savedWarning(screen.texts), `lock screen does not say the logout was not saved; texts: ${JSON.stringify(screen.texts)}`);
});

test("R3-A4 logout: the unsaved-logout warning survives later status polls", async () => {
  const p = provider();
  const run = p.menu("logout");
  await flush();
  p.take("/account/logout").reject(httpError(400, LOGOUT_SAVE_FAILED));
  await flush();
  while (p.calls.some((c) => c.path === "/account")) {
    p.take("/account").resolve(view(A, false));
    await flush();
  }
  await run.promise;
  const before = p.screen().texts.slice();
  for (let i = 0; i < 5; i++) {
    p.refresh();
    await flush();
    p.take("/account").resolve(view(A, false));
    await flush();
  }
  assert.deepEqual(p.screen().texts, before, "polling changed the lock screen notices");
  assert.ok(before.length > 0, "no notice at all after a failed logout");
});

test("R3-A5 a notice about account A's failed logout is not shown once the status names account B", async () => {
  const p = provider();
  const run = p.menu("logout");
  await flush();
  p.take("/account/logout").reject(httpError(400, LOGOUT_SAVE_FAILED));
  await flush();
  while (p.calls.some((c) => c.path === "/account")) {
    p.take("/account").resolve(view(A, false));
    await flush();
  }
  await run.promise;
  p.refresh();
  await flush();
  p.take("/account").resolve(view(B, false));
  await flush();
  const screen = p.screen();
  assert.equal(screen.binding, B);
  assert.deepEqual(screen.texts, [], `account B's lock screen shows: ${JSON.stringify(screen.texts)}`);
});

test("R3-A6 control: lock saves: covered, no warning, no error", async () => {
  const p = provider();
  const run = p.menu("lock");
  await flush();
  p.take("/account/lock").resolve(view(A, false));
  await run.promise;
  assert.equal(run.error, null);
  assert.deepEqual(p.screen(), { kind: "lock", texts: [], binding: A, username: "" });
});

test("R3-A7 control: logout saves and the environment stops: covered, no notice", async () => {
  const p = provider();
  const run = p.menu("logout");
  await flush();
  p.take("/account/logout").resolve({ kind: "stop" });
  await flush();
  while (p.calls.some((c) => c.path === "/account")) {
    p.take("/account").resolve(view(A, false));
    await flush();
  }
  await run.promise;
  assert.equal(run.error, null);
  assert.deepEqual(p.screen().texts, []);
  assert.equal(p.screen().kind, "lock");
});

// --- B. Old replies after a lock -------------------------------------------

for (const outcome of ["saved", "save-failed", "offline"]) {
  const finish = (call) => {
    if (outcome === "saved") call.resolve(view(A, false));
    else if (outcome === "save-failed") call.reject(httpError(400, LOCK_SAVE_FAILED));
    else call.reject(offline());
  };

  test(`R3-B1 lock ${outcome}: a status read begun before the lock that returns unlocked last does not show the workspace`, async () => {
    const p = provider();
    p.refresh();
    const old = p.take("/account");
    const run = p.menu("lock");
    await flush();
    finish(p.take("/account/lock"));
    await flush();
    const reconcile = p.calls.find((c) => c.path === "/account");
    if (reconcile) {
      p.take("/account")[outcome === "offline" ? "reject" : "resolve"](outcome === "offline" ? offline() : view(A, false));
    }
    await run.promise;
    old.resolve(view(A, true));
    await flush();
    assert.equal(p.screen().kind, "lock", "old status reopened the workspace");
  });

  test(`R3-B2 lock ${outcome}: a recovery key whose reply returns after the lock is never shown`, async () => {
    const p = provider();
    const generate = p.controller.act("recovery-generate", { password: "x" }).catch((e) => e);
    await flush();
    const keyCall = p.take("/account/recovery-generate");
    const run = p.menu("lock");
    await flush();
    keyCall.resolve({ ...view(A, true), recovery_key: "R3-FAKE-KEY-0001" });
    await flush();
    finish(p.take("/account/lock"));
    await flush();
    while (p.calls.some((c) => c.path === "/account")) {
      p.take("/account")[outcome === "offline" ? "reject" : "resolve"](outcome === "offline" ? offline() : view(A, false));
      await flush();
    }
    await run.promise;
    await generate;
    for (let i = 0; i < 3; i++) {
      p.refresh();
      await flush();
      // Reconnected; the controller says A is unlocked again (unlocked by the user).
      p.take("/account").resolve(view(A, i === 2));
      await flush();
      assert.notEqual(p.screen().kind, "recovery", "stale recovery key shown");
    }
    assert.equal(p.ui.recovery, null, "the key is still held in state");
  });
}

test("R3-B3 offline during the lock: stays covered while offline; no old key or workspace after reconnecting locked", async () => {
  const p = provider();
  const run = p.menu("lock");
  await flush();
  p.take("/account/lock").reject(offline());
  await flush();
  p.take("/account").reject(offline());
  await run.promise;
  assert.equal(p.screen().kind, "lock");
  for (let i = 0; i < 3; i++) {
    p.refresh();
    await flush();
    p.take("/account").reject(offline());
    await flush();
    assert.equal(p.screen().kind, "lock");
  }
  p.refresh();
  await flush();
  p.take("/account").resolve(view(A, false));
  await flush();
  assert.equal(p.screen().kind, "lock");
});

test("R3-B4 account switch: after A's lock, B's status arrives; A's late key and A's late status never show", async () => {
  const p = provider();
  const generate = p.controller.act("recovery-generate", { password: "x" }).catch((e) => e);
  await flush();
  const keyCall = p.take("/account/recovery-generate");
  p.refresh();
  const oldStatus = p.take("/account");
  const run = p.menu("lock");
  await flush();
  p.take("/account/lock").reject(httpError(400, LOCK_SAVE_FAILED));
  await flush();
  p.take("/account").resolve(view(B, true));
  await run.promise;
  assert.deepEqual(p.screen(), { kind: "workspace", binding: B, username: "测试账户乙" });
  keyCall.resolve({ ...view(A, true), recovery_key: "R3-FAKE-KEY-0002" });
  oldStatus.resolve(view(A, true));
  await flush();
  while (p.calls.some((c) => c.path === "/account")) {
    p.take("/account").resolve(view(B, true));
    await flush();
  }
  await generate;
  const screen = p.screen();
  assert.equal(screen.kind, "workspace");
  assert.equal(screen.binding, B);
  assert.equal(screen.username, "测试账户乙");
  assert.equal(visibleMissedRecovery(p.ui.missed, p.ui.account), null, "A's stale-key notice shown to B");
});

test("R3-B5 suspend: an old status and an old key reply returning after the suspend do not reopen anything", async () => {
  const p = provider();
  const generate = p.controller.act("recovery-generate", { password: "x" }).catch((e) => e);
  await flush();
  const keyCall = p.take("/account/recovery-generate");
  p.refresh();
  const oldStatus = p.take("/account");
  const run = p.menu("suspend");
  await flush();
  p.take("/account/suspend").resolve(view(A, false));
  await run.promise;
  keyCall.resolve({ ...view(A, true), recovery_key: "R3-FAKE-KEY-0003" });
  oldStatus.resolve(view(A, true));
  await flush();
  while (p.calls.some((c) => c.path === "/account")) {
    p.take("/account").resolve(view(A, false));
    await flush();
  }
  await generate;
  assert.equal(p.screen().kind, "lock");
  assert.equal(p.ui.recovery, null);
});

test("R3-B6 restart: the controller answers 423 during the lock; the old workspace and key stay hidden", async () => {
  const p = provider();
  const generate = p.controller.act("recovery-generate", { password: "x" }).catch((e) => e);
  await flush();
  const keyCall = p.take("/account/recovery-generate");
  const run = p.menu("lock");
  await flush();
  p.take("/account/lock").reject(httpError(423, "Cage 已锁定。请先解锁账户，再发起这次操作。"));
  p.controller.locked();
  await flush();
  while (p.calls.some((c) => c.path === "/account")) {
    p.take("/account").resolve(view(A, false));
    await flush();
  }
  await run.promise;
  keyCall.resolve({ ...view(A, true), recovery_key: "R3-FAKE-KEY-0004" });
  await flush();
  while (p.calls.some((c) => c.path === "/account")) {
    p.take("/account").resolve(view(A, false));
    await flush();
  }
  await generate;
  assert.equal(p.screen().kind, "lock");
  assert.equal(p.ui.recovery, null);
});

for (const outcome of ["saved", "save-failed"]) {
  test(`R3-B7 lock ${outcome}: a status read begun during the lock, answered before the lock took effect and delivered last, does not show the workspace`, async () => {
    const p = provider();
    const run = p.menu("lock");
    await flush();
    p.refresh();
    const during = p.take("/account");
    const lock = p.take("/account/lock");
    if (outcome === "saved") lock.resolve(view(A, false));
    else lock.reject(httpError(400, LOCK_SAVE_FAILED));
    await flush();
    while (p.calls.some((c) => c.path === "/account")) {
      p.take("/account").resolve(view(A, false));
      await flush();
    }
    await run.promise;
    during.resolve(view(A, true)); // the controller read the status before handling the lock
    await flush();
    assert.equal(p.screen().kind, "lock", "a reply from before the lock reopened the workspace");
  });
}

// --- C. Random orders (seeded) ---------------------------------------------
// Only the lock-related actions of one provider. The cross-module random test
// (login, lock, reconnect) belongs to the #7 session.

const mulberry32 = (seed) => () => {
  seed |= 0; seed = (seed + 0x6d2b79f5) | 0;
  let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
};

const failures = [];
const record = (name, seed, trace, message) => {
  failures.push({ name, seed, message, trace });
  const dir = process.env.R3_FAILURES_OUT;
  if (dir) {
    mkdirSync(dir, { recursive: true });
    writeFileSync(`${dir}/${name}.json`, JSON.stringify(failures.filter((f) => f.name === name), null, 2) + "\n");
  }
};

// The controller-side server: which account is open, and whether saving a
// lock currently fails. The controller handles each request at a random
// moment after it was sent (so a status read sent after a lock can be
// handled before it), and its reply is delivered at another random moment.
const LOCKING = /^\/account\/(lock|suspend|logout)$/;
async function randomRun(seed, { checkWarning }) {
  const rnd = mulberry32(seed);
  const pick = (list) => list[Math.floor(rnd() * list.length)];
  const server = { binding: A, unlocked: true, diskFull: false };
  const p = provider(view(A, true));
  const trace = [];
  const queued = []; // sent, not yet handled by the controller
  const handled = []; // handled, reply not yet delivered
  const lockStarts = []; // tick of each lock-like request
  let keySerial = 0;
  const keys = new Map(); // key -> { start, binding }
  let lastFailedSave = null; // { binding } until a lock saves or the workspace opens
  const name = (binding) => (binding === A ? "A" : "B");
  let online = false; // true while draining: the connection is back
  const serve = (call) => {
    const { path } = call;
    if (!online && rnd() < 0.12) return { describe: "offline", ok: () => call.reject(offline()) };
    if (path === "/account") {
      const snapshot = view(server.binding, server.unlocked);
      return { describe: `status ${name(server.binding)} ${server.unlocked ? "open" : "locked"}`, ok: () => call.resolve(snapshot) };
    }
    if (path === "/account/recovery-generate") {
      if (!server.unlocked) return { describe: "key 423", ok: () => call.reject(httpError(423, "请先解锁 Cage")) };
      const key = `R3-FAKE-KEY-${seed}-${++keySerial}`;
      keys.set(key, { start: call.start, binding: server.binding });
      const snapshot = { ...view(server.binding, true), recovery_key: key };
      return { describe: `key ${key}`, ok: () => call.resolve(snapshot) };
    }
    const action = path.slice("/account/".length);
    if (!server.unlocked) return { describe: `${action} 423`, ok: () => call.reject(httpError(423, "请先解锁 Cage")) };
    server.unlocked = false;
    const binding = server.binding;
    if (action !== "suspend" && server.diskFull) {
      return { describe: `${action} save-failed`, failedSave: binding, ok: () => call.reject(httpError(400, action === "lock" ? LOCK_SAVE_FAILED : LOGOUT_SAVE_FAILED)) };
    }
    if (action === "logout") return { describe: "logout ok", saved: true, ok: () => call.resolve({ kind: "stop" }) };
    const snapshot = view(binding, false);
    return { describe: `${action} ok`, saved: action === "lock", ok: () => call.resolve(snapshot) };
  };
  const adopt = () => {
    while (p.calls.length) {
      const call = p.calls.shift();
      if (LOCKING.test(call.path)) lockStarts.push(call.start);
      queued.push(call);
      trace.push(`send ${call.path}#${call.start}`);
    }
  };
  const handle = (index) => {
    const [call] = queued.splice(index, 1);
    const result = serve(call);
    handled.push({ call, ...result });
    trace.push(`controller handles ${call.path}#${call.start} -> ${result.describe}`);
  };
  const deliver = (index) => {
    const [item] = handled.splice(index, 1);
    trace.push(`reply ${item.call.path}#${item.call.start} (${item.describe})`);
    if (item.failedSave) lastFailedSave = { binding: item.failedSave };
    else if (item.saved) lastFailedSave = null;
    item.ok();
  };
  const menus = [];
  const inFlightLocks = () => [...queued, ...handled.map((h) => h.call)].filter((c) => LOCKING.test(c.path)).length;
  const check = (step) => {
    const screen = p.screen();
    const where = `seed ${seed}, step ${step}`;
    const fail = (message) => Object.assign(new Error(message), { trace });
    // P1: no workspace or key while a lock-like request is in flight.
    if (p.controller.state.locks > 0 && screen.kind !== "lock") throw fail(`P1 ${where}: ${screen.kind} shown during a lock`);
    // P2: a key is shown only for its own account, and never once a lock
    // was sent after it was requested.
    if (screen.kind === "recovery") {
      const origin = keys.get(screen.key);
      if (!origin) throw fail(`P2 ${where}: unknown key`);
      if (origin.binding !== screen.binding) throw fail(`P2 ${where}: key of another account`);
      if (lockStarts.some((start) => start > origin.start)) throw fail(`P2 ${where}: key requested before a later lock is shown`);
    }
    // P3: after a final status read with nothing else in flight, the screen
    // matches the controller.
    if (step === "end") {
      if ((screen.kind !== "lock") !== server.unlocked || (screen.kind !== "lock" && screen.binding !== server.binding)) {
        throw fail(`P3 ${where}: screen ${screen.kind} ${name(screen.binding)} but controller ${name(server.binding)} ${server.unlocked ? "open" : "locked"}`);
      }
    }
    // P4: a failed save stays on the lock screen of that account.
    if (checkWarning && lastFailedSave && screen.kind === "lock" && screen.binding === lastFailedSave.binding && inFlightLocks() === 0 && menus.every((m) => m.done)) {
      if (!savedWarning(screen.texts)) throw fail(`P4 ${where}: failed save not on the lock screen; texts ${JSON.stringify(screen.texts)}`);
    }
  };
  const steps = 12 + Math.floor(rnd() * 28);
  for (let step = 0; step < steps; step++) {
    const choice = rnd();
    if (choice < 0.16) {
      const action = pick(["lock", "lock", "suspend", "logout"]);
      if (p.screen().kind === "workspace") {
        trace.push(`menu ${action}`);
        menus.push(p.menu(action));
      }
    } else if (choice < 0.26) {
      if (p.screen().kind === "workspace") {
        trace.push("generate key");
        p.controller.act("recovery-generate", { password: "x" }).catch(() => {});
      }
    } else if (choice < 0.4) {
      trace.push("poll");
      p.refresh();
    } else if (choice < 0.45) {
      server.diskFull = !server.diskFull;
      trace.push(`disk ${server.diskFull ? "full" : "free"}`);
    } else if (choice < 0.5) {
      server.unlocked = true;
      trace.push("user unlocks on the controller");
    } else if (choice < 0.53) {
      server.binding = server.binding === A ? B : A;
      server.unlocked = rnd() < 0.5;
      trace.push(`controller now ${name(server.binding)} ${server.unlocked ? "open" : "locked"}`);
    } else if (choice < 0.75) {
      if (queued.length) handle(Math.floor(rnd() * queued.length));
    } else if (handled.length) {
      deliver(Math.floor(rnd() * handled.length));
    }
    await flush(2);
    adopt();
    if (p.screen().kind === "workspace") lastFailedSave = null;
    check(step);
  }
  // Let everything finish in a random order, with the controller online.
  online = true;
  for (let guard = 0; (queued.length || handled.length || p.calls.length) && guard < 500; guard++) {
    adopt();
    if (queued.length && (!handled.length || rnd() < 0.5)) {
      const [call] = queued.splice(Math.floor(rnd() * queued.length), 1);
      queued.unshift(call);
      handle(0);
    } else if (handled.length) {
      deliver(Math.floor(rnd() * handled.length));
    }
    await flush(2);
    adopt();
    if (p.screen().kind === "workspace") lastFailedSave = null;
    check(`drain ${guard}`);
  }
  await Promise.all(menus.map((m) => m.promise));
  // One more read once everything is quiet: the screen must match the controller.
  p.refresh();
  adopt();
  while (queued.length) {
    const [call] = queued.splice(0, 1);
    const snapshot = view(server.binding, server.unlocked);
    handled.push({ call, describe: "final status", ok: () => call.resolve(snapshot) });
  }
  while (handled.length) deliver(0);
  await flush(4);
  adopt();
  if (p.screen().kind === "workspace") lastFailedSave = null;
  check("end");
  return trace;
}

const RUNS = Number(process.env.R3_RANDOM_RUNS || 400);
const FIRST_SEED = Number(process.env.R3_FIRST_SEED || 1);

test(`R3-C1 random orders: no workspace or key during a lock, no stale or foreign key (${RUNS} seeds from ${FIRST_SEED})`, async () => {
  for (let seed = FIRST_SEED; seed < FIRST_SEED + RUNS; seed++) {
    try {
      await randomRun(seed, { checkWarning: false });
    } catch (error) {
      record("C1", seed, error.trace || [], error.message);
      assert.fail(`${error.message}\nrerun: R3_FIRST_SEED=${seed} R3_RANDOM_RUNS=1`);
    }
  }
});

test(`R3-C2 random orders: after a failed save the lock screen keeps the warning (${RUNS} seeds from ${FIRST_SEED})`, async () => {
  for (let seed = FIRST_SEED; seed < FIRST_SEED + RUNS; seed++) {
    try {
      await randomRun(seed, { checkWarning: true });
    } catch (error) {
      record("C2", seed, error.trace || [], error.message);
      assert.fail(`${error.message}\nrerun: R3_FIRST_SEED=${seed} R3_RANDOM_RUNS=1`);
    }
  }
});
