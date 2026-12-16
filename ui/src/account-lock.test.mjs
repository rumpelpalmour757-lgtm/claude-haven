import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import * as accountState from "./account-lock.mjs";

const { coversWorkspace, createAccountController } = accountState;

const deferred = () => {
  let resolve, reject;
  const promise = new Promise((ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
};
const settled = () => new Promise((resolve) => setTimeout(resolve, 0));

// Runs the account status logic that AccountProvider uses, with a controlled
// mock API: every call waits until the test answers it. lockNotice is what
// the lock screen shows (setLogoutNotice); statusNotice is what the account
// menu passes to the workspace's status line once it is shown
// (setDeviceNotice).
const provider = () => {
  const calls = [];
  const views = [];
  let account = { unlocked: true };
  let lockNotice = "";
  let statusNotice = "";
  const update = (current, next) => (typeof next === "function" ? next(current) : next);
  const setAccount = (next) => {
    account = update(account, next);
    views.push(account?.unlocked ? "shown" : "covered");
  };
  const api = (path) => {
    const call = { path, ...deferred() };
    calls.push(call);
    return call.promise;
  };
  const ignore = () => {};
  const controller = createAccountController({
    api, setAccount, setError: ignore, setRecovery: ignore, setDeviceCheck: ignore,
    setDeviceNotice: (next) => { statusNotice = update(statusNotice, next); },
    setLogoutNotice: (next) => { lockNotice = update(lockNotice, next); },
    setMissedRecovery: ignore,
  });
  const act = (action) => {
    assert.ok(coversWorkspace(action));
    return controller.act(action);
  };
  const next = (path) => {
    const index = calls.findIndex((call) => call.path === path);
    assert.notEqual(index, -1, `no pending ${path}`);
    return calls.splice(index, 1)[0];
  };
  return {
    act, refresh: controller.refresh, next, views, state: controller.state,
    get account() { return account; },
    get lockNotice() { return lockNotice; },
    get statusNotice() { return statusNotice; },
  };
};

// A failure whose text must never reach the lock screen or the status line.
const controllerError = () => new Error("fictional controller detail fictional-token-0000");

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

test("only lock, suspend and logout cover the workspace", () => {
  assert.ok(coversWorkspace("lock"));
  assert.ok(coversWorkspace("suspend"));
  // Logout covers too, so a reply begun before it cannot show the old account.
  assert.ok(coversWorkspace("logout"));
  for (const action of ["unlock", "recovery-reset", "recovery-generate", "create", "rename"]) assert.ok(!coversWorkspace(action));
});

for (const action of ["lock", "suspend"]) {
  test(`${action}: a refused request leaves a translated notice on the lock screen`, async () => {
    const view = provider();
    const run = view.act(action);
    await settled();
    view.next(`/account/${action}`).reject(controllerError());
    await settled();
    // The check read shows that the controller did lock the account.
    view.next("/account").resolve({ unlocked: false });
    await assert.rejects(run, /fictional controller detail/);
    assert.equal(view.account.unlocked, false);
    // The menu that asked for the lock was covered and cannot show the
    // error; the lock screen shows a fixed notice instead of the reply.
    assert.ok(view.lockNotice, "the lock screen shows nothing about the failed request");
    assert.ok(!view.lockNotice.includes("fictional"));
    assert.equal(view.lockNotice, accountState.lockFailedNotice);
    assert.equal(view.statusNotice, "");
  });

  test(`${action}: a request that fails while offline leaves the notice on the lock screen`, async () => {
    const view = provider();
    const run = view.act(action);
    await settled();
    view.next(`/account/${action}`).reject(new Error("offline"));
    await settled();
    view.next("/account").reject(new Error("offline"));
    await assert.rejects(run, /offline/);
    assert.equal(view.account.unlocked, false);
    assert.ok(view.lockNotice, "the lock screen shows nothing about the failed request");
    assert.equal(view.lockNotice, accountState.lockFailedNotice);
    assert.equal(view.statusNotice, "");
  });

  test(`${action}: a failed request that left the account open tells the user in the workspace`, async () => {
    const view = provider();
    const run = view.act(action);
    await settled();
    view.next(`/account/${action}`).reject(controllerError());
    await settled();
    // The check read shows that the lock never took effect.
    view.next("/account").resolve({ unlocked: true });
    await assert.rejects(run, /fictional controller detail/);
    assert.equal(view.account.unlocked, true);
    // The workspace is back, so a notice for the lock screen would never be
    // seen; the remounted account menu shows this one in the status line.
    assert.ok(view.statusNotice, "the reopened workspace shows nothing about the failed request");
    assert.ok(!view.statusNotice.includes("fictional"));
    assert.equal(view.statusNotice, accountState.lockNotDoneNotice);
    assert.equal(view.lockNotice, "");
  });
}

test("a lock that succeeds after an earlier one failed clears the failure notice", async () => {
  const view = provider();
  const first = view.act("lock");
  const second = view.act("lock");
  await settled();
  view.next("/account/lock").reject(controllerError());
  await settled();
  view.next("/account").resolve({ unlocked: true });
  await assert.rejects(first, /fictional controller detail/);
  // The second request is still in flight, so the workspace stays covered.
  assert.equal(view.account.unlocked, false);
  assert.ok(view.lockNotice, "the lock screen shows nothing about the failed request");
  assert.equal(view.lockNotice, accountState.lockFailedNotice);
  view.next("/account/lock").resolve({ unlocked: false });
  await second;
  assert.equal(view.lockNotice, "");
  assert.equal(view.statusNotice, "");
});

test("logout: a failed request that left the account open tells the user in the workspace", async () => {
  const view = provider();
  const run = view.act("logout");
  await settled();
  view.next("/account/logout").reject(controllerError());
  await settled();
  view.next("/account").resolve({ unlocked: true });
  await assert.rejects(run, /fictional controller detail/);
  assert.equal(view.account.unlocked, true);
  assert.ok(view.statusNotice, "the reopened workspace shows nothing about the failed logout");
  assert.ok(!view.statusNotice.includes("fictional"));
  assert.equal(view.statusNotice, accountState.logoutNotDoneNotice);
  assert.equal(view.lockNotice, "");
});

test("logout: a failed request keeps its notice on the lock screen while the account stays locked", async () => {
  const view = provider();
  const run = view.act("logout");
  await settled();
  view.next("/account/logout").reject(controllerError());
  await settled();
  view.next("/account").resolve({ unlocked: false });
  await assert.rejects(run, /fictional controller detail/);
  // Already the behaviour before lock failures had notices: a guard that the
  // lock and suspend handling does not replace logout's own notice.
  assert.equal(view.statusNotice, "");
  assert.equal(view.lockNotice, accountState.logoutFailedNotice);
});

test("the lock and logout notices are translated in every catalog", () => {
  const read = (path) => JSON.parse(readFileSync(new URL(path, import.meta.url), "utf8"));
  const notices = ["lockedNotice", "logoutFailedNotice", "lockFailedNotice", "lockNotDoneNotice", "logoutNotDoneNotice"];
  for (const name of notices) assert.equal(typeof accountState[name], "string", `${name} is not exported`);
  for (const { id } of read("../../internal/uilocale/languages.json").slice(1)) {
    const catalog = read(`./locales/${id}.json`);
    for (const name of notices) {
      const source = accountState[name];
      assert.ok(catalog[source]?.trim(), `${id} is missing ${name} "${source}"`);
    }
  }
});
