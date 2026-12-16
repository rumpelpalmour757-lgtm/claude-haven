// Independent R3 checks for draft PR #13 (test branch only, not for merging).
// They tell apart two ways a lock or logout can fail, which need different
// words on the lock screen:
//
//   confirmed: the controller answered, and its reply says the process is
//     locked but the state was not saved (exact 400 texts of the 5e531de
//     handlers, tests/r3-pr9-pr13/fixtures). After a restart the old trusted
//     login can open the workspace again, so the user has to check again
//     after restarting.
//   unknown: the request never got an answer (connection lost). Nothing says
//     a save failed, so the screen must not tell the user that it did.
//
// Same approach as r3-lock-save-failure.test.mjs: the real controller
// (account-lock.mjs), a controlled API, and a model of what AccountGate
// renders. This file also models AccountProvider's effect that clears the
// lock-screen notice once the account is open (account.jsx, useEffect on
// account?.unlocked). All accounts are fictitious.
import assert from "node:assert/strict";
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
const view = (binding, unlocked) => ({
  exists: true,
  unlocked,
  device_binding: binding,
  username: unlocked ? (binding === A ? "测试账户甲" : "测试账户乙") : "",
  require_authentication: !unlocked,
  trusted_login: true,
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

// Text checks. "Not saved" accepts every wording seen so far (未能保存,
// 未保存, 没有保存, 保存失败); "restart" is the instruction to check again
// after restarting; "unconfirmed" says the outcome is not known.
const notSaved = (text) => /未能保存|未保存|没有保存|保存失败/.test(text);
const restart = (text) => /重启|重新启动/.test(text);
const unconfirmed = (text) => /未确认|没有得到确认|无法确认|不确定|未知|没有收到/.test(text);
const confirmedWarning = (texts) => texts.some((t) => notSaved(t) && restart(t));

function provider(initial = view(A, true)) {
  const calls = [];
  const ui = { account: initial, error: "", logoutNotice: "", recovery: null, missed: null, deviceNotice: "", deviceCheck: undefined };
  const set = (key) => (next) => {
    ui[key] = typeof next === "function" ? next(ui[key]) : next;
    // AccountProvider: useEffect(() => { if (account?.unlocked) setLogoutNotice("") }, [account?.unlocked])
    if (key === "account" && ui.account?.unlocked) ui.logoutNotice = "";
  };
  const api = (path, body) => {
    const call = { path, body, ...deferred() };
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
  const screen = () => {
    const recovery = visibleRecovery(controller.state, ui.recovery, ui.account);
    if (recovery) return { kind: "recovery", texts: [] };
    // AccountMenu shows deviceNotice in the workspace status line.
    if (ui.account?.unlocked) return { kind: "workspace", texts: ui.deviceNotice ? [ui.deviceNotice] : [], binding: ui.account.device_binding };
    const texts = [];
    if (ui.logoutNotice) texts.push(ui.logoutNotice);
    const missed = visibleMissedRecovery(ui.missed, ui.account);
    if (missed) texts.push(missed.action === "recovery-reset" ? staleResetNotice : staleRecoveryNotice);
    if (ui.error && (!ui.account || !ui.account.trusted_local)) texts.push(ui.error);
    return { kind: "lock", texts, binding: ui.account?.device_binding };
  };
  const take = (path) => {
    const index = calls.findIndex((call) => call.path === path);
    assert.notEqual(index, -1, `no pending ${path}; pending: ${calls.map((c) => c.path).join(", ")}`);
    return calls.splice(index, 1)[0];
  };
  const pending = (path) => calls.some((c) => c.path === path);
  // Answers every status read still waiting (lockAccount reconciles, logout
  // reads once more) with the given view, or with an error.
  const answerReads = async (answer) => {
    for (let i = 0; i < 6 && pending("/account"); i++) {
      const call = take("/account");
      if (answer instanceof Error) call.reject(answer); else call.resolve(answer);
      await flush();
    }
  };
  const menu = (action) => {
    const outcome = { error: null };
    outcome.promise = controller.act(action).catch((error) => { outcome.error = error; });
    return outcome;
  };
  const poll = async (answer, times = 1) => {
    for (let i = 0; i < times; i++) {
      controller.refresh().catch(() => {});
      await flush();
      await answerReads(answer);
    }
  };
  return { controller, ui, screen, take, pending, answerReads, menu, poll };
}

// Runs one failed lock or logout and returns the screen once the check reads
// are answered.
async function failed({ action, error, after }) {
  const p = provider();
  const run = p.menu(action);
  await flush();
  assert.equal(p.screen().kind, "lock", "covered while the request is in flight");
  p.take(`/account/${action}`).reject(error);
  await flush();
  await p.answerReads(after);
  await run.promise;
  await flush();
  return p;
}

// --- Lock ------------------------------------------------------------------

test("R3-K1 lock, save failure confirmed by the controller, status locked: lock screen says not saved and to check again after restart", async () => {
  const p = await failed({ action: "lock", error: httpError(400, LOCK_SAVE_FAILED), after: view(A, false) });
  const s = p.screen();
  assert.equal(s.kind, "lock");
  assert.ok(s.texts.some(notSaved), `no not-saved text; texts: ${JSON.stringify(s.texts)}`);
  assert.ok(confirmedWarning(s.texts), `no restart instruction with the not-saved text; texts: ${JSON.stringify(s.texts)}`);
});

test("R3-K2 lock, save failure confirmed, then 5 normal polls (still locked): the warning stays", async () => {
  const p = await failed({ action: "lock", error: httpError(400, LOCK_SAVE_FAILED), after: view(A, false) });
  const before = p.screen().texts.slice();
  await p.poll(view(A, false), 5);
  assert.deepEqual(p.screen().texts, before, "polling changed the lock screen notices");
  assert.ok(before.length > 0, "no notice at all after a confirmed save failure");
});

test("R3-K3 lock, save failure confirmed, then the status read itself fails (offline): the confirmed warning still shows", async () => {
  const p = await failed({ action: "lock", error: httpError(400, LOCK_SAVE_FAILED), after: offline() });
  const s = p.screen();
  assert.equal(s.kind, "lock");
  assert.ok(confirmedWarning(s.texts), `the controller said the save failed, but the screen does not; texts: ${JSON.stringify(s.texts)}`);
});

test("R3-K4 lock, connection lost before any reply, status after reconnect says locked: the screen says the outcome is unconfirmed", async () => {
  const p = await failed({ action: "lock", error: offline(), after: view(A, false) });
  const s = p.screen();
  assert.equal(s.kind, "lock");
  assert.ok(s.texts.some(unconfirmed), `no unconfirmed text; texts: ${JSON.stringify(s.texts)}`);
});

test("R3-K5 lock: the confirmed save failure and the lost connection do not show the same notice", async () => {
  const confirmed = (await failed({ action: "lock", error: httpError(400, LOCK_SAVE_FAILED), after: view(A, false) })).screen().texts;
  const unknown = (await failed({ action: "lock", error: offline(), after: view(A, false) })).screen().texts;
  assert.notDeepEqual(confirmed, unknown, `both cases show ${JSON.stringify(confirmed)}`);
});

test("R3-K6 lock, connection lost, status after reconnect says still open: workspace back with 'not locked' and no save-failure claim", async () => {
  const p = await failed({ action: "lock", error: offline(), after: view(A, true) });
  const s = p.screen();
  assert.equal(s.kind, "workspace");
  assert.ok(s.texts.some((t) => /没有完成|未完成|仍未锁定/.test(t)), `no 'lock not done' text; texts: ${JSON.stringify(s.texts)}`);
  assert.ok(!s.texts.some(notSaved), `claims a save failure though nothing was saved or confirmed; texts: ${JSON.stringify(s.texts)}`);
});

test("R3-K7 a lock warning for account A is not shown once the status names account B", async () => {
  const p = await failed({ action: "lock", error: httpError(400, LOCK_SAVE_FAILED), after: view(A, false) });
  assert.ok(p.screen().texts.length > 0, "precondition: A's lock screen shows a notice");
  await p.poll(view(B, false));
  const s = p.screen();
  assert.equal(s.binding, B);
  assert.deepEqual(s.texts, [], `account B's lock screen shows: ${JSON.stringify(s.texts)}`);
});

test("R3-K8 lock warning ends once superseded: A unlocks, then locks again and that save succeeds: no warning", async () => {
  const p = await failed({ action: "lock", error: httpError(400, LOCK_SAVE_FAILED), after: view(A, false) });
  await p.poll(view(A, true));
  assert.equal(p.screen().kind, "workspace");
  const run = p.menu("lock");
  await flush();
  p.take("/account/lock").resolve(view(A, false));
  await flush();
  await p.answerReads(view(A, false));
  await run.promise;
  const s = p.screen();
  assert.equal(s.kind, "lock");
  assert.deepEqual(s.texts, [], `old warning still shown after a saved lock: ${JSON.stringify(s.texts)}`);
});

// --- Logout ----------------------------------------------------------------

test("R3-K9 logout, save failure confirmed, status locked: lock screen says not saved and to check again after restart", async () => {
  const p = await failed({ action: "logout", error: httpError(400, LOGOUT_SAVE_FAILED), after: view(A, false) });
  const s = p.screen();
  assert.equal(s.kind, "lock");
  assert.ok(confirmedWarning(s.texts), `no not-saved and restart text; texts: ${JSON.stringify(s.texts)}`);
});

test("R3-K10 logout: the confirmed save failure and the lost connection do not show the same notice", async () => {
  const confirmed = (await failed({ action: "logout", error: httpError(400, LOGOUT_SAVE_FAILED), after: view(A, false) })).screen().texts;
  const unknown = (await failed({ action: "logout", error: offline(), after: view(A, false) })).screen().texts;
  assert.notDeepEqual(confirmed, unknown, `both cases show ${JSON.stringify(confirmed)}`);
});

test("R3-K11 logout, connection lost, status after reconnect says locked: no save-failure claim", async () => {
  const p = await failed({ action: "logout", error: offline(), after: view(A, false) });
  const s = p.screen();
  assert.equal(s.kind, "lock");
  assert.ok(!s.texts.some((t) => /未能保存|保存失败/.test(t)), `states a save failure that nothing confirmed; texts: ${JSON.stringify(s.texts)}`);
});

test("R3-K12 a failed logout notice for account A is not shown once the status names account B", async () => {
  const p = await failed({ action: "logout", error: httpError(400, LOGOUT_SAVE_FAILED), after: view(A, false) });
  assert.ok(p.screen().texts.length > 0, "precondition: A's lock screen shows a notice");
  await p.poll(view(B, false));
  const s = p.screen();
  assert.equal(s.binding, B);
  assert.deepEqual(s.texts, [], `account B's lock screen shows: ${JSON.stringify(s.texts)}`);
});
