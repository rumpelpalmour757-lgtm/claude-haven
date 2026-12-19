import test from "node:test";
import assert from "node:assert/strict";
import { getClientContext, setClientContext } from "./client-context.mjs";
import { managedBrowserChild, sharedBrowserTab, singleHavenBrowser } from "./haven-browser.mjs";

const local = { mode: "local", client_platform: "windows", server_platform: "windows" };

function withClient(t, mode, context = local) {
  const prior = globalThis.window, oldContext = getClientContext();
  t.after(() => {
    if (prior === undefined) delete globalThis.window;
    else globalThis.window = prior;
    setClientContext(oldContext);
  });
  globalThis.window = { cageAccountMode: mode };
  setClientContext(context);
}

test("only the local Windows main window owns persistent tab notices", t => {
  withClient(t, "launcher");
  assert.equal(singleHavenBrowser(), true);
  assert.equal(managedBrowserChild(), false);
  assert.equal(sharedBrowserTab({kind:"web"}), true);
  for (const tab of [null, {}, {kind:"terminal"}, {kind:"editor"}, {kind:"browser-settings"},
    {kind:"web", login:true}, {kind:"web", incognito:true}, {kind:"web", profile_id:"legacy"}])
    assert.equal(sharedBrowserTab(tab), false);
});

test("isolated windows delegate regular browsing and never acquire another profile", t => {
  withClient(t, "isolated");
  assert.equal(singleHavenBrowser(), true);
  assert.equal(managedBrowserChild(), true);
  assert.equal(sharedBrowserTab({kind:"web"}), false);
});

test("changing client scope immediately restores other platforms and remote browsers", t => {
  withClient(t, "launcher");
  for (const mode of ["launcher", "isolated", "unavailable", undefined]) {
    globalThis.window.cageAccountMode = mode;
    const foreign = [{...local, mode:"remote"}, {...local, mode:"none"}, {...local, client_platform:"darwin"},
      {...local, client_platform:"linux"}, {}];
    if (mode === "unavailable" || !mode) foreign.push(local);
    for (const context of foreign) {
      setClientContext(context);
      assert.equal(singleHavenBrowser(), false);
      assert.equal(managedBrowserChild(), false);
      assert.equal(sharedBrowserTab({kind:"web"}), false);
    }
  }
});
