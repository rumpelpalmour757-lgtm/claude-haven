import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import * as accountState from "./account-lock.mjs";

// Fictional accounts and a fictional key. The key must never reach the UI
// state, an error, a log line or a notice after the operation went stale.
const KEY = "FICTIONAL-RECOVERY-KEY-0000";
const A = "binding-account-a";
const B = "binding-account-b";
const viewA = (extra = {}) => ({ exists: true, unlocked: true, device_binding: A, username: "test-a", recovery_ready: true, ...extra });
const viewB = (extra = {}) => ({ exists: true, unlocked: true, device_binding: B, username: "test-b", recovery_ready: true, ...extra });

const deferred = () => {
  let resolve, reject;
  const promise = new Promise((ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
};
const settled = () => new Promise((resolve) => setTimeout(resolve, 0));
const offline = () => new Error("offline");
const outcome = (promise) => promise.then((value) => ({ value }), (error) => ({ error }));

const printed = [];
for (const name of ["log", "info", "warn", "error", "debug"]) {
  const original = console[name];
  console[name] = (...args) => { printed.push(args.map(String).join(" ")); return original.apply(console, args); };
}

// Runs AccountProvider's own account logic with a controlled API. Every
// setter call is recorded as a frame, which is at least as fine-grained as
// what React can render.
const harness = () => {
  const calls = [];
  const frames = [];
  const errors = [];
  let account = null;
  let recovery = null;
  let missed = null;
  let controller;
  const frame = () => frames.push({
    account, recovery, missed,
    visible: accountState.visibleRecovery?.(controller.state, recovery, account) ?? null,
  });
  const update = (current, next) => (typeof next === "function" ? next(current) : next);
  controller = accountState.createAccountController({
    api: (path, input) => {
      const call = { path, input, ...deferred() };
      calls.push(call);
      return call.promise;
    },
    setAccount: (next) => { account = update(account, next); frame(); },
    setRecovery: (next) => { recovery = update(recovery, next); frame(); },
    setMissedRecovery: (next) => { missed = update(missed, next); frame(); },
    setError: (message) => errors.push(message),
    setDeviceCheck: () => {},
    setDeviceNotice: () => {},
    setLogoutNotice: () => {},
  });
  const next = (path) => {
    const index = calls.findIndex((call) => call.path === path);
    assert.notEqual(index, -1, `no pending ${path}`);
    return calls.splice(index, 1)[0];
  };
  const pending = (path) => calls.some((call) => call.path === path);
  // Answers every status read that is waiting now or starts while answering.
  const answerReads = async (answer) => {
    await settled();
    while (pending("/account")) {
      const call = next("/account");
      if (answer instanceof Error) call.reject(answer); else call.resolve(answer);
      await settled();
    }
  };
  const start = async (view) => {
    const read = controller.refresh();
    next("/account").resolve(view);
    await read;
  };
  return {
    controller, next, pending, answerReads, start, frames, errors,
    get account() { return account; },
    get recovery() { return recovery; },
    get missed() { return missed; },
    since: (mark) => frames.slice(mark),
  };
};

const leaked = (h) => [JSON.stringify(h.frames), JSON.stringify(h.errors), ...printed].some((text) => text.includes(KEY));
const generate = (h) => outcome(h.controller.act("recovery-generate", { password: "test-password" }));
const lateKeyReply = (h, view = viewA()) => h.next("/account/recovery-generate").resolve({ ...view, recovery_key: KEY });

// After the operation went stale, no frame may hold the key page or A's open
// workspace, and A gets a notice without the key.
const assertDropped = async (h, mark, run, { openAfter = false } = {}) => {
  const result = await run;
  const frames = h.since(mark);
  for (const f of frames) {
    assert.equal(f.recovery, null, "the key page was set after the operation went stale");
    assert.equal(f.visible, null);
  }
  if (!openAfter) {
    // Once A's open workspace is gone, nothing may bring it back.
    const aOpen = (f) => f.account?.device_binding === A && f.account.unlocked;
    const gone = frames.findIndex((f) => !aOpen(f));
    assert.notEqual(gone, -1, "A's workspace was never covered");
    assert.ok(!frames.slice(gone).some(aOpen), "A's workspace was written back");
  }
  assert.ok(result.error, "the stale operation reported success");
  assert.ok(!String(result.error.message).includes(KEY));
  assert.deepEqual(h.missed, { binding: A, action: "recovery-generate" });
  assert.ok(!leaked(h), "the key appeared in state, an error or a log line");
};

const lockReply = { lock: viewA({ unlocked: false }), suspend: viewA({ unlocked: false }), logout: {} };

for (const action of ["lock", "suspend", "logout"]) {
  test(`${action}: A's recovery key that returns after the ${action} completed is not shown`, async () => {
    const h = harness();
    await h.start(viewA());
    const run = generate(h);
    await settled();
    const mark = h.frames.length;
    const locking = h.controller.act(action);
    await settled();
    h.next(`/account/${action}`).resolve(lockReply[action]);
    await h.answerReads(viewA({ unlocked: false }));
    await locking;
    lateKeyReply(h);
    await h.answerReads(viewA({ unlocked: false }));
    await assertDropped(h, mark, run);
    assert.equal(h.account.unlocked, false);
  });
}

test("lock: A's recovery key that returns while the lock request is still pending is not shown", async () => {
  const h = harness();
  await h.start(viewA());
  const run = generate(h);
  await settled();
  const mark = h.frames.length;
  const locking = h.controller.act("lock");
  await settled();
  lateKeyReply(h);
  await settled();
  h.next("/account/lock").resolve(viewA({ unlocked: false }));
  await h.answerReads(viewA({ unlocked: false }));
  await locking;
  await assertDropped(h, mark, run);
});

test("switch: A's recovery key that returns after the status shows account B is not shown", async () => {
  const h = harness();
  await h.start(viewA());
  const run = generate(h);
  await settled();
  const poll = h.controller.refresh();
  h.next("/account").resolve(viewB());
  await poll;
  const mark = h.frames.length;
  lateKeyReply(h);
  await h.answerReads(viewB());
  await assertDropped(h, mark, run);
  for (const f of h.since(mark)) assert.notEqual(f.account?.device_binding, A, "A's account was written back over B");
  assert.equal(accountState.visibleMissedRecovery(h.missed, h.account), null, "B saw A's notice");
});

test("switch: a stale reply that names the current account is still not trusted", async () => {
  const h = harness();
  await h.start(viewA());
  const run = generate(h);
  await settled();
  const poll = h.controller.refresh();
  h.next("/account").resolve(viewB());
  await poll;
  const mark = h.frames.length;
  lateKeyReply(h, viewB());
  await h.answerReads(viewB());
  const result = await run;
  assert.ok(result.error);
  for (const f of h.since(mark)) assert.equal(f.recovery, null);
  assert.ok(!leaked(h));
});

test("switch: when the server changed account before the client noticed, the check read stops the key", async () => {
  const h = harness();
  await h.start(viewA());
  const run = generate(h);
  await settled();
  const mark = h.frames.length;
  lateKeyReply(h);
  await h.answerReads(viewB());
  await assertDropped(h, mark, run);
});

test("a 423 from another request locks A: the late key is not shown", async () => {
  const h = harness();
  await h.start(viewA());
  const run = generate(h);
  await settled();
  const mark = h.frames.length;
  h.controller.locked();
  await h.answerReads(viewA({ unlocked: false }));
  lateKeyReply(h);
  await h.answerReads(viewA({ unlocked: false }));
  await assertDropped(h, mark, run);
});

test("the session ends (401): the late key is not shown", async () => {
  const h = harness();
  await h.start(viewA());
  const run = generate(h);
  await settled();
  const mark = h.frames.length;
  const poll = h.controller.refresh().catch(() => {});
  h.next("/account").reject(Object.assign(new Error("未登录"), { status: 401 }));
  await poll;
  lateKeyReply(h);
  await h.answerReads(Object.assign(new Error("未登录"), { status: 401 }));
  await assertDropped(h, mark, run);
});

for (const reachable of [{ unlocked: false }, { unlocked: true }]) {
  test(`offline lock, then reconnect showing ${reachable.unlocked ? "the lock did not take effect" : "A locked"}: the late key stays hidden`, async () => {
    const h = harness();
    await h.start(viewA());
    const run = generate(h);
    await settled();
    const mark = h.frames.length;
    const locking = outcome(h.controller.act("lock"));
    await settled();
    h.next("/account/lock").reject(offline());
    await h.answerReads(offline());
    assert.ok((await locking).error);
    lateKeyReply(h);
    await h.answerReads(offline());
    assert.equal(h.account.unlocked, false, "the workspace was shown while offline");
    const poll = h.controller.refresh();
    h.next("/account").resolve(viewA(reachable));
    await poll;
    await assertDropped(h, mark, run, { openAfter: true });
    assert.equal(h.account.unlocked, reachable.unlocked);
    assert.deepEqual(accountState.visibleMissedRecovery(h.missed, h.account), { binding: A, action: "recovery-generate" });
  });
}

test("normal generate: the key page shows once, with a status read that started after the reply", async () => {
  const h = harness();
  await h.start(viewA());
  const run = generate(h);
  await settled();
  lateKeyReply(h);
  await h.answerReads(viewA());
  const result = await run;
  assert.ok(!result.error);
  assert.equal(h.recovery?.key, KEY);
  assert.equal(h.recovery.reset, false);
  assert.equal(h.missed, null);
  assert.equal(accountState.visibleRecovery(h.controller.state, h.recovery, h.account)?.key, KEY);
});

test("normal generate: a background read started before the reply does not swallow the key", async () => {
  const h = harness();
  await h.start(viewA());
  const run = generate(h);
  await settled();
  const background = h.controller.refresh();
  await settled();
  const early = h.next("/account");
  lateKeyReply(h);
  await settled();
  early.resolve(viewA({ recovery_ready: false }));
  await background;
  await h.answerReads(viewA());
  assert.ok(!(await run).error);
  const poll = h.controller.refresh();
  h.next("/account").resolve(viewA());
  await poll;
  assert.equal(h.recovery?.key, KEY);
  assert.equal(accountState.visibleRecovery(h.controller.state, h.recovery, h.account)?.key, KEY);
});

test("normal generate: a check read that fails offline keeps the key until a later read confirms it", async () => {
  const h = harness();
  await h.start(viewA());
  const run = generate(h);
  await settled();
  lateKeyReply(h);
  await h.answerReads(offline());
  assert.ok(!(await run).error);
  const poll = h.controller.refresh();
  h.next("/account").resolve(viewA());
  await poll;
  assert.equal(h.recovery?.key, KEY);
  assert.equal(h.missed, null);
});

test("legitimate reset on the lock screen shows the new key while A stays locked", async () => {
  const h = harness();
  await h.start(viewA({ unlocked: false }));
  const run = outcome(h.controller.act("recovery-reset", { recovery_key: "old", password: "new", confirm_password: "new" }));
  await settled();
  h.next("/account/recovery-reset").resolve({ ...viewA({ unlocked: false }), recovery_key: KEY });
  await h.answerReads(viewA({ unlocked: false }));
  assert.ok(!(await run).error);
  assert.equal(h.recovery?.key, KEY);
  assert.equal(h.recovery.reset, true);
  assert.equal(accountState.visibleRecovery(h.controller.state, h.recovery, h.account)?.key, KEY);
});

test("legitimate create shows the first key", async () => {
  const h = harness();
  await h.start({ exists: false, unlocked: false, device_binding: A });
  const run = outcome(h.controller.act("create", { username: "test-a", password: "p", confirm_password: "p" }));
  await settled();
  h.next("/account/create").resolve({ ...viewA(), recovery_key: KEY });
  await h.answerReads(viewA());
  assert.ok(!(await run).error);
  assert.equal(h.recovery?.key, KEY);
});

test("a stale reset tells A to sign in with the new password, without the key", async () => {
  const h = harness();
  await h.start(viewA({ unlocked: false }));
  const run = outcome(h.controller.act("recovery-reset", { recovery_key: "old", password: "new", confirm_password: "new" }));
  await settled();
  const poll = h.controller.refresh();
  h.next("/account").resolve(viewB({ unlocked: false }));
  await poll;
  h.next("/account/recovery-reset").resolve({ ...viewA({ unlocked: false }), recovery_key: KEY });
  await h.answerReads(viewB({ unlocked: false }));
  assert.ok((await run).error);
  assert.equal(h.recovery, null);
  assert.deepEqual(h.missed, { binding: A, action: "recovery-reset" });
  assert.ok(!leaked(h));
});

test("locking while the key page is open hides it in the same step", async () => {
  const h = harness();
  await h.start(viewA());
  const run = generate(h);
  await settled();
  lateKeyReply(h);
  await h.answerReads(viewA());
  await run;
  const mark = h.frames.length;
  const locking = h.controller.act("lock");
  // The handler that starts the lock has already covered both, before the
  // request is answered; React renders the whole handler as one step.
  assert.equal(h.recovery, null);
  assert.equal(h.account.unlocked, false);
  await settled();
  for (const f of h.since(mark)) assert.equal(f.visible, null);
  h.next("/account/lock").resolve(viewA({ unlocked: false }));
  await locking;
});

test("A's notice clears after A generates a key again", async () => {
  const h = harness();
  await h.start(viewA());
  const stale = generate(h);
  await settled();
  const locking = h.controller.act("lock");
  await settled();
  h.next("/account/lock").resolve(viewA({ unlocked: false }));
  await locking;
  lateKeyReply(h);
  await h.answerReads(viewA({ unlocked: false }));
  assert.ok((await stale).error);
  const unlock = h.controller.act("unlock", { password: "test-password" });
  await settled();
  h.next("/account/unlock").resolve(viewA());
  await unlock;
  await h.answerReads(viewA());
  const again = generate(h);
  await settled();
  lateKeyReply(h);
  await h.answerReads(viewA());
  assert.ok(!(await again).error);
  assert.equal(h.missed, null);
  assert.equal(h.recovery?.key, KEY);
});

test("the stale-key notices are translated in every catalog", () => {
  const read = (path) => JSON.parse(readFileSync(new URL(path, import.meta.url), "utf8"));
  for (const { id } of read("../../internal/uilocale/languages.json").slice(1)) {
    const catalog = read(`./locales/${id}.json`);
    for (const source of [accountState.staleRecoveryNotice, accountState.staleResetNotice]) {
      assert.ok(catalog[source]?.trim(), `${id} is missing "${source}"`);
    }
  }
});
