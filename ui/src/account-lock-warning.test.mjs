import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import * as accountState from "./account-lock.mjs";

// Fictional accounts and key only.
const KEY = "FICTIONAL-RECOVERY-KEY-1111";
const ALICE = "binding-alice-test";
const BOB = "binding-bob-test";
const alice = (extra = {}) => ({ exists: true, unlocked: true, device_binding: ALICE, username: "alice-test", recovery_ready: true, ...extra });
const bob = (extra = {}) => ({ exists: true, unlocked: true, device_binding: BOB, username: "bob-test", recovery_ready: true, ...extra });
// What a locked status carries: never the account name.
const locked = (view) => ({ ...view, unlocked: false, username: "" });
const saveFailed = () => Object.assign(new Error("当前账户已锁定，但未能保存锁定状态。重启 Cage 后可能需要再锁定一次"), { status: 400 });
const logoutSaveFailed = () => Object.assign(new Error("当前账户已锁定，但未能保存退出状态。重启后快捷登录可能仍有效，请检查存储后重新登录并退出"), { status: 400 });

const deferred = () => {
  let resolve, reject;
  const promise = new Promise((ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
};
const settled = () => new Promise((resolve) => setTimeout(resolve, 0));

// Runs AccountProvider's account logic with a controlled API and records what
// the lock screen reads: the connection error, the exit notice and the lock
// save notice for the account on screen.
const harness = () => {
  const calls = [];
  let account = null;
  let recovery = null;
  let error = "";
  let logoutNotice = "";
  let lockNotice = null;
  const update = (current, next) => (typeof next === "function" ? next(current) : next);
  const controller = accountState.createAccountController({
    api: (path, input) => {
      const call = { path, input, ...deferred() };
      calls.push(call);
      return call.promise;
    },
    setAccount: (next) => { account = update(account, next); },
    setRecovery: (next) => { recovery = update(recovery, next); },
    setMissedRecovery: () => {},
    setError: (message) => { error = message; },
    setDeviceCheck: () => {},
    setDeviceNotice: () => {},
    setLogoutNotice: (next) => { logoutNotice = update(logoutNotice, next); },
    setLockNotice: (next) => { lockNotice = update(lockNotice, next); },
  });
  const next = (path) => {
    const index = calls.findIndex((call) => call.path === path);
    assert.notEqual(index, -1, `no pending ${path}`);
    return calls.splice(index, 1)[0];
  };
  const read = async (view) => {
    const run = controller.refresh();
    next("/account").resolve(view);
    await run;
  };
  return {
    controller, next, read,
    get account() { return account; },
    get recovery() { return accountState.visibleRecovery(controller.state, recovery, account); },
    // The save warning the lock screen shows for the account it shows.
    get warning() { return accountState.visibleLockNotice?.(lockNotice, account) ?? null; },
    // Everything the lock screen can show as an alert.
    get screen() { return [error, logoutNotice, this.warning].filter(Boolean).join("\n"); },
  };
};

test("lock save failure: the lock screen says the lock was not saved after the status read confirms locked", async () => {
  const view = harness();
  await view.read(alice());
  const run = view.controller.act("lock");
  view.next("/account/lock").reject(saveFailed());
  await settled();
  // The reviewer's sequence: the status read after the failure succeeds and
  // reports the account locked, without any warning field.
  view.next("/account").resolve(locked(alice()));
  await assert.rejects(run, /未能保存锁定状态/);
  assert.equal(view.account.unlocked, false);
  assert.match(view.screen, /未能确认保存|未能保存/);
  assert.match(view.screen, /重启/);
});

test("lock save failure: later status reads do not wipe a warning that still holds", async () => {
  const view = harness();
  await view.read(alice());
  const run = view.controller.act("lock");
  view.next("/account/lock").reject(saveFailed());
  await settled();
  view.next("/account").resolve(locked(alice()));
  await assert.rejects(run);
  const shown = view.warning;
  assert.ok(shown);
  for (let i = 0; i < 3; i++) await view.read(locked(alice()));
  assert.equal(view.warning, shown);
  // Opening the account again ends it; locking again with a save that works
  // does not bring it back.
  await view.read(alice());
  assert.equal(view.warning, null);
  const again = view.controller.act("lock");
  view.next("/account/lock").resolve(locked(alice()));
  await again;
  await view.read(locked(alice()));
  assert.equal(view.warning, null);
});

test("lock save failure: the controller's own warning is shown, also after the page reloads", async () => {
  const text = "当前账户已锁定，但未能保存锁定状态。重启 Cage 后可能需要再锁定一次";
  // A fresh controller, as after a reload, whose first status carries the
  // warning the controller kept.
  const view = harness();
  await view.read(locked(alice({ lock_save_warning: text })));
  assert.equal(view.warning, text);
  // The account being open again hides it, whatever the field says.
  await view.read(alice({ lock_save_warning: text }));
  assert.equal(view.warning, null);
});

test("lock save failure: a status read begun before the lock that returns last neither shows the workspace nor clears the warning", async () => {
  const view = harness();
  await view.read(alice());
  const stale = view.controller.refresh().catch(() => {});
  const run = view.controller.act("lock");
  view.next("/account/lock").reject(saveFailed());
  await settled();
  const old = view.next("/account");
  view.next("/account").resolve(locked(alice()));
  await assert.rejects(run);
  old.resolve(alice());
  await stale;
  assert.equal(view.account.unlocked, false);
  assert.ok(view.warning);
});

test("logout save failure: the lock screen says the exit was not saved", async () => {
  const view = harness();
  await view.read(alice());
  const run = view.controller.act("logout");
  view.next("/account/logout").reject(logoutSaveFailed());
  await settled();
  view.next("/account").resolve(locked(alice()));
  await assert.rejects(run, /未能保存退出状态/);
  for (let i = 0; i < 2; i++) await view.read(locked(alice()));
  assert.equal(view.account.unlocked, false);
  assert.match(view.warning ?? "", /退出/);
  assert.match(view.warning ?? "", /重启/);
});

test("a warning for alice-test is never shown to bob-test, and returns with alice-test", async () => {
  const view = harness();
  await view.read(alice());
  const run = view.controller.act("lock");
  view.next("/account/lock").reject(saveFailed());
  await settled();
  // The account changed while the lock was in flight: the request for
  // alice-test fails last, after the controller already serves bob-test.
  view.next("/account").resolve(locked(bob()));
  await assert.rejects(run);
  assert.equal(view.account.device_binding, BOB);
  assert.equal(view.warning, null);
  assert.ok(!/alice-test/.test(view.screen));
  await view.read(bob());
  assert.equal(view.warning, null);
  await view.read(locked(alice()));
  assert.ok(view.warning);
});

test("a recovery key reply that returns after a failed lock is never shown; the warning stays", async () => {
  const view = harness();
  await view.read(alice());
  const generate = view.controller.act("recovery-generate", { password: "fictional" });
  const run = view.controller.act("lock");
  view.next("/account/lock").reject(saveFailed());
  await settled();
  view.next("/account").resolve(locked(alice()));
  await assert.rejects(run);
  view.next("/account/recovery-generate").resolve({ ...alice(), recovery_key: KEY });
  await assert.rejects(generate);
  await settled();
  while (true) {
    try { view.next("/account").resolve(locked(alice())); } catch { break; }
    await settled();
  }
  assert.equal(view.recovery, null);
  assert.equal(view.account.unlocked, false);
  assert.ok(!view.screen.includes(KEY));
  assert.ok(view.warning);
});

test("lock success, network drop, reconnect: no notice and no old workspace", async () => {
  const view = harness();
  await view.read(alice());
  const stale = view.controller.refresh().catch(() => {});
  const run = view.controller.act("lock");
  view.next("/account/lock").resolve(locked(alice()));
  await run;
  // Offline, then the old read finally answers with the open workspace.
  const offline = view.controller.refresh().catch(() => {});
  view.next("/account").resolve(alice());
  await stale;
  view.next("/account").reject(new Error("offline"));
  await offline;
  assert.equal(view.account.unlocked, false);
  await view.read(locked(alice()));
  assert.equal(view.account.unlocked, false);
  assert.equal(view.warning, null);
});

test("the lock and logout save notices are translated in every catalog", () => {
  const read = (path) => JSON.parse(readFileSync(new URL(path, import.meta.url), "utf8"));
  for (const { id } of read("../../internal/uilocale/languages.json").slice(1)) {
    const catalog = read(`./locales/${id}.json`);
    for (const source of [accountState.lockSaveNotice, accountState.logoutSaveNotice]) {
      assert.ok(source && catalog[source]?.trim(), `${id} is missing "${source}"`);
    }
  }
});

// A controller that tracks lock saves reports lock_save_state on every status
// of an account: "ok", "lock_unsaved" or "logout_unsaved". An older controller
// sends no such field, and then only the account being open again ends the
// notice this UI recorded.
const lockText = "当前账户已锁定，但未能保存锁定状态。重启 Cage 后可能需要再锁定一次";
const logoutText = "当前账户已锁定，但未能保存退出状态。重启后快捷登录可能仍有效，请检查存储后重新登录并退出";
const frCatalog = JSON.parse(readFileSync(new URL("./locales/fr.json", import.meta.url), "utf8"));

test("tracking controller: a fresh locked status reporting the lock as saved ends the notice", async () => {
  const view = harness();
  await view.read(alice({ lock_save_state: "ok" }));
  const run = view.controller.act("lock");
  view.next("/account/lock").reject(saveFailed());
  await settled();
  view.next("/account").resolve(locked(alice({ lock_save_state: "lock_unsaved", lock_save_warning: lockText })));
  await assert.rejects(run);
  assert.ok(view.warning);
  // Another tab locks the account again and that lock is saved.
  await view.read(locked(alice({ lock_save_state: "ok" })));
  assert.equal(view.account.unlocked, false);
  assert.equal(view.warning, null);
  // It does not come back on later reads.
  await view.read(locked(alice({ lock_save_state: "ok" })));
  assert.equal(view.warning, null);
});

test("tracking controller: a rejected lock that never locked shows nothing once a fresh status says the lock is saved", async () => {
  const view = harness();
  await view.read(alice({ lock_save_state: "ok" }));
  const run = view.controller.act("lock");
  view.next("/account/lock").reject(Object.assign(new Error("请求过于频繁"), { status: 429 }));
  await settled();
  // Locked meanwhile from another tab, and saved.
  view.next("/account").resolve(locked(alice({ lock_save_state: "ok" })));
  await assert.rejects(run);
  assert.equal(view.account.unlocked, false);
  assert.equal(view.warning, null);
});

test("tracking controller: a status read begun before the lock that reports ok does not end the notice", async () => {
  const view = harness();
  await view.read(alice({ lock_save_state: "ok" }));
  const stale = view.controller.refresh().catch(() => {});
  const run = view.controller.act("lock");
  view.next("/account/lock").reject(new Error("Failed to fetch"));
  await settled();
  const old = view.next("/account");
  view.next("/account").reject(new Error("offline"));
  await assert.rejects(run);
  old.resolve(locked(alice({ lock_save_state: "ok" })));
  await stale;
  assert.equal(view.account.unlocked, false);
  assert.equal(view.warning, accountState.lockSaveNotice);
});

test("a lock or logout request that may not have reached the controller is reported as not confirmed, never as a save failure", async () => {
  for (const action of ["lock", "logout"]) {
    const view = harness();
    await view.read(alice());
    const run = view.controller.act(action);
    view.next(`/account/${action}`).reject(new Error("Failed to fetch"));
    await settled();
    view.next("/account").reject(new Error("offline"));
    await assert.rejects(run);
    if (action === "logout") await settled();
    while (true) {
      try { view.next("/account").reject(new Error("offline")); } catch { break; }
      await settled();
    }
    // Nothing on the lock screen claims that saving failed.
    assert.doesNotMatch(view.screen, /未能保存/, action);
    // A logout clears the account status until a read succeeds; the lock
    // screen of a lock that was not confirmed says so.
    if (action === "lock") {
      assert.equal(view.warning, accountState.lockSaveNotice);
      assert.match(view.warning, /未能确认/);
    }
    // Once a status can be read again, an older controller that sends no
    // lock_save_state leaves the not-confirmed notice in place.
    await view.read(locked(alice()));
    const expected = action === "logout" ? accountState.logoutSaveNotice : accountState.lockSaveNotice;
    assert.equal(view.warning, expected, action);
    assert.match(view.warning, /未能确认/);
    assert.doesNotMatch(view.screen, /未能保存/, action);
  }
});

test("the controller's save failure is shown by its code as a translated notice", async () => {
  for (const [state, text, notice] of [
    ["lock_unsaved", lockText, accountState.lockSaveNotice],
    ["logout_unsaved", logoutText, accountState.logoutSaveNotice],
  ]) {
    // A reloaded page: no notice recorded here, only the controller's code.
    const view = harness();
    await view.read(locked(alice({ lock_save_state: state, lock_save_warning: text })));
    assert.equal(view.warning, notice, state);
    assert.ok(frCatalog[view.warning] && frCatalog[view.warning] !== view.warning, `${state} is not translated`);
  }
});
