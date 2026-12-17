import assert from "node:assert/strict";
import test from "node:test";
import * as accountState from "file://<wsl-home>/r3/ag19head/ui/src/account-lock.mjs";

const deferred = () => {
  let resolve, reject;
  const promise = new Promise((ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
};
const httpError = (status, message) => Object.assign(new Error(message), { status });

// Fictional account only. No network, filesystem product writes, or real credentials.
const fictionalOpenAccount = () => ({
  exists: true,
  unlocked: true,
  device_binding: "fictional-binding-a",
  username: "fictional-user",
  avatar: "fictional-avatar",
  recovery_ready: true,
  trusted_login: true,
  devices: { automatic: "fictional-device" },
  require_authentication: false,
  background_running: false,
});

const makeView = () => {
  const calls = [];
  let account = fictionalOpenAccount();
  const update = (current, next) => (typeof next === "function" ? next(current) : next);
  const controller = accountState.createAccountController({
    api: (path) => {
      const call = { path, ...deferred() };
      calls.push(call);
      return call.promise;
    },
    setAccount: (next) => { account = update(account, next); },
    setError: () => {},
    setRecovery: () => {},
    setMissedRecovery: () => {},
    setDeviceCheck: () => {},
    setDeviceNotice: () => {},
    setLogoutNotice: () => {},
  });
  return {
    controller,
    next: (path) => {
      const index = calls.findIndex((call) => call.path === path);
      assert.notEqual(index, -1, `no pending ${path}`);
      return calls.splice(index, 1)[0];
    },
    get account() { return account; },
  };
};

test("PR19 stacked behavior: 423 from an unlocked account keeps a locked view; repeats preserve form scope; 401 clears session", async () => {
  const view = makeView();

  const first = view.controller.refresh();
  view.next("/account").reject(httpError(423, "fictional locked status"));
  await assert.rejects(first, /fictional locked status/);
  assert.equal(view.account.unlocked, false);
  assert.equal(view.account.username, "");
  assert.equal(view.account.require_authentication, true);
  assert.equal(view.account.device_binding, "fictional-binding-a");
  const lockedScope = accountState.accountFormScope(view.controller.state, view.account);
  assert.ok(lockedScope, "locked account must have a form scope");

  const repeated = view.controller.refresh();
  view.next("/account").reject(httpError(423, "fictional repeated locked status"));
  await assert.rejects(repeated, /fictional repeated locked status/);
  assert.equal(view.account.unlocked, false);
  assert.equal(accountState.accountFormScope(view.controller.state, view.account), lockedScope);

  const expired = view.controller.refresh();
  view.next("/account").reject(httpError(401, "fictional expired session"));
  await assert.rejects(expired, /fictional expired session/);
  assert.equal(view.account, null);
  assert.equal(accountState.accountFormScope(view.controller.state, view.account), null);
});
