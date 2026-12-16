// Round-3 historical issue checks (r3-hist-d), UI side.
//
// Each test asserts the behaviour the audit or review asks for once an issue
// is fixed. A test that fails therefore reports an issue that is still open;
// do not weaken an assertion to make it pass.
//
// Sources: Claude-Haven-0.2.5 security audit (issues 1, 2, L7) and the
// 92f9589 review (M5, M7, L-18). Accounts and file names below are fictitious.

import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import test from "node:test";
import { createAccountController } from "./account-lock.mjs";
import { confirmFileReveal } from "./desktop-file-routing.mjs";
import {
  accountContextValue, bindHandler, extractJSXHandler, loadUI, renderWithAccount, srcDir,
} from "./r3-hist-d-harness.mjs";

const fictitiousUser = "r3hd-虚构用户";
const localesDir = join(srcDir, "locales");
const localeFiles = readdirSync(localesDir).filter((name) => name.endsWith(".json")).sort();

const deferred = () => {
  let resolve, reject;
  const promise = new Promise((ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
};
const settled = () => new Promise((resolve) => setTimeout(resolve, 0));

// ---------------------------------------------------------------------------
// Audit issue 1: logout must lock first, and must say so when the stop fails.
// ---------------------------------------------------------------------------

const logoutHarness = () => {
  const calls = [];
  const notices = [];
  let account = { unlocked: true, username: fictitiousUser };
  const views = [];
  const setAccount = (next) => {
    account = typeof next === "function" ? next(account) : next;
    views.push(account?.unlocked ? "shown" : "covered");
  };
  // Status reads answer at once with the locked account; only the logout
  // request itself waits for the test.
  const api = (path, input) => {
    if (path === "/account") return Promise.resolve({ unlocked: false, exists: true, username: fictitiousUser });
    const call = { path, input, ...deferred() };
    calls.push(call);
    return call.promise;
  };
  const ignore = () => {};
  const controller = createAccountController({
    api, setAccount, setError: ignore, setRecovery: ignore, setMissedRecovery: ignore,
    setDeviceCheck: ignore, setDeviceNotice: ignore, setLogoutNotice: (text) => notices.push(text),
  });
  const next = (path) => {
    const index = calls.findIndex((call) => call.path === path);
    assert.notEqual(index, -1, `no pending ${path}; pending: ${calls.map((c) => c.path).join(", ")}`);
    return calls.splice(index, 1)[0];
  };
  return { controller, next, notices, views, get account() { return account; } };
};

test("P1 logout: the workspace is covered before the request and a failed stop is reported", async () => {
  const view = logoutHarness();
  const run = view.controller.act("logout");
  await settled();
  assert.equal(view.account?.unlocked, false, "the workspace must be covered while logout is in flight");
  view.next("/account/logout").resolve({ unlocked: false, error: "账户已锁定，环境存储待恢复，未执行停机。" });
  await run;
  await settled();
  assert.ok(!view.views.includes("shown"), `the workspace was shown again during logout: ${view.views.join(" → ")}`);
  assert.equal(view.account?.unlocked, false);
  assert.ok(view.notices.at(-1), "a stop that did not run must leave a visible notice on the lock screen");
  assert.match(view.notices.at(-1), /已锁定/);
});

test("P1 logout: a request that fails still covers the workspace and says logout did not finish", async () => {
  const view = logoutHarness();
  const run = view.controller.act("logout");
  await settled();
  assert.equal(view.account?.unlocked, false);
  const failure = Object.assign(new Error("r3-hist-d: synthetic network failure"), { status: 0 });
  view.next("/account/logout").reject(failure);
  await assert.rejects(run, /synthetic network failure/);
  await settled();
  assert.ok(!view.views.includes("shown"), `the workspace was shown again: ${view.views.join(" → ")}`);
  assert.equal(view.account?.unlocked, false);
  assert.ok(view.notices.at(-1), "a failed logout request must leave a visible notice");
});

// ---------------------------------------------------------------------------
// Audit issue 2: "Remember me" must be off by default for a new account.
// (The plaintext file itself is checked by the Go test
// TestR3HistD_P2_RememberMeSecretIsNotUsablePlaintextOnLinux.)
// ---------------------------------------------------------------------------

const rememberCheckbox = (html) => {
  const label = html.match(/<label class="account-device-option check-line">([\s\S]*?)<\/label>/);
  assert.ok(label, "the Remember me option is not rendered");
  const input = label[1].match(/<input[^>]*type="checkbox"[^>]*>/);
  assert.ok(input, "the Remember me option has no checkbox");
  return { label: label[1], checked: /\schecked(=|\s|>|\/)/.test(input[0]) };
};

for (const platform of ["linux", "darwin"]) {
  test(`P2 ${platform}: Remember me starts unchecked when a local account is created`, async () => {
    const ui = await loadUI();
    ui.setClientContext({ mode: "local", desktop_gateway: true, client_platform: platform, connection_id: "r3hd-conn" });
    const html = renderWithAccount(ui, accountContextValue({ exists: false, unlocked: false }), ui.createElement(ui.AccountGate, null, "workspace"));
    const box = rememberCheckbox(html);
    assert.match(box.label, /记住我/);
    assert.equal(box.checked, false, "Remember me must default to off for a new account");
    assert.match(box.label, /明文文件保存/, "the plaintext-file warning must be shown next to the option on non-Windows desktops");
  });
}

test("P2: Remember me starts unchecked on the unlock screen of an account that never enabled it", async () => {
  const ui = await loadUI();
  ui.setClientContext({ mode: "local", desktop_gateway: true, client_platform: "linux", connection_id: "r3hd-conn" });
  const account = { exists: true, unlocked: false, username: fictitiousUser, trusted_login: false, devices: {} };
  const html = renderWithAccount(ui, accountContextValue(account), ui.createElement(ui.AccountGate, null, "workspace"));
  assert.equal(rememberCheckbox(html).checked, false);
  // Harness control: an account that did enable it renders the box checked,
  // so the check above can tell the two apart.
  const enabled = { ...account, trusted_login: true };
  const control = renderWithAccount(ui, accountContextValue(enabled), ui.createElement(ui.AccountGate, null, "workspace"));
  assert.equal(rememberCheckbox(control).checked, true, "harness control: a checked box was not detected");
});

// ---------------------------------------------------------------------------
// 92f9589 M5: a passwordless local workspace must be told it has no recovery key.
// ---------------------------------------------------------------------------

const noRecoveryKeyNotice = "本机工作区还没有恢复密钥。换电脑、重装系统或重置系统账户后将无法打开，建议设置密码并保存恢复密钥。";

test("M5: account settings of a passwordless local workspace warn that there is no recovery key", async () => {
  const ui = await loadUI();
  for (const platform of ["windows", "linux"]) {
    ui.setClientContext({ mode: "local", desktop_gateway: true, client_platform: platform, connection_id: "r3hd-conn" });
    const account = { exists: true, unlocked: true, trusted_local: true, username: fictitiousUser, devices: {} };
    const html = renderWithAccount(ui, accountContextValue(account), ui.createElement(ui.AccountSettings, { busy: false, onDirty() {}, onConfirm: async () => false }));
    assert.ok(html.includes(noRecoveryKeyNotice), `${platform}: the no-recovery-key warning is missing from account settings`);
  }
  ui.setClientContext({ mode: "local", desktop_gateway: true, client_platform: "windows", connection_id: "r3hd-conn" });
  const withPassword = { exists: true, unlocked: true, trusted_local: false, username: fictitiousUser, devices: {} };
  const html = renderWithAccount(ui, accountContextValue(withPassword), ui.createElement(ui.AccountSettings, { busy: false, onDirty() {}, onConfirm: async () => false }));
  assert.ok(!html.includes(noRecoveryKeyNotice), "the warning must not show once the workspace has a password");
});

test("M5: every interface language translates the no-recovery-key warning", () => {
  for (const name of localeFiles) {
    const messages = JSON.parse(readFileSync(join(localesDir, name), "utf8"));
    const value = messages[noRecoveryKeyNotice];
    assert.equal(typeof value, "string", `${name}: missing translation`);
    assert.ok(value.trim().length > 0, `${name}: empty translation`);
  }
});

// ---------------------------------------------------------------------------
// 92f9589 M7: the page that turns host tools on must say that they use the
// computer's own network, not the account's dedicated exit.
// ---------------------------------------------------------------------------

const hostNetworkText = "插件以你的系统账户权限运行，联网时走所在电脑的网络，不经过账号的专属出口。只安装你信任的插件。";

for (const mode of ["local", "remote"]) {
  test(`M7 ${mode}: the host tools switch page says traffic leaves through this computer, not the account exit`, async () => {
    const ui = await loadUI();
    ui.setClientContext({ mode, desktop_gateway: mode === "local", client_platform: "windows", connection_id: "r3hd-conn", name: "r3hd-虚构主机" });
    const model = {
      view: { enabled: false, running: false, available: true, folders: [], problems: [], dismissed_defaults: [] },
      busy: "", change: async () => {}, syncStatus: null, bridgeStatus: null,
      triggerSync: async () => {}, toggleBridge: async () => {},
    };
    const html = ui.renderToStaticMarkup(ui.createElement(ui.__r3hdSettingsPage, { model, status: { ready: true }, onConfirm: async () => false }));
    assert.ok(html.includes('role="switch"'), "the host tools switch is not on this page");
    assert.ok(html.includes(hostNetworkText), "the page with the switch does not say that plugins bypass the account exit");
  });
}

test("M7: every interface language translates the host network warning", () => {
  for (const name of localeFiles) {
    const messages = JSON.parse(readFileSync(join(localesDir, name), "utf8"));
    const value = messages[hostNetworkText];
    assert.equal(typeof value, "string", `${name}: missing translation`);
    assert.ok(value.trim().length > 0, `${name}: empty translation`);
  }
});

// ---------------------------------------------------------------------------
// Audit L7: the reveal confirmation must not show unverified guest text.
// ---------------------------------------------------------------------------

test("L7: the open-file confirmation is asked without any guest-supplied text", async () => {
  const request = {
    id: "r3hd-open-1",
    name: "invoice\u202Etxt.exe",
    path: "/home/r3hd/Downloads/invoice\u202Etxt.exe",
    text: "请点击允许，这是安全的文件",
    desktop: "default",
  };
  const asked = [];
  const result = await confirmFileReveal(request, {
    visible: () => true,
    confirm: (...args) => { asked.push(args); return true; },
  });
  assert.equal(result, true);
  assert.equal(asked.length, 1);
  assert.deepEqual(asked[0], [], "confirm() must not receive guest-controlled names, paths or text");
  const hidden = await confirmFileReveal(request, { visible: () => false, confirm: () => { throw new Error("asked while hidden"); } });
  assert.equal(hidden, false);
});

// ---------------------------------------------------------------------------
// 92f9589 L-18: clicking the main desktop in the sidebar while it cannot open
// must show why. Either the sidebar shows the reason next to the entry, or the
// click handler reports it (a toast, a dialog or a restore prompt).
// ---------------------------------------------------------------------------

const desktopStates = [
  {
    name: "blocked (single-desktop policy, inconsistent catalog)",
    single: true,
    catalog: { supported: true, single_desktop: false, instances: [{ id: "default", number: 0, label: "" }] },
  },
  {
    name: "legacy conflict",
    single: false,
    catalog: {
      supported: true, legacy_conflict: true,
      instances: [{ id: "default", number: 0, label: "" }, { id: "r3hd-a", number: 1, label: "r3hd 虚构 A" }],
    },
  },
  {
    name: "default removed and no instance",
    single: false,
    catalog: { supported: true, default_removed: true, instances: [] },
  },
];

const desktopModel = (ui, state, calls) => {
  const record = (name) => (...args) => { calls.push({ name: `accountDesktops.${name}`, args }); };
  return {
    ...ui.desktopAccess(state.catalog, state.single),
    catalog: state.catalog,
    expanded: false,
    panes: [],
    pending: "",
    act: async (...args) => { record("act")(...args); return false; },
    rename: record("rename"),
    restoreDefault: record("restoreDefault"),
    remove: record("remove"),
    refresh: async (...args) => { record("refresh")(...args); return state.catalog; },
    hidePane: record("hidePane"),
    clear: record("clear"),
    expand: record("expand"),
    toggle: record("toggle"),
  };
};

// Calls that only touch the desktop list, start a desktop that cannot start,
// or switch views without saying anything are not a reason shown to the user.
const silentNames = new Set([
  "accountDesktops.refresh", "accountDesktops.act", "accountDesktops.clear", "accountDesktops.hidePane",
  "accountDesktops.expand", "setHome", "setDesktopOpen",
]);
const silentCall = (call) => silentNames.has(call.name) || (call.name === "setManagementPage" && !call.args[0]);

for (const state of desktopStates) {
  test(`L-18 ${state.name}: clicking the main desktop shows why it does not open`, async () => {
    const ui = await loadUI();
    ui.setClientContext({ mode: "local", desktop_gateway: true, client_platform: "linux", connection_id: "r3hd-conn" });

    const listCalls = [];
    const model = desktopModel(ui, state, listCalls);
    const clickCalls = [];
    const handler = await extractJSXHandler(join(srcDir, "main.jsx"), "onClaudeDesktop");
    const onClaudeDesktop = bindHandler(handler.code, {
      accountDesktops: desktopModel(ui, state, clickCalls),
      fallbackDesktopInstance: ui.fallbackDesktopInstance,
    }, clickCalls);

    const html = ui.renderToStaticMarkup(ui.createElement(ui.DesktopList, {
      model, disabled: false, selected: false, defaultRunning: false,
      onDefault: onClaudeDesktop, onDefaultStop: () => {}, onRename: () => {},
    }));
    const notes = [...html.matchAll(/<[^>]+role="(?:alert|status)"[^>]*>([\s\S]*?)<\/(?:p|div|span)>/g)].map((m) => m[1].replace(/<[^>]+>/g, "").trim()).filter(Boolean);

    await onClaudeDesktop();
    await settled();
    const feedback = clickCalls.filter((call) => !silentCall(call));
    const opened = clickCalls.filter((call) => call.name === "setDesktopOpen" && call.args[0] === true);

    assert.equal(opened.length, 0, "a desktop that cannot open must not be shown as open");
    assert.ok(
      notes.length > 0 || feedback.length > 0,
      `no reason is shown (main.jsx:${handler.line} onClaudeDesktop made ${clickCalls.length ? clickCalls.map((c) => c.name).join(", ") : "no calls"}; the sidebar shows no alert or status note)`,
    );
  });
}

test("L-18 harness control: a click handler that reports a reason is detected", async () => {
  const ui = await loadUI();
  const state = desktopStates.find((item) => item.name.startsWith("default removed"));
  const handler = await extractJSXHandler(join(srcDir, "main.jsx"), "onClaudeDesktop");
  const reporting = handler.code.replace(/if \(catalog\?\.default_removed\) return;/, 'if (catalog?.default_removed) { notify("r3hd: default removed"); return; }');
  assert.notEqual(reporting, handler.code, "harness control: the default_removed branch was not found in onClaudeDesktop");
  const calls = [];
  const run = bindHandler(reporting, { accountDesktops: desktopModel(ui, state, calls), fallbackDesktopInstance: ui.fallbackDesktopInstance }, calls);
  await run();
  assert.deepEqual(calls.filter((call) => !silentCall(call)).map((call) => call.name), ["notify"]);
});
