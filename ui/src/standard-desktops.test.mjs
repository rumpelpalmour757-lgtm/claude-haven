import test from "node:test";
import assert from "node:assert/strict";
import { canEnableStandard, desktopPreferences, desktopPreferencePath, sameDesktopTarget, prepareAccountDesktop, desktopChooserTargets } from "./standard-desktops.mjs";
import { defaultTerminalAccount, reconcileTerminalAccount } from "./terminal-menu-state.mjs";

test("standard desktops require a verified empty local launcher", () => {
  const eligible = { available: true, launcher: true, accounts: [] };
  assert.equal(canEnableStandard(eligible), true);
  for (const except of [
    { available: false }, { launcher: false }, { conflict: true }, { isolated: true },
    { standard: true }, { accounts: null }, { accounts: [{}] },
  ]) assert.equal(canEnableStandard({ ...eligible, ...except }), false);
});

test("desktop settings never use an implicit default or another desktop's URL", () => {
  const a = "a".repeat(24), b = "b".repeat(24);
  assert.equal(desktopPreferencePath(a), "/desktop-instances/" + a + "/preferences");
  assert.notEqual(desktopPreferencePath(a), desktopPreferencePath(b));
  for (const id of [undefined, "", "default", "pending", b + "/../" + a, a.slice(1), [a]]) {
    assert.equal(desktopPreferencePath(id), "");
  }
});

test("preferences allow full and partial overrides and reject unknown values", () => {
  const a = { language: "zh-TW", timezone: "Asia/Macau", scale: "1.5" };
  const b = { language: "en-US", timezone: "UTC", scale: "1" };
  assert.deepEqual(desktopPreferences(a), a);
  assert.deepEqual(desktopPreferences(b), b);
  assert.deepEqual(desktopPreferences({ timezone: "Asia/Tokyo" }), { language: "", timezone: "Asia/Tokyo", scale: "" });
  assert.deepEqual(desktopPreferences({}), { language: "", timezone: "", scale: "" });
  for (const invalid of [null, [], { scale: 1 }, { scale: "0" }, { language: "constructor" },
    { language: "en" }, { timezone: "Asia/BadZone" }]) assert.equal(desktopPreferences(invalid), null);
});

test("standard mode requires explicit Code account selection even after refresh", () => {
  const accounts = ["a", "b"].map(id => ({ id, status: "ready", enabled: true }));
  assert.equal(defaultTerminalAccount(accounts, true), "login");
  const restore = (account, manual) => reconcileTerminalAccount({ account, accounts, manual, manualOnly: true });
  assert.equal(restore("auto", true), "login");
  assert.equal(restore("b", false), "login");
  assert.equal(restore("b", true), "b");
  assert.equal(restore("removed", true), "login");
});

test("retrying a paste requires the same active desktop, generation and account", () => {
  const source = { id: "a".repeat(24), account_id: "1".repeat(24), generation: 8 };
  assert.equal(sameDesktopTarget(source, { ...source, label: "renamed" }), true);
  for (const other of [null, { id: "default" }, { ...source, id: "b".repeat(24) },
    { ...source, account_id: "2".repeat(24) }, { ...source, generation: 9 }]) {
    assert.equal(sameDesktopTarget(source, other), false);
  }
  assert.equal(sameDesktopTarget(null, source), false);
});

test("only the active standard pane answers choosers and no pane answers during a switch", () => {
  const panes = [{ id: "a" }, { id: "b" }];
  const view = { desktopOpen: true, standard: true, activeDesktopID: "b", accountDesktops: { panes } };
  assert.deepEqual(desktopChooserTargets(view), ["b"]);
  assert.deepEqual(desktopChooserTargets({ ...view, standard: false }), ["a", "b"]);
  assert.equal(desktopChooserTargets({ ...view, settingsOpen: true }), null);
  const switching = { ...view, activeDesktopID: "default", accountDesktops: { panes: [], pending: "create" } };
  assert.equal(desktopChooserTargets(switching), null);
  assert.deepEqual(desktopChooserTargets({ ...switching, pluginDesktopOpen: true,
    pluginKey: "editor", pluginInstance: { key: "editor", id: "p" } }), ["p"]);
});

const installing = { id: "job1", kind: "claude-desktop-install", running: true };
const finished = { ...installing, running: false };

function desktopSetup(...responses) {
  const calls = [];
  const options = {
    standard: true, action: "start", create: true, account: { id: "" },
    checkConnection() {}, wait: async () => {}, confirmInstall: async () => true,
    request: async (...args) => { calls.push(args); return responses.shift(); },
  };
  return { calls, options };
}

test("a new profile is reserved only after the confirmed installation finishes and verifies", async () => {
  const profile = { id: "numbered" };
  const { calls, options } = desktopSetup({ installed: false }, installing, finished, { installed: true }, profile);
  options.confirmInstall = async () => { calls.push(["confirm"]); return true; };
  assert.equal(await prepareAccountDesktop(options), profile);
  assert.deepEqual(calls, [
    ["/claude-desktop"], ["confirm"], ["/claude-desktop/install", {}],
    ["/agent/jobs/job1"], ["/claude-desktop"], ["/desktop-instances", { account_id: "" }],
  ]);
});

test("installed Desktop starts existing profiles without recreating or prompting", async () => {
  const { calls, options } = desktopSetup({ installed: true });
  const account = { id: "numbered" };
  const result = await prepareAccountDesktop({ ...options, account, create: false, confirmInstall: assert.fail });
  assert.equal(result, account);
  assert.deepEqual(calls, [["/claude-desktop"]]);
});

test("declining an install or a failed, canceled or replaced job leaves no profile", async () => {
  const cancel = desktopSetup({ installed: false });
  assert.equal(await prepareAccountDesktop({ ...cancel.options, confirmInstall: async () => false }), null);
  assert.deepEqual(cancel.calls, [["/claude-desktop"]]);
  for (const responses of [
    [null], [{ installed: false }, { ...finished, error: "failed" }],
    [{ installed: false }, installing, { ...finished, canceled: true }],
    [{ installed: false }, installing, { ...finished, id: "job2" }],
    [{ installed: false }, installing, finished, { installed: false }],
  ]) {
    const { calls, options } = desktopSetup(...responses);
    await assert.rejects(prepareAccountDesktop(options));
    assert.ok(!calls.some(([path]) => path === "/desktop-instances"));
  }
});

test("switching connection aborts installation or polling before the next request", async () => {
  for (const switchAt of ["confirmInstall", "wait"]) {
    const { calls, options } = desktopSetup({ installed: false }, installing, finished, { installed: true });
    let changed = false;
    options[switchAt] = async () => { changed = true; return true; };
    options.checkConnection = () => { if (changed) throw new Error("changed"); };
    await assert.rejects(prepareAccountDesktop(options), /changed/);
    assert.equal(calls.length, switchAt === "wait" ? 2 : 1);
  }
});

test("browser, default, stop, focus and independent mode bypass the installer", async () => {
  for (const except of [
    { action: "browser" }, { action: "stop" }, { action: "focus" },
    { account: { id: "default" } }, { standard: false },
    { create: true, account: { id: "user", desktop_instance_id: "default" } },
    { create: true, account: { id: "user" }, instances: [{ id: "default", account_id: "user" }] },
  ]) {
    const { calls, options } = desktopSetup({ id: "default" });
    await prepareAccountDesktop({ ...options, create: false, ...except });
    assert.deepEqual(calls, except.create ? [["/desktop-instances", { account_id: "user" }]] : []);
  }
});
