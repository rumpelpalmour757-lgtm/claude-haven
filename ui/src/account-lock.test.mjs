import assert from "node:assert/strict";
import test from "node:test";
import { beginRead, coversWorkspace, lockAccount, newStatusState } from "./account-lock.mjs";

const deferred = () => {
  let resolve, reject;
  const promise = new Promise((ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
};
const settled = () => new Promise((resolve) => setTimeout(resolve, 0));

// Mirrors the status refresh and lock path in account.jsx with a controlled
// mock API: every call waits until the test answers it.
const provider = () => {
  const state = newStatusState();
  const calls = [];
  const views = [];
  let account = { unlocked: true };
  const setAccount = (next) => {
    account = typeof next === "function" ? next(account) : next;
    views.push(account?.unlocked ? "shown" : "covered");
  };
  const api = (path) => {
    const call = { path, ...deferred() };
    calls.push(call);
    return call.promise;
  };
  const refresh = async () => {
    const applicable = beginRead(state);
    const value = await api("/account");
    if (applicable()) setAccount(value);
    return value;
  };
  const act = (action) => {
    assert.ok(coversWorkspace(action));
    return lockAccount({
      state,
      cover: () => setAccount((value) => value && { ...value, unlocked: false }),
      request: async () => {
        const value = await api(`/account/${action}`);
        setAccount(value);
        return value;
      },
      reconcile: () => refresh(),
    });
  };
  const next = (path) => {
    const index = calls.findIndex((call) => call.path === path);
    assert.notEqual(index, -1, `no pending ${path}`);
    return calls.splice(index, 1)[0];
  };
  return { act, refresh, next, views, get account() { return account; }, state };
};

for (const action of ["lock", "suspend"]) {
  test(`${action}: the workspace is covered before the request is sent`, async () => {
    const view = provider();
    const run = view.act(action);
    await settled();
    assert.equal(view.account.unlocked, false);
    view.next(`/account/${action}`).resolve({ unlocked: false });
    assert.deepEqual(await run, { unlocked: false });
    assert.deepEqual(view.views, ["covered", "covered"]);
  });

  test(`${action}: an old status that returns during the request does not show the workspace`, async () => {
    const view = provider();
    const run = view.act(action);
    view.refresh().catch(() => {});
    await settled();
    view.next("/account").resolve({ unlocked: true });
    await settled();
    assert.equal(view.account.unlocked, false);
    view.next(`/account/${action}`).resolve({ unlocked: false });
    await run;
    assert.deepEqual(view.views, ["covered", "covered"]);
  });

  test(`${action}: a status read started before the request is ignored when it returns later`, async () => {
    const view = provider();
    view.refresh().catch(() => {});
    const run = view.act(action);
    await settled();
    view.next(`/account/${action}`).resolve({ unlocked: false });
    await run;
    view.next("/account").resolve({ unlocked: true });
    await settled();
    assert.deepEqual(view.views, ["covered", "covered"]);
  });

  test(`${action}: an old status, then a failed request while offline, keeps the workspace covered`, async () => {
    const view = provider();
    const run = view.act(action);
    view.refresh().catch(() => {});
    await settled();
    view.next("/account").resolve({ unlocked: true });
    await settled();
    view.next(`/account/${action}`).reject(new Error("保存失败"));
    await settled();
    view.next("/account").reject(new Error("offline"));
    await assert.rejects(run, /保存失败/);
    assert.equal(view.account.unlocked, false);
    assert.ok(!view.views.includes("shown"));
  });

  test(`${action}: an old status that returns after the request failed is ignored; the later read decides`, async () => {
    const view = provider();
    const run = view.act(action);
    view.refresh().catch(() => {});
    await settled();
    view.next(`/account/${action}`).reject(new Error("网络中断"));
    await settled();
    const stale = view.next("/account");
    const reconcile = view.next("/account");
    stale.resolve({ unlocked: true });
    await settled();
    assert.equal(view.account.unlocked, false);
    reconcile.resolve({ unlocked: false });
    await assert.rejects(run, /网络中断/);
    assert.deepEqual(view.views, ["covered", "covered"]);
  });

  test(`${action}: once back online the first fresh status read is applied`, async () => {
    for (const actual of [{ unlocked: false }, { unlocked: true }]) {
      const view = provider();
      const run = view.act(action);
      view.next(`/account/${action}`).reject(new Error("网络中断"));
      await settled();
      view.next("/account").reject(new Error("offline"));
      await assert.rejects(run, /网络中断/);
      assert.equal(view.account.unlocked, false);
      const poll = view.refresh();
      view.next("/account").resolve(actual);
      await poll;
      // The controller's answer decides; a lock that never took effect shows
      // the workspace again only once the controller says so.
      assert.equal(view.account.unlocked, actual.unlocked);
    }
  });
}

test("repeated lock clicks: no status read shows the workspace until every request has ended", async () => {
  const view = provider();
  const first = view.act("lock");
  const second = view.act("suspend");
  view.refresh().catch(() => {});
  await settled();
  view.next("/account/lock").reject(new Error("保存失败"));
  await settled();
  // The first request's check runs while the second is still in flight.
  view.next("/account").resolve({ unlocked: true });
  view.next("/account").resolve({ unlocked: true });
  await assert.rejects(first, /保存失败/);
  assert.equal(view.account.unlocked, false);
  view.next("/account/suspend").resolve({ unlocked: false });
  await second;
  assert.ok(!view.views.includes("shown"));
  assert.equal(view.state.locks, 0);
});

test("only lock and suspend cover the workspace", () => {
  assert.ok(coversWorkspace("lock"));
  assert.ok(coversWorkspace("suspend"));
  for (const action of ["logout", "unlock", "recovery-reset", "rename"]) assert.ok(!coversWorkspace(action));
});
