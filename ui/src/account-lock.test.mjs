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
const provider = (initial = { unlocked: true }) => {
  const calls = [];
  const views = [];
  let account = initial;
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
    act, controller, refresh: controller.refresh, locked: controller.locked, next, views, state: controller.state,
    get account() { return account; },
    get lockNotice() { return lockNotice; },
    get statusNotice() { return statusNotice; },
  };
};

// A fictional open account with everything the controller's status sends
// while it is unlocked.
const openAccount = () => ({
  exists: true, unlocked: true, device_binding: "binding-test", username: "test-user",
  avatar: "data:image/png;base64,AAAA", recovery_ready: true, trusted_login: true,
  devices: { automatic: "device-test" }, require_authentication: false, background_running: true,
  legacy_key_migration_required: true, legacy_key_warning: "fictional legacy warning",
});

// What internal/workbench's viewFor sends for the same account once it is
// locked: no name, avatar or migration details, and after a manual lock the
// account's own sign-in is required again.
const assertLockedView = (account) => {
  assert.equal(account.unlocked, false);
  assert.equal(account.require_authentication, true, "a covered account still allows a trusted-login resume");
  assert.equal(account.username, "", "the lock screen shows the name a locked status hides");
  for (const hidden of ["avatar", "legacy_key_migration_pending", "legacy_key_migration_required", "legacy_key_warning"]) {
    assert.equal(account[hidden], undefined, `the lock screen keeps ${hidden}`);
  }
  assert.equal(account.device_binding, "binding-test");
  assert.equal(account.exists, true);
  assert.equal(account.recovery_ready, true);
  assert.equal(account.trusted_login, true);
  assert.deepEqual(account.devices, { automatic: "device-test" });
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

  test(`${action}: the cover asks for the account's own sign-in and shows only what a locked status shows`, async () => {
    const view = provider(openAccount());
    const run = view.act(action);
    // AccountGate resumes a trusted login, and starts an automatic device
    // unlock, only while require_authentication is false. A manual lock makes
    // the controller refuse both, so the cover must not invite them before a
    // status read has decided.
    assertLockedView(view.account);
    await settled();
    assertLockedView(view.account);
    const reply = { ...openAccount(), unlocked: false, username: "", avatar: undefined,
      legacy_key_migration_required: undefined, legacy_key_warning: undefined, require_authentication: action === "lock" };
    view.next(`/account/${action}`).resolve(reply);
    await run;
    // The controller's own reply decides afterwards.
    assert.deepEqual(view.account, reply);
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

test("a 423 shows only what a locked status shows until a status read decides", async () => {
  const view = provider(openAccount());
  view.locked();
  assertLockedView(view.account);
  const status = { ...openAccount(), unlocked: false, username: "", avatar: undefined,
    legacy_key_migration_required: undefined, legacy_key_warning: undefined };
  view.next("/account").resolve(status);
  await settled();
  // A restart or another window's suspend leaves require_authentication
  // false; the status read, not the guess, then allows the resume.
  assert.deepEqual(view.account, status);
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

test("accountFormScope stays stable across same-account refreshes and changes on account switch or session end", async () => {
  const view = provider(null);
  const lockedA = { exists: true, unlocked: false, device_binding: "binding-a", recovery_ready: true, username: "" };
  const lockedB = { exists: true, unlocked: false, device_binding: "binding-b", recovery_ready: true, username: "" };

  const first = view.refresh();
  view.next("/account").resolve(lockedA);
  await first;
  const scopeA = accountState.accountFormScope(view.state, view.account);
  assert.ok(scopeA);

  // Routine refresh of the same locked account preserves the form scope.
  const same = view.refresh();
  view.next("/account").resolve({ ...lockedA });
  await same;
  assert.equal(accountState.accountFormScope(view.state, view.account), scopeA);

  // Switching to account B changes the form scope immediately.
  const switched = view.refresh();
  view.next("/account").resolve(lockedB);
  await switched;
  const scopeB = accountState.accountFormScope(view.state, view.account);
  assert.ok(scopeB);
  assert.notEqual(scopeB, scopeA);

  // Switching back to A starts a new epoch, so stale A state can never be resurrected.
  const backToA = view.refresh();
  view.next("/account").resolve(lockedA);
  await backToA;
  const scopeA2 = accountState.accountFormScope(view.state, view.account);
  assert.ok(scopeA2);
  assert.notEqual(scopeA2, scopeA);
  assert.notEqual(scopeA2, scopeB);
});

test("refresh treats 401 as session end and 423 as locked account without conflating them", async () => {
  const lockedA = { exists: true, unlocked: false, device_binding: "binding-a", recovery_ready: true, username: "" };
  const view = provider(null);
  const init = view.refresh();
  view.next("/account").resolve(lockedA);
  await init;
  const scopeBefore = accountState.accountFormScope(view.state, view.account);

  // A 423 on an already-locked account keeps its locked view and form scope.
  const lockedRead = view.refresh();
  view.next("/account").reject(Object.assign(new Error("账户已锁定"), { status: 423 }));
  await assert.rejects(lockedRead, /账户已锁定/);
  assert.equal(view.account?.device_binding, "binding-a");
  assert.equal(view.account?.unlocked, false);
  assert.equal(accountState.accountFormScope(view.state, view.account), scopeBefore);

  // A 401 ends the session, clears account to null, and invalidates the form scope.
  const expiredRead = view.refresh();
  view.next("/account").reject(Object.assign(new Error("会话已失效"), { status: 401 }));
  await assert.rejects(expiredRead, /会话已失效/);
  assert.equal(view.account, null);
  assert.equal(accountState.accountFormScope(view.state, view.account), null);
});

for (const action of ["create", "unlock", "recovery-reset"]) {
  test(`final 401 during ${action} invalidates in-flight refresh and never rebounds unlocked workspace`, async () => {
    const startView = action === "create"
      ? { exists: false, unlocked: false, device_binding: "binding-a", username: "" }
      : { exists: true, unlocked: false, device_binding: "binding-a", recovery_ready: true, username: "" };
    const view = provider(null);
    const init = view.refresh();
    view.next("/account").resolve(startView);
    await init;

    // 1. Start operation, hold reply
    const op = view.controller.act(action);
    const opCall = view.next(`/account/${action}`);
    // 2. Start /account read while operation in flight, hold reply
    const staleRead = view.refresh().catch(() => {});
    const staleCall = view.next("/account");
    // 3. Operation fails with final 401
    opCall.reject(Object.assign(new Error("会话已失效"), { status: 401 }));
    await assert.rejects(op, /会话已失效/);
    assert.equal(view.account, null, "401 must immediately clear account");
    assert.equal(accountState.accountFormScope(view.state, view.account), null);
    // 4. Stale refresh arrives with unlocked=true -> must be ignored!
    staleCall.resolve({ ...startView, exists: true, unlocked: true, username: "user-a" });
    await staleRead;
    assert.equal(view.account, null, "stale refresh must never re-expose unlocked workspace after 401");
    // 5. Fresh valid refresh recovers cleanly
    const fresh = view.refresh();
    view.next("/account").resolve({ exists: true, unlocked: true, device_binding: "binding-b", username: "user-b" });
    await fresh;
    assert.equal(view.account?.unlocked, true);
    assert.equal(view.account?.device_binding, "binding-b");
  });
}

test("attributed 423 events ignore stale account/session/connection while locking current session immediately", async () => {
  let conn = "conn-1";
  const view = provider(null);
  // Build controller with explicit getConnectionId to exercise real event provenance
  const calls = [];
  let account = null;
  const ctrl = createAccountController({
    api: (path) => {
      const call = { path, ...deferred() };
      calls.push(call);
      return call.promise;
    },
    getConnectionId: () => conn,
    setAccount: (next) => { account = typeof next === "function" ? next(account) : next; },
    setError: () => {},
    setRecovery: () => {},
    setMissedRecovery: () => {},
    setDeviceCheck: () => {},
    setDeviceNotice: () => {},
    setLogoutNotice: () => {},
  });
  const nextCall = (path) => {
    const i = calls.findIndex((c) => c.path === path);
    assert.notEqual(i, -1, `missing ${path}`);
    return calls.splice(i, 1)[0];
  };
  const prime = async (v) => {
    const r = ctrl.refresh();
    nextCall("/account").resolve(v);
    await r;
  };
  const lockedA = { exists: true, unlocked: false, device_binding: "binding-a", username: "" };
  const unlockedA = { exists: true, unlocked: true, device_binding: "binding-a", username: "user-a" };
  const unlockedB = { exists: true, unlocked: true, device_binding: "binding-b", username: "user-b" };

  await prime(lockedA);
  const snapA = { connectionId: "conn-1", hasSessionSnapshot: true, generation: ctrl.state.generation, binding: ctrl.state.binding };

  // Switch to B unlocked on SAME connection -> stale 423 from A must NOT lock B
  await prime(unlockedB);
  ctrl.locked({ detail: { ...snapA, source: "api", path: "/account/unlock" } });
  assert.equal(account?.unlocked, true);
  assert.equal(account?.device_binding, "binding-b");
  assert.equal(calls.length, 0, "stale 423 must not trigger refresh");

  // Switch B -> A unlocked (A->B->A) -> stale 423 from A's first generation must NOT lock A2
  await prime(unlockedA);
  ctrl.locked({ detail: { ...snapA, source: "upload", path: "/input/files/browser/u1" } });
  assert.equal(account?.unlocked, true);
  assert.equal(account?.device_binding, "binding-a");

  // Current valid A2 receives real 423 -> IMMEDIATELY locks A2
  const snapA2 = { connectionId: "conn-1", hasSessionSnapshot: true, generation: ctrl.state.generation, binding: ctrl.state.binding };
  ctrl.locked({ detail: { ...snapA2, source: "api", path: "/projects" } });
  assert.equal(account?.unlocked, false);
  nextCall("/account").resolve(lockedA);
  await settled();

  // Switch connection -> stale event from conn-1 ignored on conn-2
  conn = "conn-2";
  await prime(unlockedB);
  ctrl.locked({ detail: { connectionId: "conn-1", hasSessionSnapshot: false, source: "api", path: "/projects" } });
  assert.equal(account?.unlocked, true);

  // Unattributed event with no detail conservatively locks
  ctrl.locked();
  assert.equal(account?.unlocked, false);
  nextCall("/account").resolve({ ...unlockedB, unlocked: false, username: "" });
  await settled();
  assert.ok(view.state);
});

test("late 401 from pre-unlock operation on same account does not wipe newly unlocked session", async () => {
  const calls = [];
  let account = null;
  const ctrl = createAccountController({
    api: (path) => {
      const d = deferred();
      calls.push({ path, ...d });
      return d.promise;
    },
    getConnectionId: () => "conn-1",
    setAccount: (next) => { account = typeof next === "function" ? next(account) : next; },
    setError: () => {},
    setRecovery: () => {},
    setMissedRecovery: () => {},
    setDeviceCheck: () => {},
    setDeviceNotice: () => {},
    setLogoutNotice: () => {},
  });
  const lockedA = { exists: true, unlocked: false, device_binding: "binding-a", username: "" };
  const unlockedA = { exists: true, unlocked: true, device_binding: "binding-a", username: "user-a" };

  // Start locked as A
  const p0 = ctrl.refresh();
  calls.shift().resolve(lockedA);
  await p0;
  assert.equal(account?.unlocked, false);

  // Old unlock attempt starts while A is locked (gen=1)
  const staleUnlock = ctrl.act("unlock", { password: "old" }).catch((e) => e);
  const unlockReq = calls.shift();

  // Meanwhile, same account A unlocks cleanly via newer session refresh (gen=2)
  const p1 = ctrl.refresh();
  calls.shift().resolve(unlockedA);
  await p1;
  assert.equal(account?.unlocked, true);

  // Now the old unlock attempt returns a late 401 -> MUST NOT expire newly unlocked A!
  const err401 = Object.assign(new Error("expired"), { status: 401 });
  unlockReq.reject(err401);
  await staleUnlock;
  assert.equal(account?.unlocked, true);
  assert.equal(account?.device_binding, "binding-a");
});

for (const conflict of ["locked", "other-locked", "other-open", "423"]) {
  test(`an out-of-order status cannot hide a concurrent lock or account change (${conflict})`, async () => {
    const view = provider(null);
    const begin = () => ({ done: view.refresh(), reply: view.next("/account") });
    const initial = begin();
    initial.reply.resolve(openAccount());
    await initial.done;
    const first = begin(), last = begin();
    last.reply.resolve(openAccount());
    await last.done;
    const account = conflict.startsWith("other") ? "second-binding" : openAccount().device_binding;
    const disputed = { ...openAccount(), device_binding: account, unlocked: conflict === "other-open" };
    if (conflict === "423") {
      first.reply.reject(Object.assign(new Error("locked"), { status: 423 }));
      await assert.rejects(first.done, { status: 423 });
    } else {
      first.reply.resolve(disputed);
      await first.done;
    }
    assert.equal(view.account.device_binding, account);
    assert.equal(view.account.unlocked, false);
    assert.equal(view.account.require_authentication, true);
    assert.equal(view.account.username, "");
    assert.equal(view.account.avatar, undefined);
    // The newly triggered check is the only request allowed to show a workspace.
    view.next("/account").reject(new Error("offline"));
    await settled();
    assert.equal(view.account.unlocked, false);
    const fresh = begin();
    fresh.reply.resolve({ ...disputed, unlocked: true });
    await fresh.done;
    assert.equal(view.account.unlocked, true);
  });
}

test("delayed locked status cannot cover a new A session after an A/B/A switch", async () => {
  const view = provider(null);
  const apply = async account => {
    const done = view.refresh();
    view.next("/account").resolve(account);
    await done;
  };
  await apply(openAccount());
  const first = view.refresh(), late = view.next("/account");
  await apply({ ...openAccount(), device_binding: "second-binding" });
  await apply(openAccount());
  late.resolve({ ...openAccount(), unlocked: false });
  await first;
  assert.equal(view.account.unlocked, true);
  assert.equal(view.account.device_binding, openAccount().device_binding);
});
