import assert from "node:assert/strict";
import test from "node:test";
import {
  checkFileReceipt,
  fileInputActionPayload,
  nativeChooserDesktops,
  nativeChooserMatches,
  runNativeDesktopChooser,
  visibleDesktopFiles,
} from "./desktop-file-routing.mjs";

const codex = "0123456789abcdef01234567";
const other = "fedcba9876543210fedcba98";
const pane = "aaaaaaaaaaaaaaaaaaaaaaaa";
const chooser = (desktop, extra = {}) => ({ id: `req-${desktop || "none"}`, desktop, multiple: false, ...extra });

test("visible plugin desktop app answers only its own reported running instance", () => {
  const desktops = nativeChooserDesktops({
    managementPage: "plugin-view", desktopOpen: true,
    pluginDesktopOpen: true, pluginKey: "codex/codex", pluginInstance: { key: "codex/codex", id: codex },
  });
  assert.deepEqual(desktops, [codex]);
  assert.equal(nativeChooserMatches(chooser(codex), desktops), true);
  assert.equal(nativeChooserMatches(chooser(other), desktops), false, "another plugin instance");
  assert.equal(nativeChooserMatches(chooser("default"), desktops), false, "hidden default Desktop");
  assert.equal(nativeChooserMatches(chooser(undefined), desktops), false, "untagged default Desktop");
  assert.equal(nativeChooserMatches(chooser(pane), desktops), false, "hidden numbered Desktop");
});

test("plugin desktop app without a verified running instance answers nothing", () => {
  const base = { managementPage: "plugin-view", pluginDesktopOpen: true, pluginKey: "codex/codex" };
  assert.equal(nativeChooserDesktops({ ...base, pluginInstance: null }), null);
  assert.equal(nativeChooserDesktops({ ...base, pluginInstance: { key: "codex/codex", id: "" } }), null);
  // An instance reported by a different application page is not this one's.
  assert.equal(nativeChooserDesktops({ ...base, pluginInstance: { key: "antigravity/antigravity", id: other } }), null);
});

test("hidden views answer nothing", () => {
  const plugin = { managementPage: "plugin-view", pluginDesktopOpen: true, pluginKey: "codex/codex", pluginInstance: { key: "codex/codex", id: codex } };
  for (const hidden of [{ settingsOpen: true }, { storageRecovery: true }, { windowVisible: false }]) {
    assert.equal(nativeChooserDesktops({ ...plugin, ...hidden }), null);
    assert.equal(nativeChooserDesktops({ desktopOpen: true, ...hidden }), null);
  }
  // Another management page or a plugin web view hides every Desktop.
  assert.equal(nativeChooserDesktops({ desktopOpen: true, managementPage: "plugin-view" }), null);
  assert.equal(nativeChooserDesktops({ desktopOpen: true, managementPage: "claude-accounts" }), null);
  assert.equal(nativeChooserDesktops({ desktopOpen: false }), null);
  assert.equal(nativeChooserMatches(chooser(codex), null), false);
});

test("default and numbered Desktop views keep answering their own choosers", () => {
  const defaults = nativeChooserDesktops({ desktopOpen: true });
  assert.deepEqual(defaults, ["default"]);
  assert.equal(nativeChooserMatches(chooser("default"), defaults), true);
  assert.equal(nativeChooserMatches(chooser(undefined), defaults), true);
  assert.equal(nativeChooserMatches(chooser(codex), defaults), false, "plugin chooser while default Desktop is shown");

  const panes = nativeChooserDesktops({ desktopOpen: true, accountPaneIDs: [pane, other] });
  assert.deepEqual(panes, [pane, other]);
  assert.equal(nativeChooserMatches(chooser(pane), panes), true);
  assert.equal(nativeChooserMatches(chooser(other), panes), true);
  assert.equal(nativeChooserMatches(chooser("default"), panes), false, "default Desktop hidden behind panes");
  assert.equal(nativeChooserMatches(chooser(codex), panes), false, "plugin chooser while panes are shown");

  const mixed = nativeChooserDesktops({ desktopOpen: true, accountPaneIDs: ["default", pane] });
  assert.deepEqual(mixed, ["default", pane]);
  assert.equal(nativeChooserMatches(chooser("default"), mixed), true);
  assert.equal(nativeChooserMatches(chooser(undefined), mixed), true);
  assert.equal(nativeChooserMatches(chooser(pane), mixed), true);
  assert.equal(nativeChooserMatches(chooser(other), mixed), false, "hidden numbered Desktop during mixed split");
  assert.equal(nativeChooserMatches(chooser(codex), mixed), false, "plugin chooser during mixed split");
});

test("fileInputActionPayload preserves desktop instance ID for desktop and plugin upload requests", () => {
  assert.deepEqual(fileInputActionPayload({ id: "req-1" }), { id: "req-1" });
  assert.deepEqual(fileInputActionPayload({ id: "req-2", target: "browser", desktop: codex }), { id: "req-2" });
  assert.deepEqual(fileInputActionPayload({ id: "req-3", target: "desktop" }), { id: "req-3", target: "desktop" });
  assert.deepEqual(
    fileInputActionPayload({ id: "req-4", target: "desktop", desktop: codex }),
    { id: "req-4", target: "desktop", desktop: codex },
  );
});

test("switching desktops hides other choosers and download names without losing idle blockers", () => {
  const files = {
    uploads: [chooser(pane), chooser(other), chooser(undefined)],
    downloads: [
      { desktop: pane, name: "A.txt", state: "saving" },
      { desktop: other, name: "B.txt", state: "saved" },
      { desktop: "default", name: "default.txt" },
      { name: "untagged.txt" },
    ],
  };
  const extract = desktops => visibleDesktopFiles(files, desktops);
  assert.deepEqual(extract([pane]).uploads, [chooser(pane)]);
  assert.deepEqual(extract([other]).downloads.map(item => item.name), ["B.txt"]);
  assert.deepEqual(extract(["default"]).downloads.map(item => item.name), ["default.txt"]);
  assert.deepEqual(extract([pane, other]).downloads.map(item => item.name), ["A.txt", "B.txt"]);
  assert.deepEqual(extract(null), { uploads: [], downloads: [], activity: files });
});

test("a failed upload preserves the original error and only retries an unconfirmed cancellation", async () => {
  const calls = [], statuses = [];
  const options = {
    request: chooser(codex), connection: "local", assertConnection() {},
    native: async (action) => {
      calls.push(action);
      if (action === "chooseUploadFiles") return { fileSelection: "sel-1", count: 1 };
      throw new Error("unsupported metadata");
    },
    api: async (path, body) => {
      calls.push([path, body]);
      if (calls.length === 3) throw new Error("service unavailable");
    },
    onStatus: message => statuses.push(message),
  };
  const state = await runNativeDesktopChooser(options);
  assert.equal(await runNativeDesktopChooser({ ...options, state }), "done");
  const cancel = ["/input/files/cancel", { id: "req-" + codex, target: "desktop", desktop: codex }];
  assert.deepEqual(calls, ["chooseUploadFiles", "uploadHostFiles", cancel, cancel]);
  assert.deepEqual(statuses, ["unsupported metadata"]);
});

test("a native chooser finishes only in its original visible desktop", async () => {
  for (const leaveAt of ["chooseUploadFiles", "uploadHostFiles", null]) {
    let visible = [pane];
    const calls = [];
    const state = await runNativeDesktopChooser({
      request: chooser(pane), connection: "local", assertConnection() {},
      stillVisible: request => nativeChooserMatches(request, visible),
      native: async (action, input) => {
        calls.push(action);
        if (action === "uploadHostFiles") assert.equal(input.id, chooser(pane).id);
        if (action === leaveAt) visible = [other];
        return action === "chooseUploadFiles" ? { fileSelection: "sel-1", count: 1 } : { ok: true, count: 1 };
      },
      api: async (path, body) => { calls.push([path, body]); return { ok: true }; },
    });
    assert.equal(state, "done");
    const terminalAction = leaveAt ? "cancel" : "finish";
    assert.deepEqual(calls.pop(), ["/input/files/" + terminalAction, {
      target: "desktop", id: chooser(pane).id, desktop: pane,
    }]);
    assert.deepEqual(calls, leaveAt === "chooseUploadFiles" ? [leaveAt] : ["chooseUploadFiles", "uploadHostFiles"]);
  }
});

test("switching connections during file selection or upload never acts on the new connection", async () => {
  for (const changeAt of ["chooseUploadFiles", "uploadHostFiles"]) {
    const calls = [];
    let connection = "local";
    await assert.rejects(runNativeDesktopChooser({
      request: chooser(codex), connection,
      assertConnection(expected) {
        if (connection !== expected) throw new Error("connection changed");
      },
      native: async action => {
        calls.push(action);
        if (action === changeAt) connection = "other";
        return { fileSelection: "sel-1", count: 1 };
      },
      api: async path => calls.push(path),
      onStatus: message => calls.push(message),
    }), /connection changed/);
    assert.deepEqual(calls, changeAt === "chooseUploadFiles" ? [changeAt] : ["chooseUploadFiles", changeAt]);
  }
});

test("a guest file request needs explicit, current consent in its own desktop", async () => {
  const { confirmFileReveal } = await import("./desktop-file-routing.mjs");
  const file = { id: "synthetic", name: "report\u202Efdp\nAllow" };
  let shown = false, prompts = 0, seenRequest = null;
  const options = { visible: () => shown, confirm: (req) => { prompts++; seenRequest = req; return true; } };
  assert.equal(await confirmFileReveal(file, options), false);
  assert.equal(prompts, 0);
  shown = true;
  assert.equal(await confirmFileReveal(file, { ...options, confirm: null }), false);
  assert.equal(await confirmFileReveal(file, { ...options, confirm: () => false }), false);
  assert.equal(await confirmFileReveal(file, options), true);
  assert.equal(seenRequest, undefined, "untrusted guest text reached the consent dialog");
  assert.equal(await confirmFileReveal(file, { ...options, confirm: () => { shown = false; return true; } }), false);
});

test("native receipt failures never finish an invalid batch or report success", async () => {
  const upload = { ok: true, count: 2, paths: [] };
  const finish = { ok: true };
  const request = chooser(pane, { multiple: true });
  const invalid = [null, {}, true, { ok: false }, { ...upload, id: "other" }, { ...upload, desktop: other },
    { ...upload, target: "browser" }, ...[0, 1, 101, 2.5, true, "2", [2]].map(count => ({ ...upload, count }))];
  for (const step of ["upload", "finish"]) {
    for (const reply of [step === "upload" ? finish : null, ...invalid]) {
      const calls = [], statuses = [];
      const state = await runNativeDesktopChooser({
        request, connection: "local", assertConnection() {},
        native: async action => action === "chooseUploadFiles" ? { fileSelection: "sel", count: 2 } :
          step === "upload" ? reply : upload,
        api: async (path, body) => {
          assert.equal(body.id, request.id);
          assert.equal(body.desktop, pane);
          calls.push(path);
          return step === "finish" ? reply : finish;
        },
        onStatus: message => statuses.push(message),
      });
      assert.equal(state, "done");
      assert.deepEqual(calls, step === "upload" ? ["/input/files/cancel"] : ["/input/files/finish", "/input/files/cancel"]);
      assert.equal(statuses.length, 1);
      assert.match(statuses[0], /未收到有效确认/);
    }
  }
});

test("a late native finish belongs only to the original desktop and connection", async () => {
  for (const leave of ["desktop", "connection", null]) {
    const statuses = [], calls = [];
    let connected = true, visible = true;
    const result = runNativeDesktopChooser({
      request: chooser(pane), connection: "local", assertConnection() { assert.ok(connected, "disconnected"); },
      stillVisible: () => visible,
      native: async action => action === "chooseUploadFiles" ? { fileSelection: "sel", count: 1 } :
        { ok: true, count: 1, paths: [] },
      api: async path => {
        calls.push(path);
        connected = leave !== "connection";
        visible = leave !== "desktop";
        return { ok: true };
      },
      onStatus: message => statuses.push(message),
    });
    if (leave === "connection") await assert.rejects(result, /disconnected/);
    else assert.equal(await result, "done");
    assert.deepEqual(calls, ["/input/files/finish"]);
    assert.equal(statuses.length, leave ? 0 : 1);
  }
});

test("web receipts accept cleaned file sizes but reject mismatched or malformed metadata", () => {
  const request = { id: "batch" };
  const file = { name: "sample.png", size: 1200 };
  const check = value => checkFileReceipt(value, request, { file, count: 1 });
  check({ ok: true, name: file.name, size: 900 });
  check({ ok: true });
  for (const value of [null, { ok: false }, { ok: true, name: "other" }, { ok: true, id: "other" },
    { ok: true, size: -1 }, { ok: true, size: 2 * 1024 ** 3 + 1 }]) assert.throws(() => check(value));
});

test("an untagged legacy desktop chooser accepts only the default desktop receipt", () => {
  const request = { id: "chooser", target: "desktop" };
  checkFileReceipt({ ok: true, desktop: "default" }, request);
  assert.throws(() => checkFileReceipt({ ok: true, desktop: other }, request));
  assert.throws(() => checkFileReceipt({ ok: true, desktop: "default" }, { ...request, desktop: pane }));
  assert.throws(() => checkFileReceipt({ ok: true, desktop: "default" }, { id: "chooser", target: "browser" }));
});
