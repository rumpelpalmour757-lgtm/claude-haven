import assert from "node:assert/strict";
import test from "node:test";
import { setImmediate } from "node:timers/promises";
import { createAccountQueueChild, managedAccountWindow } from "./account-queue-child.mjs";

function fixture() {
  const profile = { id: "c".repeat(24), status: "signed_out", desktop_status: "ready", desktop_instance_id: "default" };
  const registry = { isolated: true, single_desktop: true, accounts: [profile] };
  const catalog = {
    supported: true, single_desktop: true, accounts: [{ id: profile.id }],
    instances: [{ id: "default", account_id: profile.id, account_bound: true }],
  };
  const state = {
    context: { desktop_gateway: true, mode: "local", client_platform: "windows", client_only: false,
      connection_id: "a".repeat(64), connection: { state: "connected" } },
    account: { exists: true, unlocked: true, device_binding: "window" },
    status: { vm_running: true, ready: true, network_open: true, local_vm_storage: true, single_desktop: true,
      workspace: "", projects: [], desktop_catalog_revision: 1,
      standard_desktops: false, job: { running: false, id: "first" } },
    activity: { liveTerminals: 0, blocked: false, browser: { uploads: [], downloads: [] },
      desktopFiles: { uploads: [], downloads: [] }, mic: { demand: false, state: "idle" } },
    dialog: false, frozen: false, setupProxy: false, now: 5000, canOpen: true, isolated: true, settings: {},
    registry, profile, catalog, desktop: { installed: true },
    probe: { state: "idle", ticket: "probe-private" },
    stop: { state: "stopped" },
    init: { required: false, prepared: true }, guest: { fresh: false },
    starts: 0, opened: [], replies: [], calls: [],
    selected: "D:\\项目\\Shared folder", grants: [], refreshed: [],
    refreshProject(workspace) { this.refreshed.push(workspace); },
    start() { this.starts++; return { id: "boot" }; },
    open(entry) { this.opened.push(entry.id); },
  };
  const child = createAccountQueueChild({
    context: () => state.context, account: () => state.account,
    view: () => state.gated ? null : state,
    now: () => state.now, hasDialog: () => state.dialog, freeze: value => { state.frozen = value; },
    request: async (path, payload) => {
      state.calls.push([path, payload]);
      const response = await state.override?.(path);
      return response ?? {
        "/client/context": state.context, "/account": state.account, "/environment/initialization": state.init,
        "/environment/guest-systems": state.guest, "/status": state.status, "/claude-accounts": state.registry, "/desktop-instances": state.catalog,
        "/claude-desktop": state.desktop, "/account-queue/probe": state.probe, "/account-queue/stop": state.stop,
        "/projects/open": { workspace: payload?.workspace },
      }[path];
    },
    reply: (action, body) => {
      assert.equal(action, "accountQueueReply");
      assert.deepEqual(Object.keys(body).sort(), ["reason", "requestId", "state"]);
      if (body.state === "projectGrant") {
        state.grants.push(body.requestId);
        return state.grant ? state.grant() : { workspace: state.selected };
      }
      state.replies.push(body);
    },
  });
  const send = async (op, extra = {}) => {
    const id = crypto.randomUUID();
    await child.command({ id, op, confirmed: false, queued: op !== "activate", ...extra });
    return state.replies.find(item => item.requestId === id)?.state;
  };
  return { state, child, send };
}

test("only a managed top-level local Windows account window accepts commands", async () => {
  const win = { location: new URL("http://127.0.0.1:1234/"), cageAccountMode: "isolated", cageAccountQueueManaged: true };
  win.top = win;
  assert.equal(managedAccountWindow(win, () => true), true);
  assert.equal(managedAccountWindow(win, () => false), false);
  for (const change of [{ cageAccountMode: "launcher" }, { cageAccountQueueManaged: false },
    { location: new URL("http://127.0.0.1:1234/mobile.html") }, { location: new URL("https://example.org/") }]) {
    const other = { ...win, ...change };
    assert.equal(managedAccountWindow(other, () => true), false);
    other.top = other;
    assert.equal(managedAccountWindow(other, () => true), false);
  }
  for (const change of [{ mode: "remote" }, { client_only: true }, { desktop_gateway: false },
    { client_platform: "darwin" }, { window_only: true }, { connection_id: "local" }, { candidate: {} }]) {
    const { state, send } = fixture();
    Object.assign(state.context, change);
    assert.equal(await send("activate"), undefined);
    assert.deepEqual(state.calls, []);
  }
});

const explicitProject = { confirmed: true, queued: false };
const projectRequests = state => state.calls.filter(([path]) => path === "/projects/open");
const expectedSelection = ({ status }) => ({
  workspace: status.workspace, job_id: status.job.id, desktop_catalog_revision: status.desktop_catalog_revision,
});

test("a running desktop can share only the native selection without closing terminals or reusing a stop decision", async () => {
  const { state, send, child } = fixture();
  assert.equal(await send("probe"), "idle");
  state.activity.liveTerminals = 2;
  const id = crypto.randomUUID();
  const command = { ...explicitProject, id, op: "project", workspace: "C:\\untrusted" };
  await child.command(command);
  await child.command(command);
  assert.deepEqual(state.grants, [id]);
  assert.deepEqual(state.replies.at(-1), { requestId: id, state: "shared", reason: "" });
  assert.deepEqual(projectRequests(state), [["/projects/open", {
    workspace: state.selected, add: true, activate: true, expected: expectedSelection(state),
  }]]);
  assert.deepEqual(state.refreshed, [state.selected]);
  assert.equal(state.starts, 0);
  assert.deepEqual(state.opened, []);
  state.activity.liveTerminals = 0;
  assert.equal(await send("stop"), "unknown");
});

test("project grants require confirmation, a running isolated VM and its matching unlocked account", async () => {
  for (const flags of [{ confirmed: false, queued: false }, { confirmed: true, queued: true }]) {
    const { state, send } = fixture();
    assert.equal(await send("project", flags), "unknown");
    assert.deepEqual(state.calls, []);
    assert.deepEqual(state.grants, []);
  }
  for (const mutate of [
    s => { s.account = null; }, s => { s.account.unlocked = false; }, s => { s.gated = true; },
    s => { s.status = null; }, s => { s.fault = true; }, s => { s.isolated = false; },
    s => { s.status.vm_running = false; }, s => { s.status.ready = false; },
    s => { s.status.standard_desktops = true; }, s => { s.registry.isolated = false; },
    s => { s.registry.legacy_conflict = true; }, s => { s.registry.accounts = []; },
    s => { s.profile.desktop_status = "signed_out"; }, s => { s.catalog.instances[0].account_id = "other"; },
  ]) {
    const { state, send } = fixture();
    mutate(state);
    assert.equal(await send("project", explicitProject), "setup");
    assert.deepEqual(state.grants, []);
    assert.deepEqual(projectRequests(state), []);
  }
  const { state, send } = fixture();
  state.dialog = true;
  assert.equal(await send("project", explicitProject), "busy");
  assert.deepEqual(state.grants, []);
});

test("missing, remote and non-canonical native grants cannot be replaced by an event path", async () => {
  for (const path of [null, "", "relative", "C:folder", "C:\\", "\\\\server\\share", "\\\\?\\D:\\folder",
    "C:\\x\\..\\other", "C:\\a\\\\b", "D:\\file:stream", "D:\\bad\0path", "D:\\dir."]) {
    const { state, send } = fixture();
    state.selected = path;
    assert.equal(await send("project", { ...explicitProject, workspace: "C:\\untrusted" }), "unknown");
    assert.deepEqual(projectRequests(state), []);
  }
});

test("after consuming the native picker command, recheck the exact connection, account, binding and VM", async () => {
  for (const mutate of [
    (s, child) => child.invalidate(), s => { s.now += 180000; },
    s => { s.dialog = true; }, s => { s.account.unlocked = false; }, s => { s.account.device_binding = "other"; },
    s => { s.override = path => path === "/client/context" ? { ...s.context, mode: "remote" } : null; },
    s => { s.override = path => path === "/client/context" ? { ...s.context, connection_id: "b".repeat(64) } : null; },
    s => { s.override = path => path === "/account" ? { ...s.account, unlocked: false } : null; },
    s => { s.override = path => path === "/status" ? { ...s.status, vm_running: false } : null; },
    s => { s.override = path => path === "/claude-accounts" ? { ...s.registry, isolated: false } : null; },
    s => { s.profile.id = s.catalog.accounts[0].id = s.catalog.instances[0].account_id = "f".repeat(24); },
  ]) {
    const { state, child, send } = fixture();
    state.grant = () => {
      mutate(state, child);
      return { workspace: state.selected };
    };
    assert.equal(await send("project", explicitProject), "unknown");
    assert.equal(state.grants.length, 1);
    assert.deepEqual(projectRequests(state), []);
  }
});

test("a changed project, prior grant, task or desktop invalidates the selection before mounting", async () => {
  for (const mutate of [
    s => { s.status.workspace = "D:\\other"; },
    s => { s.status.projects.length = 0; },
    s => { s.status.job.id = "reboot"; },
    s => { s.status.desktop_catalog_revision++; },
    s => { s.catalog.instances[0].generation++; },
  ]) {
    const { state, send } = fixture();
    state.status.projects = [state.selected];
    state.catalog.instances[0].generation = 81;
    state.grant = () => {
      mutate(state);
      return { workspace: state.selected };
    };
    assert.equal(await send("project", explicitProject), "unknown");
    assert.deepEqual(projectRequests(state), []);
  }
});

test("reopening a grant reconnects without regranting or restarting an already selected project", async () => {
  for (const selected of [true, false]) {
    const { state, send } = fixture();
    state.status.projects = [state.selected];
    if (selected) state.status.workspace = state.selected;
    assert.equal(await send("project", explicitProject), "shared");
    assert.deepEqual(projectRequests(state), [["/projects/open", {
      workspace: state.selected, add: false, activate: !selected, expected: expectedSelection(state),
    }]]);
    assert.deepEqual(state.refreshed, [state.selected]);
  }
});

test("a returned path mismatch or user interaction during the mount never replaces the visible project", async () => {
  for (const mutate of [
    () => "D:\\other",
    (state, child) => { child.activity(); return state.selected; },
    state => { state.dialog = true; return state.selected; },
    state => { state.fault = true; return state.selected; },
  ]) {
    const { state, send, child } = fixture();
    state.override = path => path === "/projects/open" ? { workspace: mutate(state, child) } : null;
    assert.equal(await send("project", explicitProject), "unknown");
    assert.equal(projectRequests(state).length, 1);
    assert.deepEqual(state.refreshed, []);
  }
});

test("user input while status refreshes wins over a pending project selection", async () => {
  const { state, send, child } = fixture();
  let checked = false;
  state.refreshProject = async (workspace, current) => {
    child.activity();
    if (current()) state.refreshed.push(workspace);
    checked = true;
  };
  assert.equal(await send("project", explicitProject), "unknown");
  assert.equal(checked, true);
  assert.deepEqual(state.refreshed, []);
});

test("project requests do not overlap, repeat a failed grant or leak handler details", async () => {
  const { state, child, send } = fixture();
  const gate = Promise.withResolvers();
  state.grant = () => gate.promise;
  const id = crypto.randomUUID();
  const command = { id, op: "project", ...explicitProject };
  const work = child.command(command);
  await setImmediate();
  assert.equal(await send("project", explicitProject), "busy");
  state.override = path => { if (path === "/projects/open") throw new Error(state.selected); };
  gate.resolve({ workspace: state.selected });
  await work;
  await child.command(command);
  assert.deepEqual(state.grants, [id]);
  assert.equal(projectRequests(state).length, 1);
  assert.deepEqual(state.replies.at(-1), { requestId: id, state: "unknown", reason: "" });
  assert.deepEqual(state.refreshed, []);
});

test("a refresh failure leaves a successful grant intact", async () => {
  const { state, send } = fixture();
  state.refreshProject = async () => { throw new Error("offline"); };
  assert.equal(await send("project", explicitProject), "shared");
  assert.equal(projectRequests(state).length, 1);
});

test("a stale session, lock or malformed request cannot activate or reuse a probe", async () => {
  const { state, send, child } = fixture();
  await child.command({ op: "stop", id: "bad", confirmed: true, queued: true });
  await child.command({ op: "stop", id: crypto.randomUUID(), confirmed: "true", queued: true });
  assert.deepEqual(state.calls, []);
  state.account.unlocked = false;
  assert.equal(await send("activate"), "setup");
  assert.equal(await send("probe"), "unknown");
  assert.deepEqual(state.calls, []);
  state.account.unlocked = true;
  state.override = path => path === "/client/context" ? { ...state.context, connection_id: "d".repeat(64) } : null;
  assert.equal(await send("activate"), "unknown");
  state.override = path => path === "/account" ? { ...state.account, unlocked: false } : null;
  assert.equal(await send("probe"), "unknown");
  state.override = path => { if (path === "/account-queue/probe") child.invalidate(); };
  assert.equal(await send("probe"), "unknown");
  assert.equal(await send("stop"), "unknown");
  assert.equal(state.calls.some(([path]) => path === "/account-queue/stop"), false);
  child.dispose();
  assert.equal(await send("activate"), undefined);
});

test("dialogs, uploads, unsettled downloads, missing state and other work block even a confirmed stop", async () => {
  for (const mutate of [
    s => { s.dialog = true; }, s => { s.activity.blocked = true; }, s => { s.activity.browser.uploads.push({}); },
    s => { s.activity.desktopFiles.downloads.push({ state: "saving" }); }, s => { delete s.activity.browser.downloads; },
    s => { s.activity.liveTerminals++; }, s => { s.activity.mic.demand = true; }, s => { s.status.job.running = true; },
  ]) {
    const { state, send } = fixture();
    assert.equal(await send("probe"), "idle");
    mutate(state);
    assert.equal(await send("stop", { confirmed: true }), "busy");
    assert.equal(await send("probe"), "busy");
    assert.equal(state.calls.some(([path]) => path === "/account-queue/stop"), false);
  }
});

test("review requires confirmation, ticket is private and consumed once, frozen windows cannot restart", async () => {
  const { state, send, child } = fixture();
  state.probe.state = "review";
  assert.equal(await send("probe"), "review");
  assert.equal(await send("stop"), "review");
  assert.equal(await send("stop", { confirmed: true }), "unknown");
  assert.equal(await send("probe"), "review");
  assert.equal(await send("stop", { confirmed: true }), "stopped");
  assert.deepEqual(state.calls.filter(([path]) => path.endsWith("/stop")),
    [["/account-queue/stop", { ticket: "probe-private", confirmed: true }]]);
  assert.equal(JSON.stringify(state.replies).includes("probe-private"), false);
  assert.ok(child.frozen() && state.frozen);
  assert.equal(await send("activate"), "unknown");
  assert.equal(state.starts, 0);
});

test("stopped is checked again, stale and missing tickets never grant a stop", async () => {
  const { state, send, child } = fixture();
  assert.equal(await send("stop"), "unknown");
  assert.equal(await send("probe"), "idle");
  state.now += 60000;
  assert.equal(await send("stop"), "unknown");
  state.probe = { state: "idle" };
  assert.equal(await send("probe"), "unknown");
  state.probe = { state: "stopped" };
  assert.equal(await send("probe"), "stopped");
  state.probe = { state: "busy" };
  assert.equal(await send("stop"), "busy");
  assert.ok(!child.frozen() && !state.frozen);
  state.probe = { state: "stopped" };
  assert.equal(await send("probe"), "stopped");
  assert.equal(await send("stop"), "stopped");
  assert.ok(child.frozen() && state.frozen);
  assert.equal(state.calls.some(([path]) => path.endsWith("/stop")), false);
});

test("a second activation, input or queue event cannot restart a VM or steal focus during boot", async () => {
  for (const mode of ["queued", "normal", "input", "other-job"]) {
    const { state, send, child } = fixture();
    Object.assign(state.status, { vm_running: false, ready: false });
    assert.equal(await send("activate"), "active");
    assert.equal(await send("activate"), "active");
    assert.equal(state.starts, 1);
    if (mode === "input") child.invalidate();
    else await send("probe", { queued: mode === "queued" });
    Object.assign(state.status, { ready: true, vm_running: true, job: { id: mode === "other-job" ? "other" : "boot", running: false } });
    await child.restore();
    await child.restore();
    assert.deepEqual(state.opened, mode === "normal" ? ["default"] : []);
  }
});

test("a minimized boot waits for the same visible window and never restarts the VM", async () => {
  for (const mode of ["normal", "input", "expired", "other-job", "other-account"]) {
    const { state, send, child } = fixture();
    Object.assign(state.status, { vm_running: false, ready: false });
    assert.equal(await send("activate"), "active");
    state.windowVisible = state.canOpen = false;
    Object.assign(state.status, { ready: true, vm_running: true, job: { id: "boot", running: false } });
    await child.restore();
    assert.deepEqual(state.opened, []);
    assert.equal(state.calls.some(([path]) => path === "/claude-desktop"), false);
    if (mode === "input") child.activity();
    if (mode === "expired") state.now += 120000;
    if (mode === "other-job") state.status.job.id = "another";
    if (mode === "other-account") state.catalog.instances[0].account_id = "another";
    state.windowVisible = state.canOpen = true;
    await child.restore();
    await child.restore();
    assert.equal(state.starts, 1);
    assert.deepEqual(state.opened, mode === "normal" ? ["default"] : []);
  }
});

test("minimizing during desktop verification defers opening and rechecks ownership on return", async () => {
  for (const changed of [false, true]) {
    const { state, child, send } = fixture();
    const gate = Promise.withResolvers();
    state.override = path => path === "/claude-desktop" ? gate.promise : null;
    assert.equal(await send("activate"), "active");
    await setImmediate();
    state.windowVisible = state.canOpen = false;
    gate.resolve(state.desktop);
    await setImmediate();
    assert.deepEqual(state.opened, []);
    if (changed) state.registry.accounts = [];
    state.windowVisible = state.canOpen = true;
    await child.restore();
    await child.restore();
    assert.equal(state.calls.filter(([path]) => path === "/claude-desktop").length, 2);
    assert.deepEqual(state.opened, changed ? [] : ["default"]);
  }
});

test("a queued probe cancels an in-flight Desktop lookup, and no unknown window auto-installs or logs in", async () => {
  const { state, send } = fixture();
  const gate = Promise.withResolvers();
  state.override = path => path === "/claude-desktop" ? gate.promise : null;
  assert.equal(await send("activate"), "active");
  await setImmediate();
  assert.equal(await send("probe"), "busy");
  gate.resolve(state.desktop);
  await setImmediate();
  assert.deepEqual(state.opened, []);
  for (const mutate of [
    s => { s.desktop.installed = false; }, s => { s.profile.desktop_status = "signed_out"; },
    s => { s.catalog.instances[0].account_id = "different"; }, s => { s.catalog.instances.push({ id: "other" }); },
    s => { s.registry.accounts = []; }, s => { s.status.storage_missing = true; }, s => { s.init.required = true; },
    s => { s.guest.pending = {}; s.status.vm_running = false; },
    s => { s.guest.fresh = true; s.status.vm_running = false; },
    s => { s.init.prepared = false; }, s => { s.setupProxy = true; }, s => { s.registry.isolated = false; },
  ]) {
    const run = fixture();
    mutate(run.state);
    await run.send("activate");
    await setImmediate();
    assert.deepEqual(run.state.opened, []);
    assert.equal(run.state.starts, 0);
    assert.ok(run.state.calls.every(([, body]) => body === undefined));
  }
});

test("input between probes resets the idle interval and a stop error restores input", async () => {
  const { state, send, child } = fixture();
  assert.equal(await send("probe"), "idle");
  child.activity();
  state.now += 4000;
  assert.equal(await send("probe"), "busy");
  state.now += 4000;
  assert.equal(await send("probe"), "idle");
  state.override = path => {
    if (path === "/account-queue/stop") throw new Error("offline");
  };
  assert.equal(await send("stop"), "unknown");
  assert.ok(!child.frozen() && !state.frozen);
  assert.equal(await send("stop"), "unknown");
});
