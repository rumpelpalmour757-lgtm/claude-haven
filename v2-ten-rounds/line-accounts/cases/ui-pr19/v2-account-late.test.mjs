import assert from "node:assert/strict";
import test from "node:test";
import * as accountState from "./account-lock.mjs";

const KEY = "V2-SECRET-20261218-9JBP";
const A = "binding-account-a";
const B = "binding-account-b";
const viewA = (extra = {}) => ({ exists: true, unlocked: true, device_binding: A, username: "v2-a", recovery_ready: true, ...extra });
const viewB = (extra = {}) => ({ exists: true, unlocked: true, device_binding: B, username: "v2-b", recovery_ready: true, ...extra });
const deferred = () => {
  let resolve, reject;
  const promise = new Promise((ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
};
const settled = () => new Promise((resolve) => setTimeout(resolve, 0));
const httpError = (status) => Object.assign(new Error("HTTP " + status), { status });
const outcome = (promise) => promise.then((value) => ({ value }), (error) => ({ error }));

const harness = () => {
  const calls = [];
  const frames = [];
  const errors = [];
  let account = null;
  let recovery = null;
  let missed = null;
  let controller;
  const frame = () => frames.push({ account, recovery, missed, visible: accountState.visibleRecovery(controller.state, recovery, account) });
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
    get account() { return account; }, get recovery() { return recovery; }, get missed() { return missed; },
    since: (mark) => frames.slice(mark),
  };
};

for (const action of ["recovery-generate", "recovery-reset"]) {
  test(`V2 final 401 then stale unlocked=true cannot restore ${action} result or workspace`, async () => {
    const h = harness();
    await h.start(viewA());
    const run = outcome(h.controller.act(action, { password: "new-pass", recovery_key: "old-key" }));
    await settled();
    h.next(`/account/${action}`).reject(httpError(401));
    await settled();
    const mark = h.frames.length;
    h.controller.locked();
    await h.answerReads(viewA({ unlocked: true }));
    const result = await run;
    assert.ok(result.error, "operation reported success after final 401");
    for (const frame of h.since(mark)) {
      assert.equal(frame.recovery, null, "old key page reappeared");
      assert.equal(frame.visible, null);
      assert.ok(!(frame.account?.device_binding === A && frame.account.unlocked), "old unlocked=true restored the workspace");
    }
    assert.ok(!h.account || !h.account.unlocked, "account state still shows A open");
    assert.equal(h.recovery, null);
    assert.deepEqual(h.missed, { binding: A, action });
    assert.ok(!JSON.stringify(h.frames).includes(KEY));
    assert.ok(!JSON.stringify(h.errors).includes(KEY));
  });
}

test("V2 create/unlock follow-up after session 401 cannot apply a stale unlocked=true reply", async () => {
  for (const action of ["create", "unlock"]) {
    const h = harness();
    await h.start(viewA({ unlocked: false, exists: action !== "create" }));
    const run = outcome(h.controller.act(action, { password: "test-pass", confirm_password: "test-pass" }));
    await settled();
    h.next(`/account/${action}`).reject(httpError(401));
    await settled();
    const mark = h.frames.length;
    h.controller.locked();
    await h.answerReads(viewA({ unlocked: true }));
    const result = await run;
    assert.ok(result.error);
    for (const frame of h.since(mark)) {
      assert.ok(!(frame.account?.device_binding === A && frame.account.unlocked), `${action} wrote stale unlocked=true`);
    }
    assert.ok(!h.account || !h.account.unlocked);
    assert.equal(h.recovery, null);
  }
});

test("V2 A unlock returning 423 after B is shown must not lock B after the refresh", async () => {
  const h = harness();
  await h.start(viewA({ unlocked: true }));
  const run = outcome(h.controller.act("unlock", { password: "a-pass" }));
  await settled();
  h.next("/account/unlock").reject(httpError(423));
  await settled();
  const mark = h.frames.length;
  // The same connection is then switched to an already-unlocked B before the
  // late 423 is processed.
  const switchRead = h.controller.refresh();
  h.next("/account").resolve(viewB({ unlocked: true }));
  await switchRead;
  h.controller.locked();
  await h.answerReads(viewB({ unlocked: true }));
  const result = await run;
  assert.ok(result.error);
  for (const frame of h.since(mark)) {
    assert.ok(!(frame.account?.device_binding === B && frame.account.unlocked === false), "late A 423 locked B");
  }
  assert.equal(h.account.device_binding, B);
  assert.equal(h.account.unlocked, true);
});
