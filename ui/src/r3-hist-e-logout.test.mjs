// Round-3 historical reproduction, group E: 0.2.5 audit issue 1, interface
// half. After "stop environment and sign out" the interface must not show
// the workspace or a plain signed-out screen while the account is still
// unlocked or the environment did not stop; it says what happened instead.
// The mock API answers every call; accounts are fictitious.
import assert from "node:assert/strict";
import test from "node:test";
import { createAccountController } from "./account-lock.mjs";

const lockedNotice = "账户已锁定，但环境未停止。请检查存储和后台任务。";
const logoutFailedNotice = "退出未完成，请核对账户和后台任务状态。";

const deferred = () => {
  let resolve, reject;
  const promise = new Promise((ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
};
const settled = () => new Promise((resolve) => setTimeout(resolve, 0));

const provider = () => {
  const calls = [];
  const views = [];
  const notices = [];
  let account = { unlocked: true };
  const setAccount = (next) => {
    account = typeof next === "function" ? next(account) : next;
    views.push(account?.unlocked ? "workspace" : account ? "lock-screen" : "signed-out");
  };
  const api = (path) => {
    const call = { path, ...deferred() };
    calls.push(call);
    return call.promise;
  };
  const ignore = () => {};
  const controller = createAccountController({
    api, setAccount, setError: ignore, setRecovery: ignore, setDeviceCheck: ignore,
    setDeviceNotice: ignore, setLogoutNotice: (n) => notices.push(n), setMissedRecovery: ignore,
  });
  const next = async (path) => {
    for (let i = 0; i < 50; i++) {
      const index = calls.findIndex((call) => call.path === path);
      if (index !== -1) return calls.splice(index, 1)[0];
      await settled();
    }
    assert.fail(`no pending ${path}`);
  };
  return { act: controller.act, next, views, notices, get account() { return account; } };
};

const report = (name, view) => console.log(`${name}: views=${JSON.stringify(view.views)} notices=${JSON.stringify(view.notices)} final=${view.account?.unlocked ? "workspace" : view.account ? "lock-screen" : "signed-out"}`);

// The audit's own regression case: the logout reply arrives, but the account
// still reads as unlocked (the stop failed and nothing locked it).
test("logout then still unlocked: says sign-out did not finish, not the workspace", async () => {
  const view = provider();
  const run = view.act("logout");
  (await view.next("/account/logout")).resolve({ kind: "stop", running: true });
  (await view.next("/account")).resolve({ unlocked: true });
  await run.catch(() => {});
  await settled();
  report("still-unlocked", view);
  assert.equal(view.notices.at(-1), logoutFailedNotice);
  assert.notEqual(view.views.at(-1), "workspace");
});

// The controller locked but reports that the environment was not stopped.
test("logout reply with an error: locked notice, workspace covered", async () => {
  const view = provider();
  const run = view.act("logout");
  (await view.next("/account/logout")).resolve({ kind: "stop", error: "账户已锁定，环境存储待恢复，未执行停机。" });
  (await view.next("/account")).resolve({ unlocked: false, require_authentication: true });
  await run;
  await settled();
  report("reply-error", view);
  assert.equal(view.notices.at(-1), lockedNotice);
  assert.ok(!view.views.includes("workspace"));
});

// The logout request itself failed.
test("logout request fails: says sign-out did not finish", async () => {
  const view = provider();
  const run = view.act("logout");
  (await view.next("/account/logout")).reject(Object.assign(new Error("fixture failure"), { status: 500 }));
  (await view.next("/account")).resolve({ unlocked: false, require_authentication: true });
  await run.catch(() => {});
  await settled();
  report("request-failed", view);
  assert.equal(view.notices.at(-1), logoutFailedNotice);
  assert.ok(!view.views.includes("workspace"));
});
