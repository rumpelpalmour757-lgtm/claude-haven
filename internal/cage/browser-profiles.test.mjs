import test from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, existsSync, writeFileSync, mkdirSync, symlinkSync, statSync, chmodSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { AccountLoginCookies } from "./browser-cookies.mjs";
import { ProfileBrowser } from "./browser-profiles.mjs";

const PROFILE_A = "a1b2c3d4e5f6a1b2c3d4e5f6";
const PROFILE_B = "11223344556677889900aabb";

// Poll instead of a fixed sleep (wave64): a queued targetClosed close
// persists cookies (encrypt + fsync) before the entry is deleted,
// which exceeds a fixed 20ms wait on loaded CI runners and flaked
// run 51233493155 even though the close itself worked.
async function waitForProfileClosed(browser, id, what) {
  const deadline = Date.now() + 3000;
  while (browser.profiles.has(id)) {
    if (Date.now() > deadline) assert.fail(`timed out waiting for ${what}`);
    await new Promise((r) => setTimeout(r, 10));
  }
}

function createMockCDP() {
  let seq = 0;
  const calls = [];
  const contextCookies = new Map();
  const liveTargets = new Map(); // targetId -> browserContextId
  let firstContextId = "";
  // Mutable fault switches for failure-simulation tests.
  const faults = { dispose: false, closeTarget: false, getTargets: false, denyDownloads: false, timezoneOverride: false, navigateErrorText: false, navigateReject: false, failAttachFor: "", malformedGetTargets: false, malformedContext: false, malformedTarget: false, malformedGetCookies: false, malformedTargetInfoElement: false, duplicateContext: false, navigateMalformed: false };
  const cdp = async (method, params = {}, sessionId) => {
    calls.push({ method, params, sessionId });
    if (method === "Target.createBrowserContext") {
      if (faults.malformedContext) return {};
      if (faults.duplicateContext) return { browserContextId: firstContextId };
      const browserContextId = `ctx-${++seq}`;
      firstContextId = browserContextId;
      contextCookies.set(browserContextId, []);
      return { browserContextId };
    }
    if (method === "Target.createTarget") {
      const targetId = `target-${++seq}`;
      liveTargets.set(targetId, params.browserContextId);
      if (faults.malformedTarget) return {};
      return { targetId };
    }
    if (method === "Target.closeTarget") {
      if (faults.closeTarget) throw new Error("closeTarget failed (simulated)");
      liveTargets.delete(params.targetId);
      return {};
    }
    if (method === "Target.getTargets") {
      if (faults.malformedGetTargets) return {};
      if (faults.malformedTargetInfoElement) return { targetInfos: [{}] };
      if (faults.getTargets) throw new Error("getTargets failed (simulated)");
      return {
        targetInfos: [...liveTargets].map(([targetId, browserContextId]) => ({
          targetId,
          browserContextId,
          type: "page",
        })),
      };
    }
    if (method === "Target.attachToTarget") {
      if (faults.failAttachFor && params.targetId === faults.failAttachFor) {
        throw new Error("attachToTarget failed (simulated)");
      }
      return { sessionId: `sid-${params.targetId}` };
    }
    if (method === "Page.navigate" && faults.navigateReject) {
      throw new Error("Page.navigate failed (simulated CDP rejection)");
    }
    if (method === "Page.navigate" && faults.navigateMalformed) {
      return {};
    }
    if (method === "Page.navigate" && faults.navigateErrorText) {
      return { frameId: "frame-1", errorText: "net::ERR_NAME_NOT_RESOLVED" };
    }
    if (method === "Page.navigate") {
      return { frameId: "frame-1" };
    }
    if (method === "Emulation.setTimezoneOverride" && faults.timezoneOverride) {
      throw new Error("setTimezoneOverride failed (simulated)");
    }
    if (method === "Browser.setDownloadBehavior" && params.behavior === "deny" && faults.denyDownloads) {
      throw new Error("setDownloadBehavior deny failed (simulated)");
    }
    if (method === "Storage.setCookies") {
      contextCookies.set(
        params.browserContextId,
        (params.cookies || []).map((cookie) => ({
          // Chromium defaults a missing path to / and reports it back
          // on getCookies (wave55 serialize now requires the field).
          path: "/",
          ...cookie,
          domain: cookie.domain || new URL(cookie.url).hostname,
        })),
      );
      return {};
    }
    if (method === "Storage.getCookies") {
      if (faults.malformedGetCookies) return {};
      // Chromium always reports secure/httpOnly/session/expires (wave57
      // serialize requires them); synthesize defaults for fixtures that
      // omit them, explicit bad values pass through untouched.
      return { cookies: (contextCookies.get(params.browserContextId) || []).map((cookie) => ({
        secure: false, httpOnly: false,
        session: cookie.session ?? !cookie.expires,
        expires: cookie.expires ?? -1, path: "/",
        ...cookie,
      })) };
    }
    if (method === "Target.disposeBrowserContext") {
      if (faults.dispose) throw new Error("disposeBrowserContext failed (simulated)");
      contextCookies.delete(params.browserContextId);
      for (const [targetId, ctx] of liveTargets) {
        if (ctx === params.browserContextId) liveTargets.delete(targetId);
      }
      return {};
    }
    return {};
  };
  return { cdp, calls, contextCookies, liveTargets, faults };
}

test("ProfileBrowser opens isolated context, applies TZ/locale without Runtime.enable, persists encrypted cookies, and wipes on rotate", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const downloadBase = join(dir, "downloads");
    const { cdp, calls, contextCookies } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { downloadBase, navigateWait: 20 });

    const opened = await browser.open(
      {
        id: PROFILE_A,
        number: 1,
        name: "US Store 01",
        timezone: "America/New_York",
        browser_language: "en-US",
        startup_urls: ["https://example.com/shop"],
      },
      async (tab) => `sid-${tab.targetId}`,
    );

    assert.equal(opened.id, PROFILE_A);
    assert.equal(opened.running, true);
    assert.equal(opened.tab_count, 1);

    // Zero Runtime.enable calls on user pages
    assert.equal(calls.some((c) => c.method === "Runtime.enable"), false);
    assert.equal(
      calls.some((c) => c.method === "Emulation.setTimezoneOverride" && c.params.timezoneId === "America/New_York"),
      true,
    );
    assert.equal(
      calls.some((c) => c.method === "Emulation.setLocaleOverride" && c.params.locale === "en-US"),
      true,
    );

    // Tagging a tab preserves profile metadata
    const tagged = browser.tab({ targetId: opened.tab_id, url: "https://example.com/shop" });
    assert.equal(tagged.profileId, PROFILE_A);
    assert.equal(tagged.profileName, "US Store 01");
    assert.equal(tagged.profileNumber, 1);

    // Simulate site cookies set in context, then close -> cookies encrypted on disk
    const entry = browser.profiles.get(PROFILE_A);
    contextCookies.set(entry.browserContextId, [
      { name: "sid", value: "secret-123", domain: "example.com", path: "/", secure: true, httpOnly: true },
    ]);
    await browser.close(PROFILE_A);
    assert.equal(browser.profiles.has(PROFILE_A), false);
    assert.equal(existsSync(join(dir, "cookies", PROFILE_A)), true);

    // Reopening restores encrypted cookies
    const restored = await cookieStore.load(PROFILE_A);
    assert.equal(restored.length, 1);
    assert.equal(restored[0].name, "sid");
    assert.equal(restored[0].url, "https://example.com/");

    // Rotate wipes encrypted cookies and disposes context
    await browser.open(
      { id: PROFILE_A, number: 1, name: "US Store 01", startup_urls: ["https://example.com/"] },
      async (tab) => `sid-${tab.targetId}`,
    );
    await browser.rotate(PROFILE_A);
    assert.equal(existsSync(join(dir, "cookies", PROFILE_A)), false);
    assert.deepEqual(await cookieStore.load(PROFILE_A), []);

    // Invalid profile IDs and cross-profile tampering are rejected
    await assert.rejects(
      () => browser.open({ id: "bad-id" }, async () => "sid"),
      /浏览器档案无效/,
    );
    assert.deepEqual(await cookieStore.load(PROFILE_B), []);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("ProfileBrowser serializes concurrent opens and replays settings on reuse", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, calls } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    const spec = {
      id: PROFILE_A,
      number: 1,
      timezone: "Asia/Tokyo",
      browser_language: "ja-JP",
      locale: "ja_JP.UTF-8",
      viewport: { width: 1366, height: 768, scale: 1.5 },
      webrtc_policy: "disabled",
      startup_urls: ["https://example.com/"],
    };
    const [first, second] = await Promise.all([
      browser.open(spec, async (tab) => `sid-${tab.targetId}`),
      browser.open(spec, async (tab) => `sid-${tab.targetId}`),
    ]);
    // One context only; the second open reuses it instead of leaking one.
    assert.equal(calls.filter((c) => c.method === "Target.createBrowserContext").length, 1);
    assert.equal(second.reused, true);
    assert.equal(second.tab_id, first.tab_id);
    assert.equal(
      calls.some(
        (c) =>
          c.method === "Emulation.setDeviceMetricsOverride" &&
          c.params.width === 1366 &&
          c.params.height === 768 &&
          c.params.deviceScaleFactor === 1.5,
      ),
      true,
    );
    // Reuse replays timezone/locale/viewport for updated settings.
    const before = calls.length;
    await browser.open({ ...spec, timezone: "Europe/London" }, async (tab) => `sid-${tab.targetId}`);
    const replayed = calls.slice(before);
    assert.equal(
      replayed.some((c) => c.method === "Emulation.setTimezoneOverride" && c.params.timezoneId === "Europe/London"),
      true,
    );
    assert.equal(replayed.some((c) => c.method === "Emulation.setDeviceMetricsOverride"), true);
    await browser.close(PROFILE_A);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("ProfileBrowser surfaces cookie save and wipe failures and unisolated downloads", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const { cdp, contextCookies } = createMockCDP();
    const failingStore = {
      directory: join(dir, "cookies"),
      load: async () => [],
      save: async () => {
        throw new Error("disk full");
      },
    };
    const browser = new ProfileBrowser(cdp, failingStore, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (tab) => `sid-${tab.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    contextCookies.set(entry.browserContextId, [
      { name: "sid", value: "x", domain: "example.com", path: "/", secure: true },
      { name: "embed", value: "y", domain: "example.com", path: "/", secure: true, partitionKeyOpaque: true },
    ]);
    await assert.rejects(() => browser.close(PROFILE_A), /Cookie 保存失败/);
    assert.equal(browser.cookieSaveErrors.has(PROFILE_A), true);
    // The profile is closed and untracked, but list() must still surface
    // the save failure (e.g. last tab closed by the user, rejection
    // discarded by the targetDestroyed handler) without reopening it.
    assert.equal(browser.profiles.has(PROFILE_A), false);
    const errorOnly = browser.list(null, "").find((item) => item.id === PROFILE_A);
    assert.equal(errorOnly?.running, false);
    assert.match(errorOnly?.cookie_save_error || "", /Cookie 保存失败/);
    assert.equal(entry.droppedPartitionedCookies, 1);

    // Wipe failure must throw instead of reporting a successful rotation.
    writeFileSync(join(dir, "blocker"), "x");
    const blocked = new ProfileBrowser(cdp, { directory: join(dir, "blocker", "nested"), load: async () => [], save: async () => {} });
    await assert.rejects(() => blocked.rotate(PROFILE_A));

    // Download isolation failure is marked, not hidden.
    const cookieStore = new AccountLoginCookies(join(dir, "cookies2"));
    const downloads = new ProfileBrowser(cdp, cookieStore, {
      downloadBase: join(dir, "blocker", "downloads"),
      navigateWait: 5,
    });
    const opened = await downloads.open(
      { id: PROFILE_B, startup_urls: ["https://example.com/"] },
      async (tab) => `sid-${tab.targetId}`,
    );
    assert.equal(opened.downloads_isolated, false);
    assert.equal(opened.downloads_denied, true);
    assert.equal(downloads.list(null, "")[0].downloads_isolated, false);
    assert.equal(downloads.list(null, "")[0].downloads_denied, true);
    await downloads.close(PROFILE_B);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("rotate/remove fail closed when context dispose and tab close both fail, then retry succeeds", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const downloadBase = join(dir, "downloads");
    const { cdp, liveTargets, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { downloadBase, navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    await browser.open({ id: PROFILE_B, startup_urls: ["https://example.com/"] }, activate);
    writeFileSync(join(dir, "cookies", PROFILE_A), "old-identity");

    // Both the context dispose and every tab close fail: the old window may
    // still be running, so rotate must refuse, keep tracking it, and leave
    // the old cookie jar and the other profile untouched.
    faults.dispose = true;
    faults.closeTarget = true;
    await assert.rejects(() => browser.rotate(PROFILE_A), /关闭失败/);
    assert.equal(browser.profiles.has(PROFILE_A), true);
    assert.equal(browser.contexts.has(browser.profiles.get(PROFILE_A).browserContextId), true);
    assert.equal(browser.profiles.get(PROFILE_A).targets.size, 1);
    assert.equal(existsSync(join(dir, "cookies", PROFILE_A)), true);
    assert.equal(browser.profiles.has(PROFILE_B), true);
    assert.equal(browser.list(null, "").find((i) => i.id === PROFILE_B).tab_count, 1);

    // Remove is held to the same bar while the window cannot be confirmed gone.
    await assert.rejects(() => browser.remove(PROFILE_A), /关闭失败/);
    assert.equal(existsSync(join(downloadBase, "profile-" + PROFILE_A)), true);

    // Fault cleared: retrying rotate now confirms closure and wipes identity.
    faults.dispose = false;
    faults.closeTarget = false;
    await browser.rotate(PROFILE_A);
    assert.equal(browser.profiles.has(PROFILE_A), false);
    assert.equal(existsSync(join(dir, "cookies", PROFILE_A)), false);
    assert.equal(browser.profiles.has(PROFILE_B), true);

    // Dispose failing alone is fine when tab close succeeds and getTargets
    // confirms no target of the profile remains.
    faults.dispose = true;
    await browser.close(PROFILE_B);
    assert.equal(browser.profiles.has(PROFILE_B), false);
    assert.equal(liveTargets.size, 0);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("download isolation failure denies downloads, and aborting startup when deny also fails", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    writeFileSync(join(dir, "blocker"), "x");
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, calls, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, {
      downloadBase: join(dir, "blocker", "downloads"),
      navigateWait: 5,
    });
    const activate = async (tab) => `sid-${tab.targetId}`;

    // Isolation fails (mkdir under a file) but deny succeeds: profile opens
    // with downloads denied for its context, never the shared directory.
    const opened = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    assert.equal(opened.downloads_isolated, false);
    assert.equal(opened.downloads_denied, true);
    const entry = browser.profiles.get(PROFILE_A);
    assert.equal(
      calls.some(
        (c) =>
          c.method === "Browser.setDownloadBehavior" &&
          c.params.behavior === "deny" &&
          c.params.browserContextId === entry.browserContextId,
      ),
      true,
    );
    await browser.close(PROFILE_A);

    // Isolation and deny both fail: startup must abort before any tab is
    // created, the context is disposed, and nothing stays registered.
    faults.denyDownloads = true;
    const targetsBefore = calls.filter((c) => c.method === "Target.createTarget").length;
    await assert.rejects(
      () => browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate),
      /未能打开/,
    );
    assert.equal(browser.profiles.has(PROFILE_A), false);
    assert.equal(calls.filter((c) => c.method === "Target.createTarget").length, targetsBefore);
    assert.equal(calls.some((c) => c.method === "Target.disposeBrowserContext"), true);

    // Another profile with a working download directory is unaffected.
    faults.denyDownloads = false;
    const healthy = new ProfileBrowser(cdp, cookieStore, {
      downloadBase: join(dir, "downloads"),
      navigateWait: 5,
    });
    const openedB = await healthy.open({ id: PROFILE_B, startup_urls: ["https://example.com/"] }, activate);
    assert.equal(openedB.downloads_isolated, true);
    assert.equal(openedB.downloads_denied, false);
    await healthy.close(PROFILE_B);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("in-flight cookie persist cannot resurrect a rotated identity", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    let releaseSave;
    let saveCalls = 0;
    const store = {
      directory: join(dir, "cookies"),
      load: async () => [],
      save: async (id) => {
        saveCalls++;
        if (saveCalls === 1) await new Promise((resolve) => { releaseSave = resolve; });
        const { mkdirSync, writeFileSync } = await import("node:fs");
        mkdirSync(join(dir, "cookies"), { recursive: true });
        writeFileSync(join(dir, "cookies", id), "old-identity");
      },
    };
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, store, { navigateWait: 5 });
    const opened = await browser.open(
      { id: PROFILE_A, startup_urls: ["https://example.com/", "https://example.org/"] },
      async (tab) => `sid-${tab.targetId}`,
    );
    const entry = browser.profiles.get(PROFILE_A);
    const [tab1] = [...entry.targets];
    const closing = browser.targetClosed(tab1); // persist starts, save hangs
    await new Promise((resolve) => setTimeout(resolve, 20));
    const rotating = browser.rotate(PROFILE_A);
    await new Promise((resolve) => setTimeout(resolve, 20));
    releaseSave();
    await closing;
    await rotating;
    assert.equal(existsSync(join(dir, "cookies", PROFILE_A)), false, "rotated cookie file must not resurrect");
    assert.equal(browser.profiles.has(PROFILE_A), false);
    assert.equal(opened.tab_count, 2);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("stale cookie save error clears on reopen and rotate; open reports it", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    let failSave = true;
    const store = {
      directory: join(dir, "cookies"),
      load: async () => [],
      save: async () => { if (failSave) throw new Error("disk full"); },
    };
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, store, { navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    await assert.rejects(() => browser.close(PROFILE_A), /Cookie 保存失败/);
    assert.equal(browser.list(null, "")[0].cookie_save_error.length > 0, true);
    failSave = false;
    const reopened = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    assert.equal(reopened.cookie_save_error, "");
    assert.equal(browser.list(null, "").find((i) => i.id === PROFILE_A).cookie_save_error, "");
    await browser.close(PROFILE_A);
    // Rotate also clears a stale error record.
    failSave = true;
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    await assert.rejects(() => browser.close(PROFILE_A), /Cookie 保存失败/);
    failSave = false;
    await browser.rotate(PROFILE_A);
    assert.equal(browser.list(null, "").some((i) => i.id === PROFILE_A), false);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("close confirms closure despite an untracked tab in the context", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, liveTargets, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (tab) => `sid-${tab.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    liveTargets.set("target-untracked", entry.browserContextId);
    faults.dispose = true; // dispose fails; tab close + verification must still finish
    await browser.rotate(PROFILE_A);
    assert.equal(browser.profiles.has(PROFILE_A), false);
    assert.equal(liveTargets.size, 0);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("reuse falls back to a fresh window when the tracked tab is dead", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, calls, liveTargets } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (tab) => `sid-${tab.targetId}`);
    liveTargets.clear(); // old window confirmed gone
    let firstReuse = true;
    const reopened = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (tab) => {
      if (tab.reuse && firstReuse) { firstReuse = false; throw new Error("tab gone"); }
      return `sid-${tab.targetId}`;
    });
    assert.equal(reopened.running, true);
    assert.equal(reopened.reused, undefined);
    assert.equal(calls.filter((c) => c.method === "Target.createBrowserContext").length, 2);
    await browser.close(PROFILE_A);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("activation timeout with live window keeps profile, never rebuilds", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, calls } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (tab) => `sid-${tab.targetId}`);
    await assert.rejects(
      () => browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (tab) => {
        if (tab.reuse) throw new Error("activate timeout");
        return `sid-${tab.targetId}`;
      }),
      /激活失败|仍在运行/,
    );
    assert.equal(browser.profiles.has(PROFILE_A), true, "live profile must be retained");
    assert.equal(calls.filter((c) => c.method === "Target.createBrowserContext").length, 1, "no rebuild");
    assert.equal(calls.filter((c) => c.method === "Target.disposeBrowserContext").length, 0, "no dispose");
    // Retry with a working activation reuses the same window.
    const again = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (tab) => `sid-${tab.targetId}`);
    assert.equal(again.reused, true);
    await browser.close(PROFILE_A);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("reuse activates a live tab when the last tracked tab died unnoticed", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, calls, liveTargets } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    const opened = await browser.open(
      { id: PROFILE_A, startup_urls: ["https://example.com/", "https://example.org/"] },
      async (tab) => `sid-${tab.targetId}`,
    );
    const [liveTab, deadTab] = [...browser.profiles.get(PROFILE_A).targets];
    // Last tracked tab is gone but its destroy notice never arrived; the
    // other tab is still alive in the same context.
    liveTargets.delete(deadTab);
    const reused = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (tab) => {
      if (tab.targetId === deadTab) throw new Error("tab gone");
      return `sid-${tab.targetId}`;
    });
    assert.equal(reused.reused, true);
    assert.equal(reused.tab_id, liveTab);
    assert.equal(reused.tab_count, 1, "dead tab pruned from tracking");
    assert.equal(browser.profiles.get(PROFILE_A).targets.has(deadTab), false);
    assert.equal(calls.filter((c) => c.method === "Target.createBrowserContext").length, 1, "no rebuild");
    assert.equal(opened.running, true);
    await browser.close(PROFILE_A);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("shutdown waits for in-flight cookie persist before closing", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    let releaseSave; let saves = 0;
    const store = {
      directory: join(dir, "cookies"),
      load: async () => [],
      save: async () => { saves++; if (saves === 1) await new Promise((r) => { releaseSave = r; }); },
    };
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, store, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/", "https://example.org/"] }, async (tab) => `sid-${tab.targetId}`);
    const [tab1] = [...browser.profiles.get(PROFILE_A).targets];
    const closing = browser.targetClosed(tab1);
    await new Promise((r) => setTimeout(r, 20));
    let shutdownDone = false;
    const shutting = browser.shutdown().then(() => { shutdownDone = true; });
    await new Promise((r) => setTimeout(r, 30));
    assert.equal(shutdownDone, false, "shutdown must wait for background write");
    releaseSave();
    await closing; await shutting;
    assert.equal(browser.profiles.has(PROFILE_A), false);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("shutdown is terminal: opens and rotates started after it begins cannot resurrect a profile", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    let releaseSave; let saves = 0;
    const store = {
      directory: join(dir, "cookies"),
      load: async () => [],
      save: async () => { saves++; if (saves === 1) await new Promise((r) => { releaseSave = r; }); },
    };
    const { cdp, calls } = createMockCDP();
    const browser = new ProfileBrowser(cdp, store, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (tab) => `sid-${tab.targetId}`);
    // Shutdown begins and blocks persisting A's cookies on close.
    const shutting = browser.shutdown();
    await new Promise((r) => setTimeout(r, 20));
    // A request that was queued behind other work (e.g. an HTTP mutation
    // still pending when SIGTERM arrived) must not reopen a profile that
    // shutdown will never close or persist.
    await assert.rejects(
      () => browser.open({ id: PROFILE_B, startup_urls: ["https://example.com/"] }, async (tab) => `sid-${tab.targetId}`),
      /退出/,
    );
    await assert.rejects(() => browser.rotate(PROFILE_A), /退出/);
    releaseSave();
    await shutting;
    assert.equal(browser.profiles.size, 0, "no profile left running after shutdown");
    assert.equal(calls.filter((c) => c.method === "Target.createBrowserContext").length, 1, "no new context after shutdown began");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("region override failure is surfaced instead of silently claiming the configured timezone", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    const spec = {
      id: PROFILE_A,
      timezone: "America/New_York",
      browser_language: "en-US",
      startup_urls: ["https://example.com/"],
    };
    // The timezone override is rejected (e.g. CDP timeout / detached
    // session): the profile still opens, but it must not report the
    // configured timezone as if it were in effect.
    faults.timezoneOverride = true;
    const opened = await browser.open(spec, activate);
    assert.match(opened.session_override_error || "", /时区/);
    const listed = browser.list(null, "").find((item) => item.id === PROFILE_A);
    assert.match(listed.session_override_error || "", /时区/);
    // A later successful replay on reuse clears the error.
    faults.timezoneOverride = false;
    const reused = await browser.open(spec, activate);
    assert.equal(reused.reused, true);
    assert.equal(reused.session_override_error, "");
    assert.equal(browser.list(null, "").find((item) => item.id === PROFILE_A).session_override_error, "");
    await browser.close(PROFILE_A);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("reuse pruning a silently dead tab also clears its stale region override error", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, faults, liveTargets } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    const spec = {
      id: PROFILE_A,
      timezone: "America/New_York",
      startup_urls: ["https://example.com/", "https://example.org/"],
    };
    // Both tabs fail the timezone override at open, so both carry an error.
    faults.timezoneOverride = true;
    const opened = await browser.open(spec, activate);
    assert.match(opened.session_override_error || "", /时区/);
    const [liveTab, deadTab] = [...browser.profiles.get(PROFILE_A).targets];
    // The last tab dies without its destroy notice reaching us, so
    // targetClosed() never clears its override error.
    liveTargets.delete(deadTab);
    faults.timezoneOverride = false;
    // Reuse prunes the dead tab and replays overrides successfully on the
    // live one: no tab is left with a failed override, so the warning
    // must not stick forever from the dead tab's record.
    const reused = await browser.open(spec, activate);
    assert.equal(reused.reused, true);
    assert.equal(reused.tab_id, liveTab);
    assert.equal(reused.session_override_error, "");
    assert.equal(browser.list(null, "").find((item) => item.id === PROFILE_A).session_override_error, "");
    await browser.close(PROFILE_A);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("startup navigation failure (Page.navigate errorText) is surfaced instead of reporting a clean open", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 50 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    const spec = { id: PROFILE_A, startup_urls: ["https://example.com/"] };
    // CDP resolves Page.navigate with errorText when the page fails to
    // load (dead route proxy, DNS failure): the tab sits on an error page,
    // so open/list must say so instead of reporting a clean success.
    faults.navigateErrorText = true;
    const opened = await browser.open(spec, activate);
    assert.equal(opened.running, true);
    assert.match(opened.navigation_error || "", /启动页面未能打开/);
    assert.match(opened.navigation_error || "", /ERR_NAME_NOT_RESOLVED/);
    const listed = browser.list(null, "").find((item) => item.id === PROFILE_A);
    assert.match(listed.navigation_error || "", /启动页面未能打开/);
    // The live window is kept for the user to retry from; reuse still
    // reports the failed startup page rather than clearing it silently.
    const reused = await browser.open(spec, activate);
    assert.equal(reused.reused, true);
    assert.match(reused.navigation_error || "", /启动页面未能打开/);
    await browser.close(PROFILE_A);
    assert.equal(browser.list(null, "").some((item) => item.id === PROFILE_A), false);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("startup navigation CDP rejection is surfaced, not fatal to the whole profile", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, faults, liveTargets } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 50 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    const spec = { id: PROFILE_A, startup_urls: ["https://example.com/"] };
    // Page.navigate can also reject outright (CDP timeout, session hiccup)
    // before the wait elapses. That must behave like the errorText case:
    // keep the live window and report navigation_error, instead of tearing
    // the whole profile down (closeLocked with persistCookies:false) and
    // reporting a generic open failure.
    faults.navigateReject = true;
    const opened = await browser.open(spec, activate);
    assert.equal(opened.running, true);
    assert.match(opened.navigation_error || "", /启动页面未能打开/);
    assert.equal(browser.profiles.has(PROFILE_A), true);
    assert.equal(liveTargets.size, 1);
    const listed = browser.list(null, "").find((item) => item.id === PROFILE_A);
    assert.match(listed.navigation_error || "", /启动页面未能打开/);
    await browser.close(PROFILE_A);
    assert.equal(browser.profiles.has(PROFILE_A), false);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("reuse with cleared region settings clears the tab's stale overrides", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, calls, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    await browser.open(
      {
        id: PROFILE_A,
        timezone: "America/New_York",
        browser_language: "en-US",
        viewport: { width: 1366, height: 768, scale: 1 },
        startup_urls: ["https://example.com/"],
      },
      activate,
    );
    // The user clears the profile's timezone/language/viewport (the host
    // sends empty values) and reopens: reuse replays settings on the live
    // tab, so it must clear the old overrides instead of leaving the tab
    // spoofed while list() reports no configured region.
    const before = calls.length;
    const reused = await browser.open(
      { id: PROFILE_A, timezone: "", browser_language: "", locale: "", viewport: null, startup_urls: ["https://example.com/"] },
      activate,
    );
    assert.equal(reused.reused, true);
    const replayed = calls.slice(before);
    assert.equal(
      replayed.some((c) => c.method === "Emulation.setTimezoneOverride" && c.params.timezoneId === ""),
      true,
      "cleared timezone must clear the override",
    );
    assert.equal(
      replayed.some((c) => c.method === "Emulation.setLocaleOverride" && c.params.locale === ""),
      true,
      "cleared language must clear the override",
    );
    assert.equal(
      replayed.some((c) => c.method === "Emulation.clearDeviceMetricsOverride"),
      true,
      "cleared viewport must clear the override",
    );
    assert.equal(reused.session_override_error, "");
    const listed = browser.list(null, "").find((item) => item.id === PROFILE_A);
    assert.equal(listed.timezone, "");
    assert.equal(listed.language, "");
    // If clearing itself is rejected, the stale override may still be in
    // effect: surface it like any other override failure.
    await browser.open(
      { id: PROFILE_A, timezone: "America/New_York", startup_urls: ["https://example.com/"] },
      activate,
    );
    faults.timezoneOverride = true;
    const failedClear = await browser.open(
      { id: PROFILE_A, timezone: "", startup_urls: ["https://example.com/"] },
      activate,
    );
    assert.match(failedClear.session_override_error || "", /时区/);
    await browser.close(PROFILE_A);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("reuse replays updated region settings to every live tab, not just the activated one", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, calls, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    await browser.open(
      {
        id: PROFILE_A,
        timezone: "America/New_York",
        browser_language: "en-US",
        startup_urls: ["https://example.com/", "https://example.org/"],
      },
      activate,
    );
    const tabIds = [...browser.profiles.get(PROFILE_A).targets];
    assert.equal(tabIds.length, 2);
    // Settings change and the profile is reopened: reuse activates one
    // tab, but the other live tab must not keep the old timezone/locale
    // while list() reports the new ones.
    const before = calls.length;
    const reused = await browser.open(
      { id: PROFILE_A, timezone: "Europe/London", browser_language: "en-GB", startup_urls: ["https://example.com/"] },
      activate,
    );
    assert.equal(reused.reused, true);
    const replayed = calls.slice(before);
    for (const tabId of tabIds) {
      assert.equal(
        replayed.some(
          (c) =>
            c.method === "Emulation.setTimezoneOverride" &&
            c.params.timezoneId === "Europe/London" &&
            c.sessionId === `sid-${tabId}`,
        ),
        true,
        `tab ${tabId} must receive the updated timezone`,
      );
      assert.equal(
        replayed.some(
          (c) =>
            c.method === "Emulation.setLocaleOverride" &&
            c.params.locale === "en-GB" &&
            c.sessionId === `sid-${tabId}`,
        ),
        true,
        `tab ${tabId} must receive the updated locale`,
      );
    }
    assert.equal(reused.session_override_error, "");

    await browser.close(PROFILE_A);

    // If one background tab cannot be reached for the replay, reuse still
    // succeeds on the activated tab but the stale tab is surfaced instead
    // of silently keeping the previous region.
    await browser.open(
      {
        id: PROFILE_B,
        timezone: "America/New_York",
        startup_urls: ["https://example.com/", "https://example.org/"],
      },
      activate,
    );
    const bTabIds = [...browser.profiles.get(PROFILE_B).targets];
    faults.failAttachFor = bTabIds[0]; // background tab; reuse activates the last one
    const again = await browser.open(
      { id: PROFILE_B, timezone: "Asia/Tokyo", startup_urls: ["https://example.com/"] },
      activate,
    );
    assert.equal(again.reused, true);
    assert.match(again.session_override_error || "", /区域设置未生效/);
    await browser.close(PROFILE_B);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("failed reuse activation with changed region settings surfaces that tabs still run the old region", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    await browser.open(
      { id: PROFILE_A, timezone: "America/New_York", browser_language: "en-US", startup_urls: ["https://example.com/"] },
      async (tab) => `sid-${tab.targetId}`,
    );
    // Settings changed, but activation fails while the window is still
    // alive: the live tab keeps the old timezone/locale, so list() must
    // not report the new region as if it were applied.
    await assert.rejects(
      () => browser.open(
        { id: PROFILE_A, timezone: "Europe/Paris", browser_language: "fr-FR", startup_urls: ["https://example.com/"] },
        async (tab) => {
          if (tab.reuse) throw new Error("activate timeout");
          return `sid-${tab.targetId}`;
        },
      ),
      /激活失败|仍在运行/,
    );
    const listed = browser.list().find((item) => item.id === PROFILE_A);
    assert.equal(listed.timezone, "Europe/Paris");
    assert.match(listed.session_override_error || "", /区域设置未生效/, "stale region on live tab must be surfaced");
    // A successful retry replays the new settings and clears the warning.
    const reused = await browser.open(
      { id: PROFILE_A, timezone: "Europe/Paris", browser_language: "fr-FR", startup_urls: ["https://example.com/"] },
      async (tab) => `sid-${tab.targetId}`,
    );
    assert.equal(reused.reused, true);
    assert.equal(reused.session_override_error, "");
    assert.equal(browser.list().find((item) => item.id === PROFILE_A).session_override_error, "");
    await browser.close(PROFILE_A);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("concurrent region replays on one tab cannot let a stale failure overwrite a later success", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp: baseCdp } = createMockCDP();
    // The first replay's timezone call hangs and then rejects (a dying
    // session); a second replay on a fresh session succeeds meanwhile.
    // applySession is reached concurrently in production: the agent
    // applies overrides when it attaches to a tab, while profile reuse
    // replays updated settings to the same tab.
    let releaseStale;
    const staleGate = new Promise((resolve) => { releaseStale = resolve; });
    const cdp = async (method, params, sessionId, timeout) => {
      if (method === "Emulation.setTimezoneOverride" && sessionId === "sid-stale") {
        await staleGate;
        throw new Error("setTimezoneOverride failed (simulated stale session)");
      }
      return baseCdp(method, params, sessionId, timeout);
    };
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    const opened = await browser.open(
      { id: PROFILE_A, timezone: "America/New_York", browser_language: "en-US", startup_urls: ["https://example.com/"] },
      async (tab) => `sid-${tab.targetId}`,
    );
    const stale = browser.applySession(opened.tab_id, "sid-stale");
    const fresh = browser.applySession(opened.tab_id, "sid-fresh");
    // Give the fresh replay every chance to finish first, then let the
    // stale one fail. Its late failure must not stick as a warning once
    // the newer replay has applied the region successfully.
    await new Promise((resolve) => setTimeout(resolve, 20));
    releaseStale();
    await Promise.all([stale, fresh]);
    assert.equal(
      browser.list().find((item) => item.id === PROFILE_A).session_override_error,
      "",
      "stale replay failure must not overwrite the later successful replay",
    );
    await browser.close(PROFILE_A);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("malformed CDP responses fail closed instead of confirming closure or opening unisolated", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, liveTargets, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    writeFileSync(join(dir, "cookies", PROFILE_A), "old-identity");

    // Dispose fails and the verification query returns a truncated
    // response (no targetInfos): absence of data is not proof the old
    // window is gone, so rotate must refuse and keep tracking it instead
    // of wiping the identity while the window may still be running.
    faults.dispose = true;
    faults.malformedGetTargets = true;
    await assert.rejects(() => browser.rotate(PROFILE_A), /关闭失败/);
    assert.equal(browser.profiles.has(PROFILE_A), true, "profile stays tracked");
    assert.equal(existsSync(join(dir, "cookies", PROFILE_A)), true, "identity not wiped");
    assert.equal(liveTargets.size, 1, "window was never confirmed closed");

    // Verification data healthy again: retry confirms closure and rotates.
    faults.malformedGetTargets = false;
    faults.dispose = false;
    await browser.rotate(PROFILE_A);
    assert.equal(browser.profiles.has(PROFILE_A), false);
    assert.equal(existsSync(join(dir, "cookies", PROFILE_A)), false);

    // A createBrowserContext response without an id must abort startup:
    // continuing would open the tab in the default (unisolated) context
    // while reporting an isolated profile.
    faults.malformedContext = true;
    await assert.rejects(
      () => browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate),
      /未能打开/,
    );
    assert.equal(browser.profiles.has(PROFILE_A), false);
    faults.malformedContext = false;

    // A createTarget response without an id must abort startup instead
    // of reporting a phantom tab as running.
    faults.malformedTarget = true;
    await assert.rejects(
      () => browser.open({ id: PROFILE_B, startup_urls: ["https://example.com/"] }, activate),
      /未能打开/,
    );
    assert.equal(browser.profiles.has(PROFILE_B), false);
    assert.equal(browser.contexts.size, 0, "no context left registered");
    assert.equal(browser.targets.size, 0, "no phantom target left registered");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("download isolation refuses a symlinked profile directory and tightens existing permissions", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const downloadBase = join(dir, "downloads");
    const shared = join(dir, "shared");
    mkdirSync(shared, { recursive: true });
    mkdirSync(downloadBase, { recursive: true });
    // A pre-planted symlink at the profile download path must not let
    // downloads escape the isolated directory while reporting isolated.
    symlinkSync(shared, join(downloadBase, "profile-" + PROFILE_A));
    const { cdp, calls } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { downloadBase, navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (tab) => `sid-${tab.targetId}`);
    assert.equal(opened.downloads_isolated, false);
    assert.equal(opened.downloads_denied, true);
    assert.equal(calls.some((c) => c.method === "Browser.setDownloadBehavior" && c.params.behavior === "allowAndName"), false);
    await browser.close(PROFILE_A);

    // An existing real directory with loose permissions is tightened.
    const loose = join(downloadBase, "profile-" + PROFILE_B);
    mkdirSync(loose, { recursive: true });
    chmodSync(loose, 0o777);
    const openedB = await browser.open({ id: PROFILE_B, startup_urls: ["https://example.com/"] }, async (tab) => `sid-${tab.targetId}`);
    assert.equal(openedB.downloads_isolated, true);
    assert.equal(statSync(loose).mode & 0o777, 0o700);
    await browser.close(PROFILE_B);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("team audit: malformed cookie/target/navigate replies and duplicate context fail closed", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, contextCookies, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    const opened = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    const entry = browser.profiles.get(PROFILE_A);
    contextCookies.set(entry.browserContextId, [
      { name: "sid", value: "keep", domain: "example.com", path: "/", secure: true },
    ]);
    // Malformed getCookies must not overwrite the saved jar with [].
    await cookieStore.save(PROFILE_A, [{ name: "old", value: "1", url: "https://example.com/", path: "/", secure: true }]);
    faults.malformedGetCookies = true;
    await assert.rejects(() => browser.close(PROFILE_A), /Cookie 保存失败/);
    assert.equal((await cookieStore.load(PROFILE_A)).length, 1);
    faults.malformedGetCookies = false;

    // targetInfos with malformed elements is not proof the window is gone.
    const reopened = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    faults.dispose = true;
    faults.malformedTargetInfoElement = true;
    await assert.rejects(() => browser.rotate(PROFILE_A), /关闭失败/);
    assert.equal(browser.profiles.has(PROFILE_A), true);
    faults.dispose = false;
    faults.malformedTargetInfoElement = false;
    await browser.close(PROFILE_A);

    // Duplicate browserContextId must abort the second profile, not share.
    const first = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    faults.duplicateContext = true;
    await assert.rejects(
      () => browser.open({ id: PROFILE_B, startup_urls: ["https://example.com/"] }, activate),
      /未能打开/,
    );
    faults.duplicateContext = false;
    assert.equal(browser.profiles.has(PROFILE_A), true);
    assert.equal(browser.profiles.has(PROFILE_B), false);
    await browser.close(PROFILE_A);

    // Malformed Page.navigate (no frameId) surfaces navigation_error.
    faults.navigateMalformed = true;
    const nav = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    assert.match(nav.navigation_error, /启动页面未能打开/);
    faults.navigateMalformed = false;
    await browser.close(PROFILE_A);
    assert.ok(opened.tab_id && reopened.tab_id && first.tab_id);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("team audit: download base symlink and reuse swap are re-verified; tab opener cannot steal foreign tab", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const shared = join(dir, "shared");
    mkdirSync(shared, { recursive: true });
    const downloadBase = join(dir, "downloads");
    symlinkSync(shared, downloadBase);
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { downloadBase, navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    const opened = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    assert.equal(opened.downloads_isolated, false);
    assert.equal(opened.downloads_denied, true);
    await browser.close(PROFILE_A);

    // Real base: open isolated, swap leaf for symlink, reuse must deny.
    rmSync(downloadBase, { force: true });
    mkdirSync(downloadBase, { recursive: true });
    const ok = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    assert.equal(ok.downloads_isolated, true);
    const leaf = join(downloadBase, "profile-" + PROFILE_A);
    rmSync(leaf, { recursive: true, force: true });
    symlinkSync(shared, leaf);
    const reused = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    assert.equal(reused.downloads_isolated, false);
    assert.equal(reused.downloads_denied, true);

    // A tab physically in another context must not be adopted via opener.
    const entryA = browser.profiles.get(PROFILE_A);
    const foreign = browser.tab({ targetId: "foreign-1", browserContextId: "ctx-other", openerId: ok.tab_id, type: "page" });
    assert.equal(foreign.profileId, undefined);
    assert.equal(entryA.targets.has("foreign-1"), false);

    // list() must not surface a dead tab's stale override error.
    entryA.overrideErrors.set("dead-tab", "stale warning");
    const all = new Map([[ok.tab_id, { url: "https://example.com/" }]]);
    const item = browser.list(all).find((i) => i.id === PROFILE_A);
    assert.equal(item.session_override_error, "");
    await browser.close(PROFILE_A);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("wave2: destroyed tab cannot resurrect, replay session detaches, shutdown reports failures, nav warning retries", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, calls, faults, liveTargets } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { downloadBase: join(dir, "dl"), navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;

    // Navigation failure then reuse retry re-navigates and clears warning.
    faults.navigateErrorText = true;
    const opened = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    assert.match(opened.navigation_error, /启动页面未能打开/);
    faults.navigateErrorText = false;
    const navBefore = calls.filter((c) => c.method === "Page.navigate").length;
    const reused = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    assert.equal(calls.filter((c) => c.method === "Page.navigate").length, navBefore + 1);
    assert.equal(reused.navigation_error, "");

    // Destroyed tab: late tab() snapshot must not resurrect it.
    const entry = browser.profiles.get(PROFILE_A);
    const popup = "popup-dead-1";
    browser.tab({ targetId: popup, browserContextId: entry.browserContextId, type: "page" });
    liveTargets.set(popup, entry.browserContextId);
    assert.equal(entry.targets.has(popup), true);
    liveTargets.delete(popup);
    await browser.targetClosed(popup);
    assert.equal(entry.targets.has(popup), false);
    const ghost = browser.tab({ targetId: popup, browserContextId: entry.browserContextId, type: "page" });
    assert.equal(entry.targets.has(popup), false);
    assert.equal(ghost.profileId, undefined);

    // Background replay failure drops cached session WITH detach.
    const bg = "bg-tab-1";
    browser.tab({ targetId: bg, browserContextId: entry.browserContextId, type: "page" });
    liveTargets.set(bg, entry.browserContextId);
    // A later tab becomes the activated one, leaving bg in background.
    browser.tab({ targetId: "fg-tab-1", browserContextId: entry.browserContextId, type: "page" });
    liveTargets.set("fg-tab-1", entry.browserContextId);
    faults.timezoneOverride = true;
    await browser.open({ id: PROFILE_A, timezone: "America/New_York", startup_urls: ["https://example.com/"] }, activate);
    faults.timezoneOverride = false;
    assert.equal(calls.some((c) => c.method === "Target.detachFromTarget" && c.params.sessionId === `sid-${bg}`), true);
    await browser.close(PROFILE_A);
    assert.equal(entry.targets.size, 0);

    // Shutdown summary: one save fails, other succeeds; failure named by id.
    const b2 = new ProfileBrowser(cdp, cookieStore, { downloadBase: join(dir, "dl2"), navigateWait: 5 });
    await b2.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    await b2.open({ id: PROFILE_B, startup_urls: ["https://example.com/"] }, activate);
    faults.malformedGetCookies = true;
    const summary = await b2.shutdown();
    faults.malformedGetCookies = false;
    assert.ok(summary && Array.isArray(summary.failures));
    assert.equal(summary.failures.length, 2);
    assert.deepEqual(summary.failures.map((f) => f.id).sort(), [PROFILE_A, PROFILE_B].sort());

    // cookieSaveErrors bounded.
    for (let i = 0; i < 200; i++) b2.cookieSaveErrors.set(String(i).padStart(24, "0"), "x");
    const b3entry = { id: PROFILE_A, browserContextId: "ctx-x", cookieSaveError: "" };
    faults.malformedGetCookies = true;
    await assert.rejects(() => b2.persistCookies(b3entry));
    faults.malformedGetCookies = false;
    assert.ok(b2.cookieSaveErrors.size <= 128, `size=${b2.cookieSaveErrors.size}`);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("wave3: strict spec types, unknown tombstone, apply coalesce, poison cookie, queue cap", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, calls, faults, liveTargets, contextCookies } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { downloadBase: join(dir, "dl"), navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    await assert.rejects(() => browser.open({ id: PROFILE_A, route: 123 }, activate), /账号出口无效/);
    await assert.rejects(() => browser.open({ id: PROFILE_A, startup_urls: "https://example.com/" }, activate), /启动页面无效/);
    const opened = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    const entry = browser.profiles.get(PROFILE_A);
    // Unknown destroyed id gets tombstoned; late snapshot cannot adopt.
    await browser.targetClosed("unknown-dead");
    const ghost = browser.tab({ targetId: "unknown-dead", browserContextId: entry.browserContextId, type: "page" });
    assert.equal(entry.targets.has("unknown-dead"), false);
    assert.equal(ghost.profileId, undefined);
    // Empty-context opener fallback must not adopt foreign tab.
    const foreign = browser.tab({ targetId: "foreign-empty", browserContextId: "", openerId: opened.tab_id, type: "page" });
    assert.equal(entry.targets.has("foreign-empty"), false);
    assert.equal(foreign.profileId, undefined);
    // Poison cookie domain fails save instead of storing evil host.
    contextCookies.set(entry.browserContextId, [{ name: "x", value: "1", domain: "example.com@evil.example", secure: true }]);
    await assert.rejects(() => browser.persistCookies(entry));
    assert.match(entry.cookieSaveError, /Cookie 保存失败/);
    contextCookies.set(entry.browserContextId, []);
    // Apply coalesce: 50 concurrent replays -> at most 2 rounds x3 CDP.
    const before = calls.filter((c) => c.method.startsWith("Emulation.")).length;
    await Promise.all(Array.from({ length: 50 }, () => browser.applySession(opened.tab_id, `sid-${opened.tab_id}`)));
    const rounds = calls.filter((c) => c.method.startsWith("Emulation.")).length - before;
    assert.ok(rounds <= 6, `emulation calls=${rounds}`);
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave4: reuse adoption guards, error-code bound, remove symlink base", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, faults, liveTargets } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { downloadBase: join(dir, "dl"), navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    const a = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    const b = await browser.open({ id: PROFILE_B, startup_urls: ["https://example.com/"] }, activate);
    const entryA = browser.profiles.get(PROFILE_A);
    // Stale snapshot: tombstoned popup + B's tab reported inside A's context.
    await browser.targetClosed("dead-popup");
    liveTargets.set("dead-popup", entryA.browserContextId);
    liveTargets.set(b.tab_id, entryA.browserContextId);
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    assert.equal(entryA.targets.has("dead-popup"), false);
    assert.equal(entryA.targets.has(b.tab_id), false);
    assert.equal(browser.targets.get(b.tab_id).id, PROFILE_B);
    liveTargets.delete("dead-popup");
    // cookieSaveErrorCodes bounded with errors.
    faults.malformedGetCookies = true;
    for (let i = 0; i < 200; i++) {
      const id = String(i).padStart(24, "0");
      await assert.rejects(() => browser.persistCookies({ id, browserContextId: "ctx-x", cookieSaveError: "" }));
    }
    faults.malformedGetCookies = false;
    assert.ok(browser.cookieSaveErrorCodes.size <= 128, `codes=${browser.cookieSaveErrorCodes.size}`);
    // Restore the truthful context for B's tab before closing: a page
    // genuinely reported inside A's context but owned by B now blocks
    // close fail-closed (wave26), it is not dispose-killed.
    liveTargets.set(b.tab_id, browser.profiles.get(PROFILE_B).browserContextId);
    await browser.close(PROFILE_A); await browser.close(PROFILE_B);
    // remove() must not traverse symlinked download base.
    const victim = join(dir, "victim"); mkdirSync(join(victim, "profile-" + PROFILE_A), { recursive: true });
    writeFileSync(join(victim, "profile-" + PROFILE_A, "keep.txt"), "keep");
    const linkBase = join(dir, "linkbase"); symlinkSync(victim, linkBase);
    const b2 = new ProfileBrowser(cdp, cookieStore, { downloadBase: linkBase, navigateWait: 5 });
    await assert.rejects(() => b2.remove(PROFILE_A));
    assert.equal(existsSync(join(victim, "profile-" + PROFILE_A, "keep.txt")), true);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave5: active_url sanitize, remove precheck, reuse evict, stale code, navTokens", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, faults, liveTargets } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { downloadBase: join(dir, "dl"), navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    const a = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    const b = await browser.open({ id: PROFILE_B, startup_urls: ["https://example.com/"] }, activate);
    const entryA = browser.profiles.get(PROFILE_A);
    // data:/oversized active_url must not poison host list validation.
    const all = new Map([[a.tab_id, { url: "data:text/html,hi" }], [b.tab_id, { url: "https://example.com/" }]]);
    assert.equal(browser.list(all, a.tab_id).find((x) => x.id === PROFILE_A).active_url, "");
    all.set(a.tab_id, { url: "https://example.com/" + "x".repeat(5000) });
    assert.equal(browser.list(all, a.tab_id).find((x) => x.id === PROFILE_A).active_url, "");
    // Pre-polluted tombstone/foreign tabs are evicted on reuse, not retained.
    await browser.targetClosed("dead-2");
    entryA.targets.add("dead-2"); entryA.targets.add(b.tab_id);
    liveTargets.set("dead-2", entryA.browserContextId);
    liveTargets.set(b.tab_id, entryA.browserContextId);
    const reused = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    assert.equal(entryA.targets.has("dead-2"), false);
    assert.equal(entryA.targets.has(b.tab_id), false);
    assert.equal("cookie_save_error_code" in reused, true);
    liveTargets.delete("dead-2");
    // Stale ENOSPC code cleared by later codeless failure.
    const fake = { id: PROFILE_B, browserContextId: "ctx-x", cookieSaveError: "", cookieSaveErrorCode: "" };
    browser.cookieSaveErrorCodes.set(PROFILE_B, "ENOSPC");
    faults.malformedGetCookies = true;
    await assert.rejects(() => browser.persistCookies(fake));
    faults.malformedGetCookies = false;
    assert.equal(browser.cookieSaveErrorCodes.has(PROFILE_B), false);
    // navTokens pruned on targetClosed.
    entryA.navTokens = new Map([[a.tab_id, 3]]);
    await browser.close(PROFILE_B);
    await browser.targetClosed(a.tab_id);
    assert.equal(entryA.navTokens?.size || 0, 0);
    // remove() symlink-base rejection happens before cookie wipe.
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    await browser.close(PROFILE_A);
    assert.equal(existsSync(join(dir, "cookies", PROFILE_A)), true);
    const victim = join(dir, "victim2"); mkdirSync(victim, { recursive: true });
    const linkBase = join(dir, "linkbase2"); symlinkSync(victim, linkBase);
    const b2 = new ProfileBrowser(cdp, cookieStore, { downloadBase: linkBase, navigateWait: 5 });
    await assert.rejects(() => b2.remove(PROFILE_A));
    assert.equal(existsSync(join(dir, "cookies", PROFILE_A)), true);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave6: route must equal id, active_url strips oauth params, orphan context retried", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, faults, liveTargets, liveContexts } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { downloadBase: join(dir, "dl"), navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    await assert.rejects(() => browser.open({ id: PROFILE_A, route: PROFILE_B, startup_urls: ["https://example.com/"] }, activate));
    const a = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    const all = new Map([[a.tab_id, { url: "https://claude.ai/oauth/callback?code=secret&x=1" }]]);
    const listed = browser.list(all, a.tab_id).find((x) => x.id === PROFILE_A);
    assert.equal(JSON.stringify(listed.active_url).includes("secret"), false);
    faults.dispose = true;
    await browser.rotate(PROFILE_A);
    faults.dispose = false;
    // orphan context from failed dispose must be tracked and retried on shutdown/open
    await browser.shutdown();
    assert.equal(liveContexts?.size ?? browser.orphanContexts.size, 0);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave9: shutdown reports orphan failure, navTokens pruned", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { downloadBase: join(dir, "dl"), navigateWait: 5 });
    const a = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (tab) => `sid-${tab.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    entry.navTokens.set(a.tab_id, 1);
    browser.tab({ targetId: "extra9", browserContextId: entry.browserContextId, type: "page", url: "https://example.com/" });
    entry.navTokens.set("extra9", 1);
    await browser.targetClosed("extra9");
    assert.equal(entry.navTokens.has("extra9"), false);
    faults.dispose = true;
    await browser.close(PROFILE_A).catch(() => {});
    const result = await browser.shutdown();
    assert.ok(result.failures.length >= 1, "orphan dispose failure must be reported");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave10: nav token monotonic, waiter overflow shares, orphan drop counted", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-profiles-test-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "cookies"));
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { downloadBase: join(dir, "dl"), navigateWait: 5 });
    const a = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (tab) => `sid-${tab.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    const t1 = entry.navTokens.get(a.tab_id);
    entry.navTokens.delete(a.tab_id);
    await browser.navigate("https://example.com/2", `sid-${a.tab_id}`, entry, a.tab_id);
    assert.ok(entry.navTokens.get(a.tab_id) > t1, "nav token must not be reused after prune");
    // Waiter overflow: many concurrent replays all settle, none profile_busy.
    const results = await Promise.allSettled(Array.from({ length: 200 }, () => browser.applySession(a.tab_id, `sid-${a.tab_id}`)));
    assert.equal(results.filter(r => r.status === "rejected").length, 0);
    // Orphan cap drops are counted and reported at shutdown.
    for (let i = 0; i < 100; i++) browser.addOrphanContext("orphan10-" + i);
    assert.ok((browser.droppedOrphans || 0) >= 36, `droppedOrphans=${browser.droppedOrphans}`);
    const result = await browser.shutdown();
    assert.ok(result.failures.some(f => /dropped|丢弃/.test(f.error)), "shutdown must report dropped orphans");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave11: concurrent duplicate context rejected without disposing victim; non-last persist throttled", async () => {
  const root = mkdtempSync(join(tmpdir(), "wave11-"));
  let loadGateResolve; const loadGate = new Promise(r => { loadGateResolve = r; });
  let loads = 0, disposed = [], saves = 0;
  const cookies = { directory: root, load: async () => { if (++loads === 1) await loadGate; return []; }, save: async () => { saves++; } };
  const cdp = async (method, params) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx-shared" };
    if (method === "Target.createTarget") return { targetId: "tab-" + Math.random() };
    if (method === "Target.disposeBrowserContext") { disposed.push(params.browserContextId); return {}; }
    if (method === "Storage.getCookies") return { cookies: [] };
    if (method === "Target.getTargets") return { targetInfos: [] };
    return {};
  };
  const browser = new ProfileBrowser(cdp, cookies, { persistThrottleMs: 60000 });
  const spec = id => ({ id, name: id, startup_urls: ["https://example.com/"] });
  const openA = browser.open(spec(PROFILE_A), async () => "sid-a");
  await new Promise(r => setTimeout(r, 20));
  const openB = browser.open(spec(PROFILE_B), async () => "sid-b").then(() => "ok", e => e);
  await new Promise(r => setTimeout(r, 20));
  loadGateResolve();
  await openA;
  const bResult = await openB;
  assert.ok(bResult instanceof Error, "concurrent duplicate must reject");
  assert.deepEqual(disposed, [], "must not dispose victim context");
  // Throttle: add tabs, close non-last repeatedly -> at most 1 immediate save.
  const entry = browser.profiles.get(PROFILE_A);
  for (let i = 0; i < 10; i++) { entry.targets.add("extra-" + i); browser.targets.set("extra-" + i, entry); }
  saves = 0;
  for (let i = 0; i < 9; i++) await browser.targetClosed("extra-" + i);
  assert.ok(saves <= 1, `non-last persist throttled, saves=${saves}`);
  await browser.shutdown();
  rmSync(root, { recursive: true, force: true });
});

test("wave12: targetClosed releases claim; reuse does not adopt foreign tab", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave12-"));
  try {
    const { cdp, liveTargets } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { downloadBase: join(dir, "d"), navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    browser.ownership.claim("victim", "login:x");
    liveTargets.set("victim", entry.browserContextId);
    const again = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    assert.equal(again.tab_count, 1);
    assert.equal(browser.targets.has("victim"), false);
    // Last own tab closing must not dispose-kill the foreign victim
    // still in the context (wave26): close fails closed, entry retained.
    await assert.rejects(browser.targetClosed(opened.tab_id), /关闭失败/);
    assert.equal(browser.ownership.ownerOf(opened.tab_id), undefined);
    assert.equal(liveTargets.has("victim"), true, "foreign tab killed by last-tab close");
    assert.equal(browser.profiles.has(PROFILE_A), true, "tracking dropped while foreign page live");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave15: refused closeTarget must not tombstone a still-live tab; reuse retry works", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave15-"));
  try {
    const { cdp, faults } = createMockCDP();
    let refuseClose = false;
    const wrapped = async (method, params, sessionId, timeout) => {
      if (method === "Target.closeTarget" && refuseClose) return { success: false };
      return cdp(method, params, sessionId, timeout);
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { downloadBase: join(dir, "d"), navigateWait: 5 });
    const activate = async (t) => `sid-${t.targetId}`;
    const opened = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    faults.dispose = true;
    refuseClose = true;
    await assert.rejects(() => browser.rotate(PROFILE_A), /关闭失败/);
    assert.equal(browser.profiles.has(PROFILE_A), true);
    assert.equal(browser.destroyedIds.has(opened.tab_id), false);
    const reused = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    assert.equal(reused.reused, true);
    assert.equal(reused.tab_id, opened.tab_id);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave15: bare route rejected; orphan cap eviction releases claim; wipe removes crash temp files", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave15b-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { downloadBase: join(dir, "d"), navigateWait: 5 });
    const activate = async (t) => `sid-${t.targetId}`;
    await assert.rejects(() => browser.open({ id: PROFILE_A, route: PROFILE_A, startup_urls: ["https://example.com/"] }, activate), /账号出口无效/);
    // Orphan cap eviction must release the evicted context's claim.
    for (let i = 0; i < 70; i++) {
      browser.ownership.claim("orphan-ctx-" + i, "profile:x", { kind: "context" });
      browser.addOrphanContext("orphan-ctx-" + i);
    }
    assert.equal(browser.orphanContexts.size, 64);
    assert.equal(browser.ownership.claims.size, 64);
    // Crash-residual cookie temp files must be wiped by rotate/remove path.
    mkdirSync(join(dir, "c"), { recursive: true });
    writeFileSync(join(dir, "c", PROFILE_A), "jar");
    writeFileSync(join(dir, "c", PROFILE_A + ".123e4567-e89b-12d3-a456-426614174000"), "temp");
    writeFileSync(join(dir, "c", PROFILE_B + ".123e4567-e89b-12d3-a456-426614174000"), "other");
    await browser.wipeCookieFile(PROFILE_A);
    assert.equal(existsSync(join(dir, "c", PROFILE_A)), false);
    assert.equal(existsSync(join(dir, "c", PROFILE_A + ".123e4567-e89b-12d3-a456-426614174000")), false);
    assert.equal(existsSync(join(dir, "c", PROFILE_B + ".123e4567-e89b-12d3-a456-426614174000")), true);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave15: reuse download reverify happens before activation; deny failure surfaces", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave15c-"));
  try {
    const { cdp, faults, calls } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { downloadBase: join(dir, "d"), navigateWait: 5 });
    let activations = 0;
    const activate = async (t) => { activations++; return `sid-${t.targetId}`; };
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate);
    // Swap leaf for symlink, make deny fail: reuse must fail before activating.
    rmSync(join(dir, "d", "profile-" + PROFILE_A), { recursive: true, force: true });
    symlinkSync(dir, join(dir, "d", "profile-" + PROFILE_A));
    faults.denyDownloads = true;
    const before = activations;
    await assert.rejects(() => browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, activate));
    assert.equal(activations, before);
    assert.equal(browser.profiles.has(PROFILE_A), false, "deny failure must close live window (wave24)");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave17: wipe removes quarantined corrupt cookie jars, keeps other profiles'", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave17-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    mkdirSync(join(dir, "c"), { recursive: true });
    writeFileSync(join(dir, "c", PROFILE_A), "jar");
    // wave16 load() quarantines an undecryptable jar as <id>.corrupt-<ts>;
    // rotate/remove must not leave that old identity on disk.
    writeFileSync(join(dir, "c", PROFILE_A + ".corrupt-1797498333248"), "quarantined");
    writeFileSync(join(dir, "c", PROFILE_B + ".corrupt-1797498333248"), "other");
    await browser.wipeCookieFile(PROFILE_A);
    assert.equal(existsSync(join(dir, "c", PROFILE_A)), false);
    assert.equal(existsSync(join(dir, "c", PROFILE_A + ".corrupt-1797498333248")), false, "quarantined jar left behind");
    assert.equal(existsSync(join(dir, "c", PROFILE_B + ".corrupt-1797498333248")), true);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave17: reuse nav retry targets the failed tab, not the last tab", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave17-"));
  try {
    const { cdp, calls, liveTargets } = createMockCDP();
    let navCount = 0;
    const wrapped = async (method, params, sessionId) => {
      if (method === "Page.navigate" && ++navCount === 1) return { frameId: "f", errorText: "net::ERR_NAME_NOT_RESOLVED" };
      return cdp(method, params, sessionId);
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    const spec = { id: PROFILE_A, startup_urls: ["https://bad.example/", "https://good.example/"] };
    const opened = await browser.open(spec, activate);
    assert.match(opened.navigation_error, /启动页面未能打开/);
    const tabs = [...liveTargets.keys()];
    assert.equal(tabs.length, 2);
    calls.length = 0;
    const reused = await browser.open(spec, activate);
    const navs = calls.filter((c) => c.method === "Page.navigate");
    assert.equal(navs.length, 1);
    assert.equal(navs[0].sessionId, `sid-${tabs[0]}`, "retry must navigate the failed tab");
    assert.equal(navs[0].params.url, "https://bad.example/");
    assert.equal(reused.navigation_error, "");
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave17: trailing persist failure retries once", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave17-"));
  try {
    const { cdp, faults, liveTargets } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5, persistThrottleMs: 40 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    await browser.open({ id: PROFILE_A, startup_urls: ["https://a.example/", "https://b.example/", "https://c.example/"] }, activate);
    const tabs = [...liveTargets.keys()];
    await browser.targetClosed(tabs[0]); // leading persist ok
    faults.malformedGetCookies = true;
    await browser.targetClosed(tabs[1]); // trailing scheduled, will fail
    const entry = browser.profiles.get(PROFILE_A);
    // Poll instead of fixed sleeps: the retry chain is three sequential
    // timers (trailing ~40ms, then 40/80ms backoff), so fixed 90+120ms
    // waits left only ~50ms of margin and flaked on loaded CI runners
    // (run 50131643117) even though the retry itself worked.
    const waitFor = async (cond, what) => {
      const deadline = Date.now() + 3000;
      while (!cond()) {
        if (Date.now() > deadline) assert.fail(`timed out waiting for ${what}`);
        await new Promise((r) => setTimeout(r, 10));
      }
    };
    await waitFor(() => entry.cookieSaveError, "trailing failure recorded");
    assert.match(entry.cookieSaveError || "", /./, "trailing failure recorded");
    faults.malformedGetCookies = false;
    await waitFor(() => !entry.cookieSaveError, "retry after trailing failure clears error");
    assert.equal(entry.cookieSaveError || "", "", "retry after trailing failure clears error");
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave17: failed fresh reopen keeps prior cookie save warning", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave17-"));
  try {
    const { cdp, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    browser.cookieSaveErrors.set(PROFILE_A, "登录状态保存失败（旧警告）");
    faults.malformedTarget = true;
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: ["https://a.example/"] }, activate));
    assert.equal(browser.cookieSaveErrors.get(PROFILE_A), "登录状态保存失败（旧警告）");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave18: persist retry is bounded with backoff, error retained", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave18-"));
  try {
    const { cdp, faults, liveTargets } = createMockCDP();
    let getCookies = 0;
    const wrapped = async (method, params, sessionId) => {
      if (method === "Storage.getCookies") getCookies++;
      return cdp(method, params, sessionId);
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5, persistThrottleMs: 10 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    await browser.open({ id: PROFILE_A, startup_urls: ["https://a.example/", "https://b.example/", "https://c.example/"] }, activate);
    const tabs = [...liveTargets.keys()];
    await browser.targetClosed(tabs[0]);
    faults.malformedGetCookies = true;
    getCookies = 0;
    await browser.targetClosed(tabs[1]); // trailing persist will fail + retry
    await new Promise((r) => setTimeout(r, 800));
    const entry = browser.profiles.get(PROFILE_A);
    assert.ok(entry.cookieSaveError, "error retained after cap");
    assert.equal(entry.persistTimer, null, "no retry timer left after cap");
    assert.ok(getCookies <= 8, `bounded attempts, got ${getCookies}`);
    const settled = getCookies;
    await new Promise((r) => setTimeout(r, 200));
    assert.equal(getCookies, settled, "no further retries after cap");
    faults.malformedGetCookies = false;
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave19: inner-queue stale rotate/open never land after host timeout", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave19-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    mkdirSync(join(dir, "c"), { recursive: true });
    writeFileSync(join(dir, "c", PROFILE_A), "jar");
    // Block the inner per-profile queue (as a stuck targetClosed persist
    // would), queue rotate behind it, then let the deadline pass.
    let release;
    const blocker = browser.enqueue(PROFILE_A, () => new Promise((r) => { release = r; }), { force: true });
    let stale = false;
    await new Promise((r) => setTimeout(r, 5));
    const rotating = browser.rotate(PROFILE_A, { stale: () => stale });
    stale = true; // host timed out while rotate sat in the inner queue
    release();
    await blocker;
    await assert.rejects(rotating, (e) => e.code === "browser_stale");
    assert.equal(existsSync(join(dir, "c", PROFILE_A)), true, "stale rotate wiped the jar");
    // Same for open: a late open must not create a window nobody closes.
    let release2;
    const blocker2 = browser.enqueue(PROFILE_A, () => new Promise((r) => { release2 = r; }), { force: true });
    let stale2 = false;
    await new Promise((r) => setTimeout(r, 5));
    const opening = browser.open({ id: PROFILE_A, startup_urls: ["https://a.example/"] }, async (tab) => `sid-${tab.targetId}`, { stale: () => stale2 });
    stale2 = true;
    release2();
    await blocker2;
    await assert.rejects(opening, (e) => e.code === "browser_stale");
    assert.equal(browser.profiles.has(PROFILE_A), false, "stale open created a profile window");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave20: leftover service-worker target does not brick reuse rebuild when all pages are gone", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave20-"));
  try {
    const { cdp, liveTargets } = createMockCDP();
    let swContextId = "";
    const wrapped = async (method, params, sessionId) => {
      const result = await cdp(method, params, sessionId);
      if (method === "Target.getTargets" && swContextId) {
        result.targetInfos.push({ targetId: "sw-1", browserContextId: swContextId, type: "service_worker" });
      }
      return result;
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    const opened = await browser.open({ id: PROFILE_A, startup_urls: ["https://a.example/"] }, activate);
    swContextId = browser.profiles.get(PROFILE_A).browserContextId;
    // Page died without its destroy notice; only the service worker remains
    // in the context. Reuse must rebuild, not fail forever.
    liveTargets.delete(opened.tab_id);
    const reopened = await browser.open({ id: PROFILE_A, startup_urls: ["https://a.example/"] }, activate);
    assert.equal(reopened.running, true);
    assert.notEqual(reopened.tab_id, opened.tab_id);
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave20: close confirms gone when only a service-worker target remains and dispose fails", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave20-"));
  try {
    const { cdp, faults, liveTargets } = createMockCDP();
    let swContextId = "";
    const wrapped = async (method, params, sessionId) => {
      const result = await cdp(method, params, sessionId);
      if (method === "Target.getTargets" && swContextId) {
        result.targetInfos.push({ targetId: "sw-1", browserContextId: swContextId, type: "service_worker" });
      }
      return result;
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    const opened = await browser.open({ id: PROFILE_A, startup_urls: ["https://a.example/"] }, activate);
    swContextId = browser.profiles.get(PROFILE_A).browserContextId;
    liveTargets.delete(opened.tab_id);
    faults.dispose = true;
    // No window remains; the orphan-context dispose retry owns the leftover
    // context. Close (and therefore rotate/remove) must not be blocked.
    await browser.close(PROFILE_A);
    assert.equal(browser.profiles.has(PROFILE_A), false);
    assert.equal(browser.orphanContexts.has(swContextId), true);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave21: remove does not follow a download base swapped for a symlink during close", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave21-"));
  try {
    const base = join(dir, "Downloads"); const victim = join(dir, "victim");
    mkdirSync(join(base, "profile-" + PROFILE_A), { recursive: true });
    mkdirSync(join(victim, "profile-" + PROFILE_A), { recursive: true });
    writeFileSync(join(victim, "profile-" + PROFILE_A, "keep.txt"), "keep");
    const { cdp } = createMockCDP();
    let swapped = false;
    const wrapped = async (method, params, sessionId) => {
      if (method === "Target.disposeBrowserContext" && !swapped) {
        swapped = true;
        const { renameSync } = await import("node:fs");
        renameSync(base, join(dir, "Downloads-real"));
        symlinkSync(victim, base);
      }
      return cdp(method, params, sessionId);
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5, downloadBase: base });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://a.example/"] }, async (tab) => `sid-${tab.targetId}`);
    await browser.remove(PROFILE_A);
    assert.equal(existsSync(join(victim, "profile-" + PROFILE_A, "keep.txt")), true, "victim file deleted through swapped symlink");
    assert.equal(existsSync(join(dir, "Downloads-real", "profile-" + PROFILE_A)), false, "real profile downloads not deleted");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave21: rotate re-checks stale after close before wiping cookies", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave21-"));
  try {
    const { cdp } = createMockCDP();
    let stale = false;
    const wrapped = async (method, params, sessionId) => {
      const result = await cdp(method, params, sessionId);
      if (method === "Target.disposeBrowserContext") stale = true; // host timed out during close
      return result;
    };
    const cookies = new AccountLoginCookies(join(dir, "c"));
    const browser = new ProfileBrowser(wrapped, cookies, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://a.example/"] }, async (tab) => `sid-${tab.targetId}`);
    await cookies.save(PROFILE_A, [{ name: "sid", value: "v", domain: "a.example" }]);
    await assert.rejects(browser.rotate(PROFILE_A, { stale: () => stale }), (e) => e.code === "browser_stale");
    assert.equal(existsSync(join(dir, "c", PROFILE_A)), true, "cookie jar wiped after stale flip");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave22: targetCreated event before createTarget reply does not brick fresh open", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave22-"));
  try {
    const { cdp, calls } = createMockCDP();
    let browser;
    const wrapped = async (method, params, sessionId) => {
      const result = await cdp(method, params, sessionId);
      if (method === "Target.createTarget") {
        // Discovery event can arrive before the createTarget reply:
        // the agent classifies the new tab into this profile first.
        const tagged = browser.tab({ targetId: result.targetId, browserContextId: params.browserContextId, type: "page", url: "about:blank" });
        assert.equal(tagged.profileId, PROFILE_A);
      }
      return result;
    };
    browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: ["https://a.example/"] }, async (tab) => `sid-${tab.targetId}`);
    assert.equal(opened.running, true);
    assert.equal(opened.tab_count, 1);
    assert.equal(browser.profiles.get(PROFILE_A).targets.has(opened.tab_id), true);
    assert.equal(calls.some((c) => c.method === "Target.disposeBrowserContext"), false, "fresh context disposed on event-first open");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave22: createTarget returning a pre-existing tab id still fails closed", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave22-"));
  try {
    const { cdp } = createMockCDP();
    let firstTargetId = "";
    const wrapped = async (method, params, sessionId) => {
      const result = await cdp(method, params, sessionId);
      if (method === "Target.createTarget") {
        if (!firstTargetId) firstTargetId = result.targetId;
        else return { targetId: firstTargetId }; // duplicate of an already-tracked tab
      }
      return result;
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await assert.rejects(
      browser.open({ id: PROFILE_A, startup_urls: ["https://a.example/", "https://b.example/"] }, async (tab) => `sid-${tab.targetId}`),
      /未能打开/,
    );
    assert.equal(browser.profiles.has(PROFILE_A), false);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave23: failed insurance persist stays throttled on later tab closes", async () => {
  const root = mkdtempSync(join(tmpdir(), "wave23-"));
  try {
    let saves = 0;
    const cookies = {
      directory: root,
      load: async () => [],
      save: async () => { saves++; const e = new Error("no space"); e.code = "ENOSPC"; throw e; },
    };
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookies, { navigateWait: 5, persistThrottleMs: 60000 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://a.example/"] }, async (tab) => `sid-${tab.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    for (let i = 0; i < 10; i++) { entry.targets.add("extra-" + i); browser.targets.set("extra-" + i, entry); }
    saves = 0;
    for (let i = 0; i < 9; i++) await browser.targetClosed("extra-" + i);
    assert.equal(saves, 1, `failed persist must not defeat throttle, saves=${saves}`);
    assert.ok(entry.cookieSaveError, "save error still recorded");
    assert.ok(entry.persistTimer, "bounded retry still scheduled");
    await browser.shutdown().catch(() => {});
  } finally { rmSync(root, { recursive: true, force: true }); }
});

test("wave24: foreign-owned page in context blocks close confirmation", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave24a-"));
  try {
    const { cdp, liveTargets, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    browser.ownership.claim("victim", "login:x");
    liveTargets.set("victim", entry.browserContextId);
    liveTargets.delete(opened.tab_id);
    faults.dispose = true;
    await assert.rejects(browser.rotate(PROFILE_A), /关闭失败/);
    assert.equal(browser.profiles.has(PROFILE_A), true, "tracking dropped while foreign page live");
    assert.equal(liveTargets.has("victim"), true, "foreign tab must not be closed");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave24: reuse deny failure closes live window instead of leaving it downloadable", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave24b-"));
  try {
    const { cdp, faults, liveTargets } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { downloadBase: join(dir, "d"), navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    rmSync(join(dir, "d", "profile-" + PROFILE_A), { recursive: true, force: true });
    symlinkSync(dir, join(dir, "d", "profile-" + PROFILE_A));
    faults.denyDownloads = true;
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`), /下载隔离失效/);
    assert.equal(browser.profiles.has(PROFILE_A), false, "live window retained after deny failure");
    assert.equal(liveTargets.has(opened.tab_id), false, "tab still live after deny failure");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave24: tab close during persist backoff does not leading-persist", async () => {
  const root = mkdtempSync(join(tmpdir(), "wave24c-"));
  try {
    let saves = 0;
    const cookies = { directory: root, load: async () => [], save: async () => { saves++; throw new Error("no space"); } };
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookies, { navigateWait: 5, persistThrottleMs: 10 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://a.example/"] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    for (let i = 0; i < 3; i++) { entry.targets.add("extra-" + i); browser.targets.set("extra-" + i, entry); }
    saves = 0;
    await browser.targetClosed("extra-0"); // leading persist fails, retry scheduled
    assert.equal(saves, 1);
    assert.ok(entry.persistTimer);
    entry.lastPersistAt = Date.now() - 1000; // throttle window passed, backoff timer still pending
    await browser.targetClosed("extra-1");
    assert.equal(saves, 1, `backoff bypassed by tab close, saves=${saves}`);
    await browser.shutdown().catch(() => {});
  } finally { rmSync(root, { recursive: true, force: true }); }
});

test("wave25: malformed optional cookie fields do not poison the saved jar", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave25-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "c"));
    await cookieStore.save(PROFILE_A, [{ name: "good", value: "1", url: "https://example.com/", path: "/", secure: true }]);
    const { cdp, contextCookies } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    // One malformed cookie (expires/path/sameSite wrong types) must not be
    // written verbatim: the next open would fail Storage.setCookies as a
    // whole batch and brick the profile until rotate wipes the identity.
    contextCookies.set(entry.browserContextId, [
      { name: "good", value: "1", domain: "example.com", path: "/" },
      { name: "bad", value: "2", domain: "example.com", path: 123, expires: "soon", sameSite: "Bogus", httpOnly: "yes" },
    ]);
    await assert.rejects(browser.close(PROFILE_A), /Cookie 保存失败/);
    const jar = await cookieStore.load(PROFILE_A);
    assert.deepEqual(jar.map((c) => c.name), ["good"], "poisoned jar overwrote the last good save");
    assert.equal(JSON.stringify(jar).includes("Bogus"), false);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave26: successful dispose must not kill a foreign-owned page in the context", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave26-"));
  try {
    const { cdp, liveTargets, calls } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    // Same foreign-owned state as wave24, but dispose would SUCCEED:
    // disposeBrowserContext closes every page in the context, so the
    // success path must fail closed before disposing, exactly like the
    // dispose-failure path refuses to close the foreign page.
    browser.ownership.claim("victim", "login:x");
    liveTargets.set("victim", entry.browserContextId);
    liveTargets.delete(opened.tab_id);
    const disposeCallsBefore = calls.filter((c) => c.method === "Target.disposeBrowserContext").length;
    await assert.rejects(browser.rotate(PROFILE_A), /关闭失败/);
    assert.equal(browser.profiles.has(PROFILE_A), true, "tracking dropped while foreign page live");
    assert.equal(liveTargets.has("victim"), true, "foreign tab killed by successful dispose");
    assert.equal(
      calls.filter((c) => c.method === "Target.disposeBrowserContext").length,
      disposeCallsBefore,
      "dispose issued despite foreign-owned page in context",
    );
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave27: IPv6 and underscore-host cookies do not block the whole jar save", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave27-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "c"));
    const { cdp, contextCookies } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    // Chromium legitimately reports host-only cookies for IPv6 literal
    // sites (domain "[::1]") and underscore hostnames; one such cookie
    // must not make every persist fail and lose normal login cookies.
    contextCookies.set(entry.browserContextId, [
      { name: "sid", value: "1", domain: ".example.com", path: "/" },
      { name: "v6", value: "2", domain: "[::1]", path: "/" },
      { name: "u", value: "3", domain: "my_test.example.com", path: "/" },
      { name: "ud", value: "4", domain: ".my_test.example.com", path: "/" },
    ]);
    await browser.close(PROFILE_A);
    const jar = await cookieStore.load(PROFILE_A);
    assert.deepEqual(jar.map((c) => c.name).sort(), ["sid", "u", "ud", "v6"]);
    assert.equal(jar.find((c) => c.name === "v6").url, "http://[::1]/");
    assert.equal(jar.find((c) => c.name === "u").url, "http://my_test.example.com/");
    assert.equal(jar.find((c) => c.name === "ud").domain, ".my_test.example.com");
    // Still fail closed on truly malformed domains, keeping the good jar.
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    const entry2 = browser.profiles.get(PROFILE_A);
    contextCookies.set(entry2.browserContextId, [
      { name: "sid", value: "1", domain: ".example.com", path: "/" },
      { name: "bad", value: "2", domain: "exa mple.com/x", path: "/" },
    ]);
    await assert.rejects(browser.close(PROFILE_A), /Cookie 保存失败/);
    const jar2 = await cookieStore.load(PROFILE_A);
    assert.deepEqual(jar2.map((c) => c.name).sort(), ["sid", "u", "ud", "v6"]);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave28: open stale flipping mid-execution does not land a window", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave28a-"));
  try {
    const { cdp, calls } = createMockCDP();
    let stale = false;
    let release;
    const gate = new Promise((r) => { release = r; });
    const gated = async (method, params, sessionId) => {
      if (method === "Target.createBrowserContext") { await gate; }
      return cdp(method, params, sessionId);
    };
    const browser = new ProfileBrowser(gated, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const opening = browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`, { stale: () => stale });
    await new Promise((r) => setTimeout(r, 20));
    stale = true;
    release();
    await assert.rejects(opening, (e) => e.code === "browser_stale");
    assert.equal(browser.profiles.has(PROFILE_A), false, "stale open landed a profile");
    assert.equal(calls.filter((c) => c.method === "Target.createTarget").length, 0, "stale open created a tab");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave28: tab() does not adopt non-page targets", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave28b-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    const sw = browser.tab({ targetId: "sw1", browserContextId: entry.browserContextId, type: "service_worker" });
    assert.equal(sw.profileId, undefined, "service worker adopted as profile tab");
    assert.equal(entry.targets.has("sw1"), false);
    assert.equal(browser.targets.has("sw1"), false);
    assert.ok(opened.tab_id);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave28: malformed cookie name/value/path and zone-id domain do not poison jar", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave28c-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "c"));
    await cookieStore.save(PROFILE_A, [{ name: "good", value: "1", url: "https://example.com/", path: "/", secure: true }]);
    const { cdp, contextCookies } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    for (const bad of [
      { name: "a b;c=d", value: "x", domain: "example.com", path: "/" },
      { name: "ok", value: "x;y", domain: "example.com", path: "/" },
      { name: "ok", value: "x", domain: "example.com", path: "relative" },
      { name: "ok", value: "x", domain: "[fe80::1%25eth0]", path: "/" },
    ]) {
      contextCookies.set(entry.browserContextId, [{ name: "good", value: "1", domain: "example.com", path: "/" }, bad]);
      await assert.rejects(browser.persistCookies(entry), /malformed|保存失败/);
    }
    const jar = await cookieStore.load(PROFILE_A);
    assert.deepEqual(jar.map((c) => c.name), ["good"]);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave28: shutdown re-drains work enqueued during failed close batch", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave28d-"));
  try {
    const { cdp, faults, liveTargets } = createMockCDP();
    const gated = async (method, params, sessionId) => {
      if (method === "Target.disposeBrowserContext") await new Promise((r) => setTimeout(r, 40));
      return cdp(method, params, sessionId);
    };
    const browser = new ProfileBrowser(gated, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    faults.dispose = true; faults.closeTarget = true;
    const shutting = browser.shutdown();
    // Late destroy notice lands during the close batch; shutdown must
    // wait for it instead of returning with queues still pending.
    setTimeout(() => { liveTargets.delete(opened.tab_id); void browser.targetClosed(opened.tab_id); }, 10);
    const summary = await shutting;
    assert.equal(browser.queues.size, 0, "shutdown returned with pending queue work");
    assert.ok(summary);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave29: stale after createContext disposes the unclaimed context", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave29a-"));
  try {
    const { cdp, calls } = createMockCDP();
    let stale = false;
    let release;
    const gate = new Promise((r) => { release = r; });
    const gated = async (method, params, sessionId) => {
      const result = await cdp(method, params, sessionId);
      if (method === "Target.createBrowserContext") await gate;
      return result;
    };
    const browser = new ProfileBrowser(gated, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const opening = browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`, { stale: () => stale });
    await new Promise((r) => setTimeout(r, 20));
    stale = true;
    release();
    await assert.rejects(opening, (e) => e.code === "browser_stale");
    assert.equal(calls.filter((c) => c.method === "Target.disposeBrowserContext").length, 1, "stale open leaked live context");
    assert.equal(browser.orphanContexts.size, 0);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave29: manager-legal cookie name/value save; prefix bypass rejected", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave29b-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "c"));
    const { cdp, contextCookies } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    contextCookies.set(entry.browserContextId, [
      { name: "a:b", value: "hello world", domain: "example.com", path: "/" },
      { name: "good", value: "1", domain: "example.com", path: "/" },
    ]);
    await browser.persistCookies(entry);
    assert.deepEqual((await cookieStore.load(PROFILE_A)).map((c) => c.name).sort(), ["a:b", "good"]);
    for (const bad of [
      { name: "__host-x", value: "1", domain: ".example.com", path: "/", secure: true },
      { name: "__Secure-x", value: "1", domain: "example.com", path: "/", secure: false },
      { name: "__Http-x", value: "1", domain: "example.com", path: "/", secure: true, httpOnly: false },
      { name: "ok", value: "1", domain: "example.com", path: "/\n;" },
    ]) {
      contextCookies.set(entry.browserContextId, [{ name: "good", value: "1", domain: "example.com", path: "/" }, bad]);
      await assert.rejects(browser.persistCookies(entry), /malformed|保存失败/);
    }
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave29: locale visible in list; invalid locale not silently dropped", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave29c-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, locale: "ja_JP.UTF-8", startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    assert.equal(browser.list()[0].locale, "ja-JP");
    await browser.close(PROFILE_A);
    await browser.open({ id: PROFILE_A, locale: "zh_CN.GB18030", startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    assert.match(browser.list()[0].session_override_error, /语言|区域/);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave30: malformed partitionKey does not poison jar; nested fields stripped", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave30-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "c"));
    const { cdp, contextCookies } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    const good = { name: "good", value: "1", domain: "example.com", path: "/" };
    // Valid CHIPS cookie: saved, unknown nested fields stripped.
    contextCookies.set(entry.browserContextId, [good,
      { name: "part", value: "v", domain: "example.com", path: "/", secure: true, sameSite: "None",
        partitionKey: { topLevelSite: "https://example.com", hasCrossSiteAncestor: true, evil: { x: 1 } } }]);
    await browser.persistCookies(entry);
    let jar = await cookieStore.load(PROFILE_A);
    assert.deepEqual(jar.find((c) => c.name === "part").partitionKey,
      { topLevelSite: "https://example.com", hasCrossSiteAncestor: true });
    const arrayKey = []; arrayKey.topLevelSite = "https://example.com";
    for (const bad of [
      { name: "p", value: "v", domain: "example.com", path: "/", secure: true, partitionKey: arrayKey },
      { name: "p", value: "v", domain: "example.com", path: "/", secure: true, partitionKey: { topLevelSite: "" } },
      { name: "p", value: "v", domain: "example.com", path: "/", secure: true, partitionKey: { topLevelSite: "not a site" } },
      { name: "p", value: "v", domain: "example.com", path: "/", secure: false, partitionKey: { topLevelSite: "https://example.com" } },
      { name: "p", value: "v", domain: "example.com", path: "/", secure: true, partitionKey: { topLevelSite: "https://user:pw@example.com/path?x=1" } },
    ]) {
      contextCookies.set(entry.browserContextId, [good, bad]);
      await assert.rejects(browser.persistCookies(entry), /malformed|保存失败/);
    }
    jar = await cookieStore.load(PROFILE_A);
    assert.deepEqual(jar.map((c) => c.name).sort(), ["good", "part"], "bad partitionKey overwrote good jar");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave31: reuse stale flipping during activate does not replay region", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave31a-"));
  try {
    const { cdp, calls } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, timezone: "Asia/Tokyo", startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    let stale = false;
    const before = calls.length;
    await assert.rejects(
      browser.open({ id: PROFILE_A, timezone: "Europe/London", startup_urls: ["https://example.com/"] },
        async (t) => { stale = true; return `sid-${t.targetId}`; }, { stale: () => stale }),
      (e) => e.code === "browser_stale",
    );
    const landed = calls.slice(before);
    assert.equal(landed.some((c) => c.method === "Emulation.setTimezoneOverride" && c.params.timezoneId === "Europe/London"), false, "stale reuse replayed new region");
    assert.equal(landed.some((c) => c.method === "Page.navigate"), false, "stale reuse navigated");
    // Entry carries new settings, so the gap must be visible, not silent.
    assert.match(browser.list()[0].session_override_error, /区域设置未生效/);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave31: fresh open stale flipping during activate rolls back window", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave31b-"));
  try {
    const { cdp, calls } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    let stale = false;
    await assert.rejects(
      browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] },
        async (t) => { stale = true; return `sid-${t.targetId}`; }, { stale: () => stale }),
      (e) => e.code === "browser_stale",
    );
    assert.equal(browser.profiles.has(PROFILE_A), false, "stale fresh open landed a profile");
    assert.equal(calls.some((c) => c.method === "Page.navigate"), false, "stale fresh open navigated");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave31: failed close does not cancel pending cookie persist retry", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave31c-"));
  try {
    const { cdp, faults, contextCookies } = createMockCDP();
    const cookieStore = new AccountLoginCookies(join(dir, "c"));
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5, persistThrottleMs: 30 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    contextCookies.set(entry.browserContextId, [{ name: "sid", value: "1", domain: "example.com", path: "/" }]);
    // Trailing insurance snapshot queued; close then fails (dispose+closeTarget fault).
    browser.schedulePersistRetry(entry, entry.persistGeneration || 0, 40);
    faults.dispose = true; faults.closeTarget = true;
    await assert.rejects(browser.close(PROFILE_A), /关闭失败/);
    assert.equal(browser.profiles.has(PROFILE_A), true, "failed close dropped entry");
    await new Promise((r) => setTimeout(r, 150));
    const jar = await cookieStore.load(PROFILE_A);
    assert.deepEqual(jar.map((c) => c.name), ["sid"], "pending persist was cancelled by failed close");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave34: persist retry still runs when entry has zero tracked targets", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave34-"));
  try {
    const { cdp, contextCookies } = createMockCDP();
    const cookieStore = new AccountLoginCookies(join(dir, "c"));
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5, persistThrottleMs: 30 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    contextCookies.set(entry.browserContextId, [{ name: "sid", value: "1", domain: "example.com", path: "/" }]);
    // Last tab closed and close failed: entry retained with zero targets.
    entry.targets.clear();
    browser.schedulePersistRetry(entry, entry.persistGeneration || 0, 20);
    await new Promise((r) => setTimeout(r, 150));
    const jar = await cookieStore.load(PROFILE_A);
    assert.deepEqual(jar.map((c) => c.name), ["sid"], "retry was dropped by zero-target guard");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave31: non-canonical partition topLevelSite does not poison jar", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave31d-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "c"));
    const { cdp, contextCookies } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    const good = { name: "good", value: "1", domain: "example.com", path: "/" };
    for (const site of ["https://@example.com", "https://example.com#", "https://example.com/", "https://EXAMPLE.com", "https://example.com:443", " https://example.com ", "https://münchen.de"]) {
      contextCookies.set(entry.browserContextId, [good,
        { name: "p", value: "v", domain: "example.com", path: "/", secure: true, sameSite: "None", partitionKey: { topLevelSite: site } }]);
      await assert.rejects(browser.persistCookies(entry), /malformed|保存失败/, `accepted non-canonical site ${JSON.stringify(site)}`);
    }
    // Opaque partitioned cookies are dropped+counted even if their key is
    // malformed; they must not freeze the whole jar.
    contextCookies.set(entry.browserContextId, [good,
      { name: "op", value: "v", domain: "example.com", path: "/", secure: false, partitionKeyOpaque: true, partitionKey: { topLevelSite: "" } }]);
    await browser.persistCookies(entry);
    assert.deepEqual((await cookieStore.load(PROFILE_A)).map((c) => c.name), ["good"]);
    assert.equal(entry.droppedPartitionedCookies, 1);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave31: close is not rejected by full inner queue", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave31e-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    let release;
    const gate = new Promise((r) => { release = r; });
    const blockers = [];
    for (let i = 0; i < 17; i++) blockers.push(browser.enqueue(PROFILE_A, () => gate, { force: true }).catch(() => {}));
    const closing = browser.close(PROFILE_A);
    release();
    await closing;
    await Promise.all(blockers);
    assert.equal(browser.profiles.has(PROFILE_A), false, "close was dropped by queue cap");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave32: illegal partition hosts and malformed opaque cookies do not poison jar", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave32a-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "c"));
    const { cdp, contextCookies } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    const good = { name: "good", value: "1", domain: "example.com", path: "/" };
    for (const site of ["https://*.example.com", "https://.example.com", "https://example..com", "https://..", "https://-", "https://example.com:0"]) {
      contextCookies.set(entry.browserContextId, [good,
        { name: "p", value: "v", domain: "example.com", path: "/", secure: true, sameSite: "None", partitionKey: { topLevelSite: site } }]);
      await assert.rejects(browser.persistCookies(entry), /malformed|保存失败/, `accepted illegal site ${site}`);
    }
    // Opaque cookies are dropped before field validation: a malformed one
    // must not freeze saving of the normal cookies.
    contextCookies.set(entry.browserContextId, [good,
      { name: "__Host-x", value: "v", domain: ".example.com", path: "/nested", secure: false, sameSite: "None", partitionKeyOpaque: true }]);
    await browser.persistCookies(entry);
    assert.deepEqual((await cookieStore.load(PROFILE_A)).map((c) => c.name), ["good"]);
    assert.equal(entry.droppedPartitionedCookies, 1);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave32: close save ENOSPC keeps its code; pre-change stale adds no false region warning", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave32b-"));
  try {
    const { cdp } = createMockCDP();
    const store = new AccountLoginCookies(join(dir, "c"));
    const browser = new ProfileBrowser(cdp, store, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, timezone: "Asia/Tokyo", startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    // Stale already true before settings are rewritten: entry stays Tokyo,
    // no "new region not applied" warning may appear.
    await assert.rejects(
      browser.open({ id: PROFILE_A, timezone: "Europe/London", startup_urls: ["https://example.com/"] },
        async (t) => `sid-${t.targetId}`, { stale: () => true }),
      (e) => e.code === "browser_stale");
    assert.equal(entry.timezone, "Asia/Tokyo");
    assert.equal(entry.overrideErrors.size, 0, "false region warning after pre-change stale");
    const origSave = store.save.bind(store);
    store.save = async () => { const e = new Error("no space /secret/path"); e.code = "ENOSPC"; throw e; };
    await assert.rejects(browser.close(PROFILE_A),
      (e) => e.code === "ENOSPC" && !e.message.includes("/secret/path"));
    store.save = origSave;
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave32: applySession waiters stay bounded behind a hung round", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave32c-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    const tabId = [...entry.targets][0];
    let release;
    browser.applySessionLocked = () => new Promise((r) => { release = r; });
    const pending = [];
    for (let i = 0; i < 200; i++) pending.push(browser.applySession(tabId, "sid-x"));
    const chain = browser.applyChains.get(tabId);
    assert.ok(!chain.queued?.waiters || chain.queued.waiters.length <= 2,
      `waiters unbounded: ${chain.queued?.waiters?.length}`);
    release(); await new Promise((r) => setTimeout(r, 10)); release?.();
    await Promise.all(pending);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave35: tab() previous stamp requires live entry, same id and context, no foreign owner", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave35-tab-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const prev = { targetId: "T", type: "page", browserContextId: "ctxP", profileId: PROFILE_A, profileName: "P", profileNumber: 1 };
    // Entry does not exist: must not stamp.
    assert.equal(browser.tab({ targetId: "T", type: "page", browserContextId: "ctxOther", url: "https://x/" }, prev).profileId, undefined);
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    const livePrev = { ...prev, browserContextId: entry.browserContextId };
    // Different tab id: must not stamp.
    assert.equal(browser.tab({ targetId: "OTHER", type: "page", browserContextId: "ctxOther" }, livePrev).profileId, undefined);
    // Foreign context: must not stamp.
    assert.equal(browser.tab({ targetId: "T", type: "page", browserContextId: "ctxOther" }, livePrev).profileId, undefined);
    // Foreign ownership: must not stamp.
    browser.ownership.claim("T", "login:foreign");
    assert.equal(browser.tab({ targetId: "T", type: "page", browserContextId: entry.browserContextId }, livePrev).profileId, undefined);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave35: failed close with save error schedules persist retry even without pending timer", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave35-close-"));
  try {
    const { cdp, faults, contextCookies } = createMockCDP();
    const cookieStore = new AccountLoginCookies(join(dir, "c"));
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5, persistThrottleMs: 30 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    contextCookies.set(entry.browserContextId, [{ name: "sid", value: "1", domain: "example.com", path: "/" }]);
    faults.malformedGetCookies = true; faults.dispose = true; faults.closeTarget = true;
    await assert.rejects(browser.close(PROFILE_A), /关闭失败/);
    assert.equal(browser.profiles.has(PROFILE_A), true);
    faults.malformedGetCookies = false;
    await new Promise((r) => setTimeout(r, 250));
    assert.deepEqual((await cookieStore.load(PROFILE_A)).map((c) => c.name), ["sid"], "save error never retried");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave35: persistCookiesLocked writes jar after explicit cookie mutation", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave35-mut-"));
  try {
    const { cdp, contextCookies } = createMockCDP();
    const cookieStore = new AccountLoginCookies(join(dir, "c"));
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/"] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    await browser.persistCookies(entry);
    // Explicit delete empties live jar; mutation persist must land it.
    contextCookies.set(entry.browserContextId, []);
    await browser.enqueue(PROFILE_A, () => browser.persistCookiesLocked(PROFILE_A));
    assert.deepEqual(await cookieStore.load(PROFILE_A), []);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave38: extra startup tabs open in background, first tab keeps focus", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave38-"));
  try {
    const { cdp, calls } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const focuses = [];
    const opened = await browser.open(
      { id: PROFILE_A, startup_urls: ["https://example.com/", "https://example.org/", "https://example.net/"] },
      async (t) => { focuses.push(t.focus); return `sid-${t.targetId}`; },
    );
    const creates = calls.filter((c) => c.method === "Target.createTarget").map((c) => c.params);
    assert.equal(creates.length, 3);
    assert.equal(creates[0].newWindow, true);
    assert.notEqual(creates[0].background, true, "first tab must be foreground");
    // CDP createTarget defaults to foreground: without background:true tabs
    // 2..N steal focus from tab 1 while tab_id/active stays on tab 1.
    assert.deepEqual(creates.slice(1).map((p) => p.background), [true, true]);
    assert.deepEqual(creates.slice(1).map((p) => p.newWindow), [false, false]);
    assert.deepEqual(focuses, [true, false, false]);
    assert.equal(opened.tab_count, 3);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave39: shutdown closes idle profiles despite a hung queued op on another", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave39a-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    await browser.open({ id: PROFILE_B, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    let release;
    const gate = new Promise((r) => { release = r; });
    // Queued op with no CDP timeout (e.g. cookies.save hang) on A.
    void browser.enqueue(PROFILE_A, () => gate, { force: true });
    const shutting = browser.shutdown();
    await new Promise((r) => setTimeout(r, 60));
    assert.equal(browser.profiles.has(PROFILE_B), false, "idle profile B not closed while A hung");
    release();
    const summary = await shutting;
    assert.deepEqual(summary.failures, []);
    assert.equal(browser.profiles.size, 0);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave39: no persist retry runs after shutdown returns", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave39b-"));
  try {
    const { cdp, faults, calls } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5, persistThrottleMs: 30 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    faults.malformedGetCookies = true; faults.dispose = true; faults.closeTarget = true;
    const summary = await browser.shutdown();
    assert.ok(summary.failures.length >= 1);
    const atReturn = calls.filter((c) => c.method === "Storage.getCookies").length;
    await new Promise((r) => setTimeout(r, 200));
    assert.equal(calls.filter((c) => c.method === "Storage.getCookies").length, atReturn, "persist retry ran after shutdown returned");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave39: shutdown summary reflects profile closed during drain", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave39c-"));
  try {
    const { cdp, faults, liveTargets } = createMockCDP();
    const gated = async (method, params, sessionId) => {
      if (method === "Target.disposeBrowserContext") await new Promise((r) => setTimeout(r, 40));
      return cdp(method, params, sessionId);
    };
    const browser = new ProfileBrowser(gated, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    faults.dispose = true; faults.closeTarget = true;
    const shutting = browser.shutdown();
    // Hold shutdown in its drain phase past the failed close batch, then
    // the late destroy notice closes the profile successfully there.
    setTimeout(() => { void browser.enqueue(PROFILE_B, () => new Promise((r) => setTimeout(r, 90)), { force: true }); }, 10);
    setTimeout(() => { liveTargets.delete(opened.tab_id); void browser.targetClosed(opened.tab_id); }, 70);
    const summary = await shutting;
    assert.equal(browser.profiles.has(PROFILE_A), false);
    assert.ok(summary.closed.includes(PROFILE_A), `closed=${JSON.stringify(summary.closed)} failures=${JSON.stringify(summary.failures)}`);
    assert.equal(summary.failures.some((f) => f.id === PROFILE_A), false, "drain-closed profile still reported failed");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave39: shutdown drains more than ten rounds of late work", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave39d-"));
  try {
    const { cdp } = createMockCDP();
    const gated = async (method, params, sessionId) => {
      if (method === "Target.disposeBrowserContext") await new Promise((r) => setTimeout(r, 40));
      return cdp(method, params, sessionId);
    };
    const browser = new ProfileBrowser(gated, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    const shutting = browser.shutdown();
    let n = 0;
    const step = async () => {
      await new Promise((r) => setTimeout(r, 2));
      n++;
      if (n < 60) void browser.enqueue(PROFILE_B, step, { force: true });
    };
    setTimeout(() => { void browser.enqueue(PROFILE_B, step, { force: true }); }, 10);
    await shutting;
    assert.equal(n, 60, `shutdown returned after ${n}/60 late rounds`);
    assert.equal(browser.queues.size, 0);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave40: void CDP replies without result fail closed (download/emulation/cookies/dispose)", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave40-void-"));
  try {
    // setDownloadBehavior undefined: neither isolated nor denied is proven.
    {
      const { cdp } = createMockCDP();
      const wrapped = async (m, p, s) => m === "Browser.setDownloadBehavior" ? undefined : cdp(m, p, s);
      const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "a")), { downloadBase: join(dir, "dl"), navigateWait: 5 });
      await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`), /未能打开/);
      assert.equal(browser.profiles.has(PROFILE_A), false);
    }
    // Emulation undefined: override error must surface, not clear.
    {
      const { cdp } = createMockCDP();
      const wrapped = async (m, p, s) => m.startsWith("Emulation.") ? undefined : cdp(m, p, s);
      const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "b")), { navigateWait: 5 });
      const opened = await browser.open({ id: PROFILE_A, timezone: "America/New_York", startup_urls: [] }, async (t) => `sid-${t.targetId}`);
      assert.notEqual(opened.session_override_error, "", "undefined Emulation reply read as applied");
    }
    // Storage.setCookies undefined: restored jar not proven applied.
    {
      const store = new AccountLoginCookies(join(dir, "c"));
      const { cdp, contextCookies } = createMockCDP();
      const seeder = new ProfileBrowser(cdp, store, { navigateWait: 5 });
      await seeder.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
      const seedEntry = seeder.profiles.get(PROFILE_A);
      contextCookies.set(seedEntry.browserContextId, [{ name: "sid", value: "1", domain: "example.com", path: "/" }]);
      await seeder.persistCookies(seedEntry);
      await seeder.close(PROFILE_A);
      const wrapped = async (m, p, s) => m === "Storage.setCookies" ? undefined : cdp(m, p, s);
      const browser = new ProfileBrowser(wrapped, store, { navigateWait: 5 });
      await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`), /未能打开/);
    }
    // dispose undefined: not proof of closure; residual close + orphan.
    {
      const { cdp, liveTargets } = createMockCDP();
      let voidDispose = false;
      const wrapped = async (m, p, s) => (voidDispose && m === "Target.disposeBrowserContext") ? undefined : cdp(m, p, s);
      const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "d")), { navigateWait: 5 });
      await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
      voidDispose = true;
      await browser.close(PROFILE_A);
      assert.equal(liveTargets.size, 0, "undefined dispose left live tab tracked as closed");
      assert.equal(browser.orphanContexts.size, 1, "unproven dispose must register orphan");
    }
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave40: failed explicit cookie persist schedules bounded retry", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave40-persist-"));
  try {
    const { cdp, faults, contextCookies } = createMockCDP();
    const cookieStore = new AccountLoginCookies(join(dir, "c"));
    const browser = new ProfileBrowser(cdp, cookieStore, { navigateWait: 5, persistThrottleMs: 30 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    contextCookies.set(entry.browserContextId, [{ name: "sid", value: "1", domain: "example.com", path: "/" }]);
    await browser.persistCookies(entry);
    contextCookies.set(entry.browserContextId, []); // explicit delete
    faults.malformedGetCookies = true;
    await assert.rejects(browser.enqueue(PROFILE_A, () => browser.persistCookiesLocked(PROFILE_A)));
    assert.ok(entry.persistTimer, "failed mutation persist scheduled no retry");
    faults.malformedGetCookies = false;
    await new Promise((r) => setTimeout(r, 300));
    assert.deepEqual(await cookieStore.load(PROFILE_A), [], "deleted cookie resurrected in jar");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave40: shutdown summary reports save-failed profile closed by queued destroy notice", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave40-shutdown-"));
  try {
    const { cdp, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    faults.malformedGetCookies = true;
    void browser.targetClosed(opened.tab_id).catch(() => {});
    const summary = await browser.shutdown();
    assert.equal(summary.closed.includes(PROFILE_A), false, `save-failed profile reported closed: ${JSON.stringify(summary)}`);
    assert.ok(summary.failures.some((f) => f.id === PROFILE_A), `failures missing profile: ${JSON.stringify(summary)}`);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave40: download base tightened, reuse denies before re-verify, swap during open caught at return", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave40-dl-"));
  try {
    const base = join(dir, "downloads");
    mkdirSync(base, { recursive: true }); chmodSync(base, 0o777);
    const shared = join(dir, "shared"); mkdirSync(shared);
    const { cdp, calls } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { downloadBase: base, navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    assert.equal(opened.downloads_isolated, true);
    assert.equal(statSync(base).mode & 0o777, 0o700, "0777 download base left group/other-writable");
    // Swap leaf, then reuse: deny must land before filesystem re-verify
    // finishes, else a page download resolves through the symlink.
    const leaf = join(base, "profile-" + PROFILE_A);
    rmSync(leaf, { recursive: true, force: true }); symlinkSync(shared, leaf);
    calls.length = 0;
    const reusing = browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    await new Promise((r) => setTimeout(r, 0));
    const behaviorsAtTick = calls.filter((c) => c.method === "Browser.setDownloadBehavior").map((c) => c.params.behavior);
    const reused = await reusing;
    assert.equal(behaviorsAtTick[0], "deny", `old allowAndName still in effect during re-verify: ${JSON.stringify(behaviorsAtTick)}`);
    assert.equal(reused.downloads_denied, true);
    assert.notEqual(reused.downloads_reason, "");
    await browser.close(PROFILE_A);
    // Swap during fresh open activation: return must not claim isolation.
    rmSync(leaf, { force: true });
    const opened2 = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => {
      rmSync(leaf, { recursive: true, force: true }); symlinkSync(shared, leaf);
      return `sid-${t.targetId}`;
    });
    assert.equal(opened2.downloads_isolated, false, "leaf swapped during open still reported isolated");
    assert.equal(opened2.downloads_denied, true);
    assert.notEqual(opened2.downloads_reason, "");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave40: getTargets omitting browserContextId still reuses tracked window", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave40-ctx-"));
  try {
    const { cdp, faults } = createMockCDP();
    let omit = false;
    const wrapped = async (m, p, s) => {
      const result = await cdp(m, p, s);
      if (omit && m === "Target.getTargets") return { targetInfos: result.targetInfos.map(({ browserContextId, ...rest }) => rest) };
      return result;
    };
    const base = join(dir, "downloads"); const shared = join(dir, "shared"); mkdirSync(shared);
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { downloadBase: base, navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    omit = true;
    const reused = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    assert.equal(reused.tab_id, opened.tab_id);
    assert.equal(reused.reused, true);
    // Deny-failed + swapped leaf + omitted context: live window must be
    // closed, not retained while reporting downloads_denied.
    const leaf = join(base, "profile-" + PROFILE_A);
    rmSync(leaf, { recursive: true, force: true }); symlinkSync(shared, leaf);
    faults.denyDownloads = true;
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`), /已关闭窗口/);
    assert.equal(browser.profiles.has(PROFILE_A), false, "live downloadable window retained as denied");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave40: orphan retry coalesces concurrent calls; queue slot frees before waiter resumes", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave40-conc-"));
  try {
    const { cdp } = createMockCDP();
    let disposeCalls = 0; let releaseDispose;
    const wrapped = async (m, p, s) => {
      if (m === "Target.disposeBrowserContext") { disposeCalls++; await new Promise((r) => { releaseDispose = r; }); }
      return cdp(m, p, s);
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    browser.addOrphanContext("ctx-orphan");
    const retries = Array.from({ length: 20 }, () => browser.retryOrphanContexts());
    await new Promise((r) => setTimeout(r, 10));
    assert.equal(disposeCalls, 1, `concurrent orphan retry fanned out ${disposeCalls} disposes`);
    releaseDispose();
    await Promise.all(retries);
    assert.equal(browser.orphanContexts.size, 0);
    // Queue slot: 16 queued, first completes, a new op must be accepted.
    let releaseFirst; let releaseRest;
    const firstGate = new Promise((r) => { releaseFirst = r; });
    const restGate = new Promise((r) => { releaseRest = r; });
    const ops = [browser.enqueue(PROFILE_A, () => firstGate)];
    for (let i = 0; i < 15; i++) ops.push(browser.enqueue(PROFILE_A, () => restGate));
    releaseFirst();
    await ops[0];
    const extra = browser.enqueue(PROFILE_A, async () => "extra");
    releaseRest();
    assert.equal(await extra, "extra");
    await Promise.all(ops);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave40: open/reuse summaries carry downloads_reason, cookie_count, dropped count", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave40-summary-"));
  try {
    const { cdp, contextCookies } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    assert.equal(opened.downloads_denied, true);
    assert.equal(opened.downloads_reason, "no_download_base");
    assert.equal(opened.dropped_partitioned_cookies, 0);
    const entry = browser.profiles.get(PROFILE_A);
    contextCookies.set(entry.browserContextId, [{ name: "sid", value: "1", domain: "example.com", path: "/" }]);
    await browser.persistCookies(entry);
    const reused = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    assert.equal(reused.cookie_count, 1);
    assert.equal(reused.downloads_reason, "no_download_base");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave40: previous stamp does not resurrect ownership-tombstoned tab", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave40-stamp-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    browser.ownership.claim("T", "profile:" + PROFILE_A);
    browser.ownership.releaseId("T", "profile:" + PROFILE_A);
    const prev = { targetId: "T", type: "page", browserContextId: entry.browserContextId, profileId: PROFILE_A, profileName: "P", profileNumber: 1 };
    assert.equal(browser.tab({ targetId: "T", type: "page", browserContextId: entry.browserContextId }, prev).profileId, undefined);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave41: stale flipping during final isolation re-verify must not land success", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave41-stale-"));
  try {
    const { cdp } = createMockCDP();
    let denyCount = 0; let flipAt = 0; let stale = false;
    const wrapped = async (m, p, s) => {
      const result = await cdp(m, p, s);
      if (m === "Browser.setDownloadBehavior" && p.behavior === "deny" && ++denyCount === flipAt) stale = true;
      return result;
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const activate = async (t) => `sid-${t.targetId}`;
    // Fresh open: deny #1 initial ensure, #2 final deny-first, #3 final ensure (wave43).
    flipAt = 3;
    await assert.rejects(
      browser.open({ id: PROFILE_A, startup_urls: [] }, activate, { stale: () => stale }),
      (e) => e.code === "browser_stale",
      "stale fresh open landed success after host timeout",
    );
    assert.equal(browser.profiles.has(PROFILE_A), false, "stale fresh open retained window");
    // Reuse: first denyFirst+ensure, final denyFirst+ensure = 4 denies.
    stale = false; flipAt = 0;
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, activate);
    denyCount = 0; flipAt = 4;
    await assert.rejects(
      browser.open({ id: PROFILE_A, startup_urls: [] }, activate, { stale: () => stale }),
      (e) => e.code === "browser_stale",
      "stale reuse landed success after host timeout",
    );
    assert.equal(browser.profiles.has(PROFILE_A), true, "stale reuse must retain live window");
    assert.equal(browser.profiles.get(PROFILE_A).targets.has(opened.tab_id), true);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave41: tab closed during final re-verify is not reported running with dead tab_id", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave41-dead-"));
  try {
    const { cdp, liveTargets, contextCookies } = createMockCDP();
    let denyCount = 0; let killAt = 0; let browser;
    const wrapped = async (m, p, s) => {
      const result = await cdp(m, p, s);
      if (m === "Browser.setDownloadBehavior" && p.behavior === "deny" && ++denyCount === killAt) {
        const [tabId] = [...liveTargets.keys()];
        liveTargets.delete(tabId);
        void browser.targetClosed(tabId);
      }
      return result;
    };
    browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const activate = async (t) => `sid-${t.targetId}`;
    // Fresh open: user closes the only tab during final re-verify.
    killAt = 3;
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [] }, activate), /窗口已关闭|请重试/);
    await waitForProfileClosed(browser, PROFILE_A, "queued destroy notice to clean up fresh entry");
    assert.equal(browser.profiles.has(PROFILE_A), false, "queued destroy notice did not clean up fresh entry");
    // Reuse: same during reuse final re-verify; queued targetClosed must
    // persist cookies (login state) instead of a persist:false rollback.
    killAt = 0;
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, activate);
    const entry = browser.profiles.get(PROFILE_A);
    contextCookies.set(entry.browserContextId, [{ name: "sid", value: "1", domain: "example.com", path: "/" }]);
    denyCount = 0; killAt = 4;
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [] }, activate), /窗口已关闭|请重试/);
    await waitForProfileClosed(browser, PROFILE_A, "queued destroy notice to close profile");
    assert.equal(browser.profiles.has(PROFILE_A), false, "queued destroy notice did not close profile");
    const jar = await new AccountLoginCookies(join(dir, "c")).load(PROFILE_A);
    assert.equal(jar.length, 1, "cookie persist lost when tab closed during reuse");
    assert.notEqual(opened.tab_id, "");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave42: array/success-false void CDP replies fail closed", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave42-void-"));
  try {
    for (const [label, reply] of [["array", []], ["success-false", { success: false }]]) {
      const { cdp, liveTargets } = createMockCDP();
      let badDispose = false;
      const wrapped = async (m, p, s) => (badDispose && m === "Target.disposeBrowserContext") ? reply : cdp(m, p, s);
      const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, label)), { navigateWait: 5 });
      await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
      badDispose = true;
      await browser.close(PROFILE_A);
      assert.equal(liveTargets.size, 0, `${label} dispose reply left live tab tracked as closed`);
      assert.equal(browser.orphanContexts.size, 1, `${label} dispose reply must register orphan`);
    }
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave42: shutdown summary reports save failure of profile created and closed during drain", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave42-shutdown-"));
  try {
    const { cdp, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    let release;
    const gate = new Promise((r) => { release = r; });
    void browser.enqueue(PROFILE_A, () => gate, { force: true });
    const opening = browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    opening.catch(() => {});
    const closing = browser.close(PROFILE_A);
    closing.catch(() => {});
    faults.malformedGetCookies = true;
    const shutting = browser.shutdown();
    release();
    const summary = await shutting;
    assert.equal(browser.profiles.has(PROFILE_A), false);
    assert.equal(summary.closed.includes(PROFILE_A), false, `save-failed drain profile reported closed: ${JSON.stringify(summary)}`);
    assert.ok(summary.failures.some((f) => f.id === PROFILE_A), `failures missing drain profile: ${JSON.stringify(summary)}`);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave43: shutdown summary returns by deadline despite hung queue", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave43-shutdown-"));
  try {
    const { cdp, calls } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5, shutdownTimeoutMs: 100 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    await browser.open({ id: PROFILE_B, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    let release;
    const gate = new Promise((r) => { release = r; });
    void browser.enqueue(PROFILE_A, () => gate, { force: true });
    const summary = await Promise.race([
      browser.shutdown(),
      new Promise((_, rej) => setTimeout(() => rej(new Error("summary never returned")), 1500)),
    ]);
    assert.equal(browser.profiles.has(PROFILE_B), false, "idle profile B not closed");
    assert.ok(summary.failures.some((f) => f.id === PROFILE_A && /timed out|超时/.test(f.error)), JSON.stringify(summary));
    assert.equal(summary.closed.includes(PROFILE_A), false);
    const savesAtReturn = calls.filter((c) => c.method === "Storage.getCookies").length;
    release();
    await new Promise((r) => setTimeout(r, 50));
    assert.equal(calls.filter((c) => c.method === "Storage.getCookies").length, savesAtReturn, "queued close persisted after deadline summary");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave43: explicit mutation failure resets persist retry budget", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave43-retry-"));
  try {
    let saves = 0, fail = true;
    const cookies = { directory: dir, load: async () => [], save: async () => { saves++; if (fail) throw new Error("no space"); } };
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookies, { navigateWait: 5, persistThrottleMs: 20 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    browser.schedulePersistRetry(entry, entry.persistGeneration || 0, 40, 4);
    saves = 0;
    await assert.rejects(browser.enqueue(PROFILE_A, () => browser.persistCookiesLocked(PROFILE_A)));
    await new Promise((r) => setTimeout(r, 90));
    fail = false;
    await new Promise((r) => setTimeout(r, 250));
    assert.ok(saves >= 3, `explicit mutation never retried after recovery, saves=${saves}`);
    assert.equal(entry.cookieSaveError || "", "");
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave43: ancestor symlink / unnormalized / relative downloadBase fail closed", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave43-dl-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "c"));
    const shared = join(dir, "shared"); mkdirSync(shared);
    symlinkSync(shared, join(dir, "link"));
    const { cdp, calls } = createMockCDP();
    const activate = async (t) => `sid-${t.targetId}`;
    const b1 = new ProfileBrowser(cdp, cookieStore, { downloadBase: join(dir, "link", "downloads"), navigateWait: 5 });
    const opened = await b1.open({ id: PROFILE_A, startup_urls: [] }, activate);
    assert.equal(opened.downloads_isolated, false);
    assert.equal(opened.downloads_denied, true);
    assert.equal(existsSync(join(shared, "downloads")), false, "leaf created through ancestor symlink");
    mkdirSync(join(shared, "downloads", "profile-" + PROFILE_A), { recursive: true });
    writeFileSync(join(shared, "downloads", "profile-" + PROFILE_A, "keep.txt"), "keep");
    await cookieStore.save(PROFILE_A, [{ name: "sid", value: "v", domain: "a.example" }]);
    await assert.rejects(() => b1.remove(PROFILE_A));
    assert.equal(existsSync(join(shared, "downloads", "profile-" + PROFILE_A, "keep.txt")), true, "remove deleted through ancestor symlink");
    assert.equal(existsSync(join(dir, "c", PROFILE_A)), true, "remove wiped cookies before rejecting unsafe base");
    for (const suffix of ["/", "/."]) {
      const b2 = new ProfileBrowser(cdp, cookieStore, { downloadBase: join(dir, "link") + suffix, navigateWait: 5 });
      const o = await b2.open({ id: PROFILE_B, startup_urls: [] }, activate);
      assert.equal(o.downloads_denied, true, `suffix ${suffix} bypassed symlink check`);
      await b2.close(PROFILE_B);
    }
    const b3 = new ProfileBrowser(cdp, cookieStore, { downloadBase: "rel-dl", navigateWait: 5 });
    const o3 = await b3.open({ id: PROFILE_B, startup_urls: [] }, activate);
    assert.equal(o3.downloads_denied, true);
    assert.equal(calls.some((c) => c.params?.downloadPath && !c.params.downloadPath.startsWith("/")), false);
    await b3.close(PROFILE_B);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave43: fresh final deny failure retained window reports honestly; final verify denies first", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave43-deny-"));
  try {
    const base = join(dir, "downloads"); const shared = join(dir, "shared"); mkdirSync(shared);
    const leaf = join(base, "profile-" + PROFILE_A);
    const { cdp, calls, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { downloadBase: base, navigateWait: 5 });
    // Swap during activate, deny succeeds: deny-first + ensure deny = 2 denies.
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => {
      rmSync(leaf, { recursive: true, force: true }); symlinkSync(shared, leaf);
      return `sid-${t.targetId}`;
    });
    assert.equal(opened.downloads_denied, true);
    const denies = calls.filter((c) => c.method === "Browser.setDownloadBehavior" && c.params.behavior === "deny").length;
    assert.equal(denies, 2, `final re-verify not deny-first, denies=${denies}`);
    await browser.close(PROFILE_A);
    // Swap during activate, deny + rollback close both fail: retained
    // window must not claim isolation.
    rmSync(leaf, { force: true });
    faults.denyDownloads = true; faults.dispose = true; faults.closeTarget = true;
    await assert.rejects(
      browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => {
        rmSync(leaf, { recursive: true, force: true }); symlinkSync(shared, leaf);
        return `sid-${t.targetId}`;
      }),
      (e) => /已保留档案/.test(e.message) && e.code === "downloads_deny_failed",
    );
    assert.equal(browser.profiles.has(PROFILE_A), true);
    const listed = browser.list().find((i) => i.id === PROFILE_A);
    assert.equal(listed.downloads_isolated, false, "retained downloadable window claims isolation");
    assert.equal(listed.downloads_denied, false);
    assert.equal(listed.downloads_reason, "deny_failed");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave43: reuse deny failure with window closed but save failed reports closed", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave43-deny2-"));
  try {
    const base = join(dir, "downloads"); const shared = join(dir, "shared"); mkdirSync(shared);
    const { cdp, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { downloadBase: base, navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    const leaf = join(base, "profile-" + PROFILE_A);
    rmSync(leaf, { recursive: true, force: true }); symlinkSync(shared, leaf);
    faults.denyDownloads = true; faults.malformedGetCookies = true;
    await assert.rejects(
      browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`),
      (e) => /已关闭窗口/.test(e.message) && /Cookie 保存失败/.test(e.message),
    );
    assert.equal(browser.profiles.has(PROFILE_A), false);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave43: remove stale flipping during wipe must not delete downloads or land success", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave43-stale-"));
  try {
    const base = join(dir, "downloads");
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { downloadBase: base, navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    writeFileSync(join(base, "profile-" + PROFILE_A, "keep.txt"), "keep");
    let stale = false;
    const origWipe = browser.wipeCookieFile.bind(browser);
    browser.wipeCookieFile = async (id) => { await origWipe(id); stale = true; };
    await assert.rejects(browser.remove(PROFILE_A, { stale: () => stale }), (e) => e.code === "browser_stale");
    assert.equal(existsSync(join(base, "profile-" + PROFILE_A, "keep.txt")), true, "downloads deleted after stale flip during wipe");
    browser.wipeCookieFile = origWipe;
    await browser.remove(PROFILE_A);
    assert.equal(existsSync(join(base, "profile-" + PROFILE_A)), false);
    // Rotate: stale flipping during wipe must not land success either.
    await browser.open({ id: PROFILE_B, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    stale = false;
    browser.wipeCookieFile = async (id) => { await origWipe(id); stale = true; };
    await assert.rejects(browser.rotate(PROFILE_B, { stale: () => stale }), (e) => e.code === "browser_stale");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave43: open rollback dispose carries command timeout", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave43-dispose-"));
  try {
    const { cdp } = createMockCDP();
    const seen = [];
    const wrapped = async (m, p, s, timeout) => { seen.push({ m, timeout }); return cdp(m, p, s, timeout); };
    const cookies = { directory: dir, load: async () => { throw new Error("load failed"); }, save: async () => {} };
    const browser = new ProfileBrowser(wrapped, cookies, { navigateWait: 5, commandTimeout: 4321 });
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`));
    const dispose = seen.find((c) => c.m === "Target.disposeBrowserContext");
    assert.ok(dispose, "rollback dispose not called");
    assert.equal(dispose.timeout, 4321, "rollback dispose has no CDP timeout");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave44: stale after region replay completed must not false-warn", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave44-replay-"));
  try {
    const { cdp, calls } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, timezone: "Asia/Tokyo", startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    let stale = false;
    const wrappedActivate = async (t) => `sid-${t.targetId}`;
    // Flip stale when the new timezone override lands (replay itself has
    // no stale check, so it completes; the post-replay check throws).
    const origCdp = browser.cdp;
    browser.cdp = async (m, p, s, timeout) => {
      const r = await origCdp(m, p, s, timeout);
      if (m === "Emulation.setTimezoneOverride" && p.timezoneId === "Europe/London") stale = true;
      return r;
    };
    await assert.rejects(
      browser.open({ id: PROFILE_A, timezone: "Europe/London", startup_urls: [] }, wrappedActivate, { stale: () => stale }),
      (e) => e.code === "browser_stale",
    );
    assert.ok(calls.some((c) => c.method === "Emulation.setTimezoneOverride" && c.params.timezoneId === "Europe/London"));
    const listed = browser.list().find((i) => i.id === PROFILE_A);
    assert.equal(listed.session_override_error, "", "replay completed but false region warning recorded");
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave44: unknown-context dispose is terminal, orphan self-heals", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave44-orphan-"));
  try {
    const { cdp } = createMockCDP();
    const wrapped = async (m, p, s, timeout) => {
      if (m === "Target.disposeBrowserContext") throw new Error(`Failed to find context with id ${p.browserContextId}`);
      return cdp(m, p, s, timeout);
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    await browser.close(PROFILE_A);
    assert.equal(browser.orphanContexts.size, 0, "unknown-context registered as permanent orphan");
    const summary = await browser.shutdown();
    assert.equal(summary.failures.some((f) => /orphan/.test(f.error)), false, JSON.stringify(summary));
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave44: malformed startup_urls / spec fields throw instead of silent fallback", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave44-spec-"));
  try {
    const { cdp, calls } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const activate = async (t) => `sid-${t.targetId}`;
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: ["https://example.com:99999/shop"] }, activate), /启动页面无效/);
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: Array(9).fill("https://example.com/") }, activate), /启动页面无效/);
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [], timezone: 123 }, activate), /区域设置无效|时区无效/);
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [], browser_language: 456 }, activate), /区域设置无效|语言无效/);
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [], viewport: { width: "wide", height: 900 } }, activate), /视口无效/);
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [], webrtc_policy: "blocked-please" }, activate), /WebRTC|webrtc/i);
    assert.equal(calls.some((c) => c.method === "Page.navigate" && /bing/.test(c.params.url)), false, "silently opened Bing");
    assert.equal(browser.profiles.size, 0);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave44: pre-final failure retained window must not claim isolation", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave44-prefinal-"));
  try {
    const base = join(dir, "downloads"); const shared = join(dir, "shared"); mkdirSync(shared);
    const leaf = join(base, "profile-" + PROFILE_A);
    const { cdp, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { downloadBase: base, navigateWait: 5 });
    faults.dispose = true; faults.closeTarget = true;
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [] }, async () => {
      rmSync(leaf, { recursive: true, force: true }); symlinkSync(shared, leaf);
      throw new Error("activate failed (simulated)");
    }));
    assert.equal(browser.profiles.has(PROFILE_A), true, "window not retained");
    const listed = browser.list().find((i) => i.id === PROFILE_A);
    assert.equal(listed.downloads_isolated, false, "retained pre-final window claims isolation");
    // wave54: rollback closeLocked denies first and it landed, so the
    // retained window honestly reports denied (reason stays stale).
    assert.equal(listed.downloads_denied, true);
    assert.equal(listed.downloads_reason, "verify_stale");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave44: relative downloadBase remove refuses instead of fake success", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave44-rel-"));
  try {
    const cookieStore = new AccountLoginCookies(join(dir, "c"));
    await cookieStore.save(PROFILE_A, [{ name: "sid", value: "v", domain: "a.example" }]);
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, cookieStore, { downloadBase: "rel-dl", navigateWait: 5 });
    await assert.rejects(browser.remove(PROFILE_A), /下载目录/);
    assert.equal(existsSync(join(dir, "c", PROFILE_A)), true, "cookies wiped before rejecting invalid base");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave44: late work after normal shutdown summary must not run", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave44-late-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    await browser.shutdown();
    let ran = false;
    await assert.rejects(browser.enqueue(PROFILE_A, async () => { ran = true; }, { force: true }));
    assert.equal(ran, false, "late op ran after summary final");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave45: rollback dispose malformed reply registers orphan, keeps original error", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave45-rollback-"));
  try {
    const { cdp } = createMockCDP();
    const wrapped = async (m, p, s, timeout) => {
      if (m === "Target.disposeBrowserContext") return undefined;
      return cdp(m, p, s, timeout);
    };
    const enospc = new Error("load failed"); enospc.code = "ENOSPC";
    const cookies = { directory: dir, load: async () => { throw enospc; }, save: async () => {} };
    const browser = new ProfileBrowser(wrapped, cookies, { navigateWait: 5 });
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`),
      (e) => /未能打开/.test(e.message) && e.code === "ENOSPC");
    assert.equal(browser.orphanContexts.size, 1, "malformed rollback dispose orphan not registered");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave45: foreign pre-check failure must not dispose-kill foreign page", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave45-foreign-"));
  try {
    const { cdp, liveTargets, calls, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    browser.ownership.claim("victim", "login:x");
    liveTargets.set("victim", entry.browserContextId);
    liveTargets.delete(opened.tab_id);
    faults.getTargets = true;
    const disposeBefore = calls.filter((c) => c.method === "Target.disposeBrowserContext").length;
    await assert.rejects(browser.rotate(PROFILE_A), /关闭失败/);
    assert.equal(liveTargets.has("victim"), true, "foreign tab killed when pre-check failed");
    assert.equal(browser.profiles.has(PROFILE_A), true, "tracking dropped on unverified close");
    assert.equal(calls.filter((c) => c.method === "Target.disposeBrowserContext").length, disposeBefore,
      "dispose issued despite failed foreign pre-check");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave45: malformed viewport scale/type throws instead of silent degrade", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave45-viewport-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const activate = async (t) => `sid-${t.targetId}`;
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [], viewport: { width: 1920, height: 1080, scale: 99 } }, activate), /视口无效/);
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [], viewport: { width: 1920, height: 1080, scale: "bad" } }, activate), /视口无效/);
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [], viewport: { width: "1920", height: 1080 } }, activate), /视口无效/);
    assert.equal(browser.profiles.size, 0);
    await browser.open({ id: PROFILE_A, startup_urls: [], viewport: { width: 1920, height: 1080, scale: 2 } }, activate);
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave45: shutdown is idempotent, second call keeps save-failure summary", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave45-shutdown-"));
  try {
    const { cdp } = createMockCDP();
    const cookies = { directory: dir, load: async () => [], save: async () => { throw new Error("save failed"); } };
    const browser = new ProfileBrowser(cdp, cookies, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    const first = await browser.shutdown();
    assert.ok(first.failures.some((f) => f.id === PROFILE_A), JSON.stringify(first));
    const second = await browser.shutdown();
    assert.ok(second.failures.some((f) => f.id === PROFILE_A),
      `second shutdown washed failure clean: ${JSON.stringify(second)}`);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave46: fresh multi-startup first tab closed must not create later tabs or leave residual window", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave46-fresh-"));
  try {
    const urls = ["https://example.com/", "https://example.org/"];
    // S1: first tab closed during its activate.
    {
      const { cdp, liveTargets, calls } = createMockCDP();
      let browser;
      browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "a")), { navigateWait: 5 });
      let first = true;
      const activate = async (t) => {
        if (first) { first = false; liveTargets.delete(t.targetId); void browser.targetClosed(t.targetId); }
        return `sid-${t.targetId}`;
      };
      await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: urls }, activate), /窗口已关闭/);
      await waitForProfileClosed(browser, PROFILE_A, "residual profile cleanup");
      assert.equal(calls.filter((c) => c.method === "Target.createTarget").length, 1,
        "later startup tab created after user closed first tab");
      assert.equal(browser.profiles.has(PROFILE_A), false, "residual profile kept");
      assert.equal(liveTargets.size, 0, "residual live tab left");
    }
    // S2: first tab closed during final re-verify, both tabs already built;
    // residual startup tab must be closed (cookies persisted), not固化.
    {
      const { cdp, liveTargets, contextCookies } = createMockCDP();
      let denyCount = 0; let browser;
      const wrapped = async (m, p, s) => {
        const result = await cdp(m, p, s);
        if (m === "Browser.setDownloadBehavior" && p.behavior === "deny" && ++denyCount === 3) {
          const [tabId] = [...liveTargets.keys()];
          liveTargets.delete(tabId);
          void browser.targetClosed(tabId);
        }
        return result;
      };
      browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "b")), { navigateWait: 5 });
      const activate = async (t) => {
        contextCookies.set(t.browserContextId, [{ name: "sid", value: "1", domain: "example.com", path: "/" }]);
        return `sid-${t.targetId}`;
      };
      await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: urls }, activate), /窗口已关闭/);
      await waitForProfileClosed(browser, PROFILE_A, "residual startup window cleanup");
      assert.equal(browser.profiles.has(PROFILE_A), false, "residual startup window kept after final-verify close");
      assert.equal(liveTargets.size, 0, "residual startup tab still live");
      const jar = await new AccountLoginCookies(join(dir, "b")).load(PROFILE_A);
      assert.equal(jar.length, 1, "cookie persist lost closing residual startup window");
    }
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave46: orphan retry cools down across opens and flight is snapshot-bounded", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave46-orphan-"));
  try {
    const { cdp } = createMockCDP();
    let disposeCalls = 0;
    const wrapped = async (m, p, s, t) => {
      if (m === "Target.disposeBrowserContext") {
        disposeCalls++;
        if (p.browserContextId === "ctx-a") browser.addOrphanContext("ctx-late");
        throw new Error("dispose wedged (simulated)");
      }
      return cdp(m, p, s, t);
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    browser.addOrphanContext("ctx-a");
    await browser.retryOrphanContexts();
    assert.equal(disposeCalls, 1, "late orphan extended the flight");
    await browser.retryOrphanContexts();
    assert.equal(disposeCalls, 2, "only the late (never-attempted) orphan should retry; ctx-a in cooldown");
    await browser.retryOrphanContexts();
    assert.equal(disposeCalls, 2, "sequential retries re-fired cooled-down orphans");
    await browser.retryOrphanContexts({ force: true });
    assert.equal(disposeCalls, 4, "force (shutdown) must bypass cooldown");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave46: repeat close after save-failed close reports save failure, not success", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave46-close-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    browser.cookieSaveErrors.set(PROFILE_A, "浏览器档案已关闭，但 Cookie 保存失败，登录状态可能未保留");
    await assert.rejects(browser.close(PROFILE_A), /已关闭，但 Cookie 保存失败/);
    assert.equal(browser.cookieSaveErrors.has(PROFILE_A), true, "save error record dropped");
    // Never-opened id stays idempotent success.
    await browser.close(PROFILE_B);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave47: group/other-writable download ancestor denies isolation, sticky ancestor allows", async (t) => {
  if (process.platform === "win32") { t.skip("POSIX mode bits"); return; }
  const dir = mkdtempSync(join(tmpdir(), "nc-wave47-ancestor-"));
  try {
    const loose = join(dir, "loose");
    mkdirSync(loose); chmodSync(loose, 0o777);
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { downloadBase: join(loose, "downloads"), navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (target) => `sid-${target.targetId}`);
    assert.equal(opened.downloads_isolated, false, "0777 ancestor still reported isolated: base can be renamed away and swapped");
    assert.equal(opened.downloads_denied, true);
    assert.notEqual(opened.downloads_reason, "");
    await browser.close(PROFILE_A);
    // Sticky ancestor (/tmp model): others cannot rename our base.
    chmodSync(loose, 0o1777);
    const opened2 = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (target) => `sid-${target.targetId}`);
    assert.equal(opened2.downloads_isolated, true, "sticky ancestor wrongly denied");
    await browser.close(PROFILE_A);
    // Group-writable without sticky is also a rename route.
    chmodSync(loose, 0o775);
    const opened3 = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (target) => `sid-${target.targetId}`);
    assert.equal(opened3.downloads_isolated, false, "0775 ancestor still reported isolated");
    assert.equal(opened3.downloads_denied, true);
    await browser.close(PROFILE_A);
  } finally { chmodSync(join(dir, "loose"), 0o700); rmSync(dir, { recursive: true, force: true }); }
});

test("wave48: non-string profile id rejected, close does not fake success", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave48-id-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    await assert.rejects(browser.close([PROFILE_A]), /档案无效/);
    assert.equal(browser.profiles.has(PROFILE_A), true, "array id closed the real profile");
    await assert.rejects(browser.rotate([PROFILE_A]), /档案无效/);
    await assert.rejects(browser.remove(new String(PROFILE_A)), /档案无效/);
    await browser.close(PROFILE_A);
    assert.equal(browser.profiles.has(PROFILE_A), false);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave48: invalid language with valid locale does not claim host fallback or mask timezone failure", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave48-region-"));
  try {
    const { cdp, faults } = createMockCDP();
    faults.timezoneOverride = true;
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const opened = await browser.open(
      { id: PROFILE_A, startup_urls: [], browser_language: "zh_CN", locale: "ja_JP.UTF-8", timezone: "Asia/Tokyo" },
      async (t) => `sid-${t.targetId}`);
    assert.match(opened.session_override_error, /时区/, "timezone failure masked by language warning");
    assert.doesNotMatch(opened.session_override_error, /回退宿主机语言/,
      "valid locale applied but warning claims host-language fallback");
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave48: residual startup close save failure is reported, not swallowed", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave48-residual-"));
  try {
    const { cdp, liveTargets, contextCookies } = createMockCDP();
    let denyCount = 0; let browser;
    const wrapped = async (m, p, s) => {
      const result = await cdp(m, p, s);
      if (m === "Browser.setDownloadBehavior" && p.behavior === "deny" && ++denyCount === 3) {
        const [tabId] = [...liveTargets.keys()];
        liveTargets.delete(tabId);
        void browser.targetClosed(tabId);
      }
      return result;
    };
    const store = {
      directory: join(dir, "b"),
      load: async () => [],
      save: async () => { throw new Error("disk full (simulated)"); },
    };
    browser = new ProfileBrowser(wrapped, store, { navigateWait: 5 });
    const activate = async (t) => {
      contextCookies.set(t.browserContextId, [{ name: "sid", value: "1", domain: "example.com", path: "/" }]);
      return `sid-${t.targetId}`;
    };
    await assert.rejects(
      browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/", "https://example.org/"] }, activate),
      /Cookie 保存失败/, "save failure during residual close swallowed");
    assert.equal(browser.profiles.has(PROFILE_A), false);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave48: force orphan retry is not swallowed by an in-flight non-force flight", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave48-orphan-"));
  try {
    const { cdp } = createMockCDP();
    const disposed = [];
    let releaseB;
    const gateB = new Promise((r) => { releaseB = r; });
    const wrapped = async (m, p, s, t) => {
      if (m === "Target.disposeBrowserContext") {
        disposed.push(p.browserContextId);
        if (p.browserContextId === "ctx-b") await gateB;
        return {};
      }
      return cdp(m, p, s, t);
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    browser.addOrphanContext("ctx-a");
    browser.orphanAttemptedAt.set("ctx-a", Date.now()); // in cooldown
    browser.addOrphanContext("ctx-b");
    const flight = browser.retryOrphanContexts(); // non-force: ctx-b only, gated
    const forced = browser.retryOrphanContexts({ force: true });
    releaseB();
    await flight;
    await forced;
    assert.ok(disposed.includes("ctx-a"), "force retry never attempted cooled-down orphan");
    assert.equal(browser.orphanContexts.size, 0);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave48: createTarget reply naming an adopted popup fails closed, popup not navigated", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave48-popup-"));
  try {
    const { cdp } = createMockCDP();
    let browser;
    let creates = 0;
    const navigated = [];
    const wrapped = async (method, params, sessionId) => {
      if (method === "Page.navigate") navigated.push(params.url);
      const result = await cdp(method, params, sessionId);
      if (method === "Target.createTarget") {
        creates++;
        if (creates === 2) {
          // User popup from the first tab is adopted during the second
          // createTarget flight; a faulty reply then names the popup.
          const first = [...browser.profiles.get(PROFILE_A).targets][0];
          browser.tab({ targetId: "popup-1", openerId: first, browserContextId: params.browserContextId, type: "page", url: "https://popup.example/" });
          return { targetId: "popup-1" };
        }
      }
      return result;
    };
    browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await assert.rejects(
      browser.open({ id: PROFILE_A, startup_urls: ["https://a.example/", "https://b.example/"] }, async (tab) => `sid-${tab.targetId}`),
      /未能打开|已保留/,
    );
    assert.equal(navigated.includes("https://b.example/"), false, "startup URL navigated into user popup");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave48: shutdown orphan flight does not lose orphans added during the flight", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave48-orphan-"));
  try {
    let releaseA;
    const gateA = new Promise((resolve) => { releaseA = resolve; });
    const disposed = [];
    const browser = new ProfileBrowser(async (method, params) => {
      if (method === "Target.disposeBrowserContext") {
        disposed.push(params.browserContextId);
        if (params.browserContextId === "ctx-a") await gateA;
        return {};
      }
      return {};
    }, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    browser.orphanContexts.add("ctx-a");
    const shutting = browser.shutdown();
    await new Promise((resolve) => setTimeout(resolve, 20));
    // Late close adds a new orphan while the force flight is running;
    // its queue has already drained, so the old break condition
    // (queues empty) never gave it a shutdown dispose attempt.
    browser.addOrphanContext("ctx-b");
    releaseA();
    const summary = await shutting;
    assert.ok(disposed.includes("ctx-b"), "orphan added during shutdown flight never retried: " + disposed.join(","));
    assert.equal(summary.failures.some((f) => f.id === "ctx-b"), false, JSON.stringify(summary));
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave49: download-type startup navigation records navigation_error, not clean success", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave49-dlnav-"));
  try {
    const { cdp } = createMockCDP();
    const wrapped = async (m, p, s) => m === "Page.navigate" ? { frameId: "f1", isDownload: true } : cdp(m, p, s);
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/file"] }, async (t) => `sid-${t.targetId}`);
    assert.notEqual(opened.navigation_error, "", "isDownload navigation reported clean");
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave49: close captures cookie set during foreign pre-check window", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave49-closewin-"));
  try {
    const { cdp, contextCookies } = createMockCDP();
    let browser; let armed = false;
    const wrapped = async (m, p, s) => {
      if (armed && m === "Target.getTargets") {
        armed = false;
        const ctx = browser.profiles.get(PROFILE_A).browserContextId;
        contextCookies.set(ctx, [{ name: "fresh", value: "2", domain: "example.com", path: "/" }]);
      }
      return cdp(m, p, s);
    };
    const store = new AccountLoginCookies(join(dir, "c"));
    browser = new ProfileBrowser(wrapped, store, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    armed = true;
    await browser.close(PROFILE_A);
    const saved = await store.load(PROFILE_A);
    assert.ok(saved.some((c) => c.name === "fresh"), "cookie set in pre-check window lost: " + JSON.stringify(saved));
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave49: shutdown summary does not fake-close save failures evicted past cap", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave49-evict-"));
  try {
    const browser = new ProfileBrowser(async (m) => {
      if (m === "Storage.getCookies") return { cookies: [] };
      if (m === "Target.getTargets") return { targetInfos: [] };
      return {};
    }, { directory: join(dir, "b"), load: async () => [], save: async () => { throw new Error("disk full (simulated)"); } }, { navigateWait: 5 });
    for (let i = 0; i < 129; i++) {
      const id = i.toString(16).padStart(24, "0");
      browser.profiles.set(id, { id, browserContextId: "ctx-" + i, targets: new Set(), overrideErrors: new Map(), navigationErrors: new Map(), persistGeneration: 0, proxy: null });
      browser.contexts.set("ctx-" + i, id);
    }
    const summary = await browser.shutdown();
    assert.equal(summary.closed.length, 0, "evicted save failures fake-closed: " + JSON.stringify(summary.closed));
    assert.equal(summary.failures.length, 129, "failures under-reported: " + summary.failures.length);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave49: filesystem-root download base fails closed, never chmodded/allowed", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave49-rootbase-"));
  try {
    const { cdp, calls } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5, downloadBase: "/" });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    assert.equal(opened.downloads_isolated, false, "root download base reported isolated");
    assert.equal(calls.some((c) => c.method === "Browser.setDownloadBehavior" && c.params.behavior === "allowAndName"), false);
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave50: orphan context keeps its route proxy until dispose is confirmed", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave50-orphanproxy-"));
  try {
    let disposeFails = true;
    const browser = new ProfileBrowser(async (m) => {
      if (m === "Storage.getCookies") return { cookies: [] };
      if (m === "Target.getTargets") return { targetInfos: [] };
      if (m === "Target.disposeBrowserContext" && disposeFails) throw new Error("dispose failed (simulated)");
      return {};
    }, { directory: join(dir, "b"), load: async () => [], save: async () => {} }, { navigateWait: 5 });
    let proxyClosed = false;
    browser.profiles.set(PROFILE_A, { id: PROFILE_A, browserContextId: "ctx-orphan", targets: new Set(), overrideErrors: new Map(), navigationErrors: new Map(), persistGeneration: 0, proxy: { close: () => { proxyClosed = true; } } });
    browser.contexts.set("ctx-orphan", PROFILE_A);
    await browser.close(PROFILE_A);
    assert.equal(browser.orphanContexts.has("ctx-orphan"), true, "failed dispose must register orphan");
    assert.equal(proxyClosed, false, "proxy closed while orphan context still alive: freed port can be rebound by another profile and hijack egress");
    disposeFails = false;
    await browser.retryOrphanContexts({ force: true });
    assert.equal(browser.orphanContexts.size, 0, "orphan not cleared after confirmed dispose");
    assert.equal(proxyClosed, true, "proxy leaked after orphan dispose confirmed");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave50: close re-persists cookies set during residual-close after dispose failure", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave50-residual-"));
  try {
    const { cdp, contextCookies } = createMockCDP();
    let browser; let disposeCalls = 0;
    const wrapped = async (m, p, s) => {
      if (m === "Target.disposeBrowserContext" && ++disposeCalls === 1) throw new Error("dispose failed (simulated)");
      if (m === "Target.closeTarget") {
        const ctx = browser.profiles.get(PROFILE_A).browserContextId;
        contextCookies.set(ctx, [{ name: "fresh", value: "2", domain: "example.com", path: "/" }]);
      }
      return cdp(m, p, s);
    };
    const store = new AccountLoginCookies(join(dir, "c"));
    browser = new ProfileBrowser(wrapped, store, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    await browser.close(PROFILE_A);
    const saved = await store.load(PROFILE_A);
    assert.ok(saved.some((c) => c.name === "fresh"), "cookie set during residual close lost: " + JSON.stringify(saved));
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave51: reuse nav retry uses the new spec startup urls by slot, not the stale failed urls", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave51-"));
  try {
    const { cdp, calls, liveTargets } = createMockCDP();
    let navCount = 0;
    const wrapped = async (method, params, sessionId) => {
      if (method === "Page.navigate" && ++navCount <= 2) return { frameId: "f", errorText: "net::ERR_NAME_NOT_RESOLVED" };
      return cdp(method, params, sessionId);
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    const opened = await browser.open(
      { id: PROFILE_A, startup_urls: ["https://old-a.example/", "https://old-b.example/"] }, activate);
    assert.match(opened.navigation_error, /启动页面未能打开/);
    const tabs = [...liveTargets.keys()];
    calls.length = 0;
    // User fixed the startup pages; retry must navigate the new urls,
    // each failed tab to its own slot, not resurrect the old ones.
    const reused = await browser.open(
      { id: PROFILE_A, startup_urls: ["https://new-a.example/", "https://new-b.example/"] }, activate);
    const navs = calls.filter((c) => c.method === "Page.navigate");
    assert.deepEqual(navs.map((c) => [c.sessionId, c.params.url]),
      [[`sid-${tabs[0]}`, "https://new-a.example/"], [`sid-${tabs[1]}`, "https://new-b.example/"]]);
    assert.equal(reused.navigation_error, "");
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave51: reuse nav retry of a background tab runs after its region replay", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave51-"));
  try {
    const { cdp, calls, liveTargets } = createMockCDP();
    let navCount = 0;
    const wrapped = async (method, params, sessionId) => {
      if (method === "Page.navigate" && ++navCount === 1) return { frameId: "f", errorText: "net::ERR_NAME_NOT_RESOLVED" };
      return cdp(method, params, sessionId);
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const activate = async (tab) => `sid-${tab.targetId}`;
    await browser.open(
      { id: PROFILE_A, timezone: "America/New_York", startup_urls: ["https://bad.example/", "https://good.example/"] }, activate);
    const tabs = [...liveTargets.keys()];
    calls.length = 0;
    // Background failed tab (tabs[0]) retried before its replay loaded
    // the page under the old timezone, then overrides landed on top
    // without a reload.
    await browser.open(
      { id: PROFILE_A, timezone: "Asia/Tokyo", startup_urls: ["https://bad.example/", "https://good.example/"] }, activate);
    const replayAt = calls.findIndex((c) => c.method === "Emulation.setTimezoneOverride" && c.sessionId === `sid-${tabs[0]}` && c.params.timezoneId === "Asia/Tokyo");
    const navAt = calls.findIndex((c) => c.method === "Page.navigate" && c.sessionId === `sid-${tabs[0]}`);
    assert.ok(replayAt >= 0 && navAt >= 0, JSON.stringify(calls.map((c) => [c.method, c.sessionId])));
    assert.ok(replayAt < navAt, "background retry navigated before region replay");
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave52: close re-persist success after residual close clears earlier saveError", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave52-"));
  try {
    const { cdp } = createMockCDP();
    let disposeCalls = 0;
    const wrapped = async (m, p, s) => {
      if (m === "Target.disposeBrowserContext" && ++disposeCalls === 1) throw new Error("dispose failed (simulated)");
      return cdp(m, p, s);
    };
    let saves = 0; const saved = [];
    const store = { directory: join(dir, "c"), load: async () => [], delete: async () => {},
      save: async (id, cookies) => { if (++saves <= 2) throw new Error("disk full (simulated)"); saved.push(cookies); } };
    const browser = new ProfileBrowser(wrapped, store, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    await browser.close(PROFILE_A); // re-persist (3rd save) succeeds: must not report save failure
    assert.ok(saved.length >= 1, "re-persist never landed");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave52: download-type startup url is not re-downloaded on reuse with same spec", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave52-"));
  try {
    const { cdp } = createMockCDP();
    let navCount = 0;
    const wrapped = async (m, p, s) => m === "Page.navigate" ? (navCount++, { frameId: "f", isDownload: true }) : cdp(m, p, s);
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const activate = async (t) => `sid-${t.targetId}`;
    const opened = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/file.zip"] }, activate);
    assert.match(opened.navigation_error, /下载/);
    const reused = await browser.open({ id: PROFILE_A, startup_urls: ["https://example.com/file.zip"] }, activate);
    assert.equal(navCount, 1, "reuse re-downloaded the same startup url");
    assert.match(reused.navigation_error, /下载/, "warning must stay while startup page is a download");
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave52: deferred navigate late failure after manual navigation records no warning", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave52-"));
  try {
    const { cdp, calls, liveTargets } = createMockCDP();
    let resolveNav;
    const wrapped = async (m, p, s) => m === "Page.navigate"
      ? new Promise((resolve) => { resolveNav = resolve; }) : cdp(m, p, s);
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const activate = async (t) => `sid-${t.targetId}`;
    await browser.open({ id: PROFILE_A, startup_urls: ["https://slow.example/"] }, activate);
    const [targetId] = [...liveTargets.keys()];
    const entry = browser.profiles.get(PROFILE_A);
    browser.tab({ targetId, browserContextId: entry.browserContextId, type: "page", url: "https://user.example/page" });
    resolveNav({ frameId: "f", errorText: "net::ERR_ABORTED" });
    await new Promise((r) => setTimeout(r, 20));
    assert.equal(browser.list().find((i) => i.id === PROFILE_A).navigation_error || "", "",
      "late failure after manual navigation must not warn / hijack on reuse");
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave52: rotate force-disposes own orphan context instead of leaving it for cooldown retry", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave52-"));
  try {
    const { cdp, calls, faults } = createMockCDP();
    const store = new AccountLoginCookies(join(dir, "c"));
    const browser = new ProfileBrowser(cdp, store, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    faults.dispose = true;
    await browser.close(PROFILE_A);
    assert.equal(browser.orphanContexts.size, 1);
    faults.dispose = false; // dispose recovers: rotate must attempt it now, not wait out cooldown/open
    calls.length = 0;
    await browser.rotate(PROFILE_A);
    assert.ok(calls.some((c) => c.method === "Target.disposeBrowserContext"),
      "rotate made no dispose attempt on own orphan");
    assert.equal(browser.orphanContexts.size, 0, "orphan identity left live after rotate");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave52: deny-failed closed-window paths keep downloads_deny_failed code", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave52-"));
  try {
    const base = join(dir, "downloads"); const shared = join(dir, "shared"); mkdirSync(shared);
    const { cdp, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { downloadBase: base, navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    const leaf = join(base, "profile-" + PROFILE_A);
    rmSync(leaf, { recursive: true, force: true }); symlinkSync(shared, leaf);
    faults.denyDownloads = true;
    await assert.rejects(
      browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`),
      (e) => /已关闭窗口/.test(e.message) && e.code === "downloads_deny_failed");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave53: redirect snapshot then late real navigate failure still records warning", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave53-"));
  try {
    const { cdp, liveTargets } = createMockCDP();
    let resolveNav;
    const wrapped = async (m, p, s) => m === "Page.navigate"
      ? new Promise((resolve) => { resolveNav = resolve; }) : cdp(m, p, s);
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: ["http://example.com/"] }, async (t) => `sid-${t.targetId}`);
    const [targetId] = [...liveTargets.keys()];
    const entry = browser.profiles.get(PROFILE_A);
    // Redirect commit (http->https/login) is not manual navigation.
    browser.tab({ targetId, browserContextId: entry.browserContextId, type: "page", url: "https://example.com/login" });
    resolveNav({ frameId: "f", errorText: "net::ERR_TIMED_OUT" });
    await new Promise((r) => setTimeout(r, 20));
    assert.match(browser.list().find((i) => i.id === PROFILE_A).navigation_error || "", /ERR_TIMED_OUT/,
      "redirect snapshot swallowed a real late navigate failure");
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave53: reuse nav-retry skips tab whose region replay failed, keeps warning", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave53-"));
  try {
    const { cdp, calls, liveTargets, faults } = createMockCDP();
    let navCount = 0;
    const wrapped = async (m, p, s) => {
      if (m === "Page.navigate" && ++navCount === 1) return { frameId: "f", errorText: "net::ERR_NAME_NOT_RESOLVED" };
      return cdp(m, p, s);
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const activate = async (t) => `sid-${t.targetId}`;
    await browser.open({ id: PROFILE_A, timezone: "America/New_York", startup_urls: ["https://bad.example/", "https://good.example/"] }, activate);
    const tabs = [...liveTargets.keys()];
    faults.timezoneOverride = true; // replay fails for background tab tabs[0]
    calls.length = 0;
    const reused = await browser.open({ id: PROFILE_A, timezone: "Asia/Tokyo", startup_urls: ["https://bad.example/", "https://good.example/"] }, activate);
    assert.equal(calls.some((c) => c.method === "Page.navigate" && c.sessionId === `sid-${tabs[0]}`), false,
      "nav-retry navigated on a fresh session without region overrides");
    assert.match(reused.navigation_error, /启动页面未能打开/, "warning must stay until region replay succeeds");
    faults.timezoneOverride = false;
    const again = await browser.open({ id: PROFILE_A, timezone: "Asia/Tokyo", startup_urls: ["https://bad.example/", "https://good.example/"] }, activate);
    assert.equal(again.navigation_error, "", "retry after replay recovery must clear warning");
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave53: closing all tabs during early reuse verify does not resurrect profile", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave53-"));
  try {
    const { cdp, liveTargets, contextCookies } = createMockCDP();
    let denyCount = 0; let killAt = 0; let browser;
    const wrapped = async (m, p, s) => {
      const result = await cdp(m, p, s);
      if (m === "Browser.setDownloadBehavior" && p.behavior === "deny" && ++denyCount === killAt) {
        const [tabId] = [...liveTargets.keys()];
        liveTargets.delete(tabId);
        void browser.targetClosed(tabId);
      }
      return result;
    };
    browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const activate = async (t) => `sid-${t.targetId}`;
    await browser.open({ id: PROFILE_A, startup_urls: [] }, activate);
    const entry = browser.profiles.get(PROFILE_A);
    contextCookies.set(entry.browserContextId, [{ name: "sid", value: "1", domain: "example.com", path: "/" }]);
    denyCount = 0; killAt = 1; // first deny-first of reuse, before live-tab check
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [] }, activate),
      (e) => e.code === "window_closed_during_open");
    await waitForProfileClosed(browser, PROFILE_A, "user-closed profile cleanup");
    assert.equal(browser.profiles.has(PROFILE_A), false, "user-closed profile was rebuilt/resurrected");
    const jar = await new AccountLoginCookies(join(dir, "c")).load(PROFILE_A);
    assert.equal(jar.length, 1, "cookies must persist before honouring the close");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave53: malformed name/number spec fields throw instead of silent inconsistent fallback", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave53-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const activate = async (t) => `sid-${t.targetId}`;
    await assert.rejects(browser.open({ id: PROFILE_A, name: 12345, number: "7", startup_urls: [] }, activate), /名称无效|编号无效/);
    await assert.rejects(browser.open({ id: PROFILE_A, name: "", number: "9".repeat(60000), startup_urls: [] }, activate), /编号无效/);
    await assert.rejects(browser.open({ id: PROFILE_A, name: null, number: -3, startup_urls: [] }, activate), /编号无效/);
    assert.equal(browser.profiles.has(PROFILE_A), false);
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, activate);
    assert.equal(opened.running, true);
    assert.equal(browser.profiles.get(PROFILE_A).name, "环境 #1");
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave53: persistCookiesLocked transient save failure retried once, success not reported as failure", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave53-"));
  try {
    const { cdp, contextCookies } = createMockCDP();
    let saves = 0; const saved = [];
    const store = { directory: join(dir, "c"), load: async () => [], delete: async () => {},
      save: async (id, cookies) => { if (++saves === 1) { const e = new Error("disk full (simulated)"); e.code = "ENOSPC"; throw e; } saved.push(cookies); } };
    const browser = new ProfileBrowser(cdp, store, { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    contextCookies.set(entry.browserContextId, [{ name: "sid", value: "1", domain: "example.com", path: "/" }]);
    saves = 0;
    await browser.enqueue(PROFILE_A, () => browser.persistCookiesLocked(PROFILE_A));
    assert.equal(saved.length, 1, "retry save never landed");
    assert.equal(entry.cookieSaveError || "", "", "stale save error kept after successful retry");
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave54: close denies downloads before persist/dispose window", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave54-"));
  try {
    const { cdp, calls } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { downloadBase: join(dir, "dl"), navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    calls.length = 0;
    await browser.close(PROFILE_A);
    const seq = calls.map((c) => c.method === "Browser.setDownloadBehavior" ? `dl:${c.params.behavior}` : c.method);
    assert.equal(seq[0], "dl:deny", `close did not deny first: ${seq.join(",")}`);
    assert.ok(seq.indexOf("dl:deny") < seq.indexOf("Target.disposeBrowserContext"));
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave54: applySession after shutdown emits no CDP; shutdown drains in-flight apply", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave54-"));
  try {
    const { cdp, calls } = createMockCDP();
    let gate = null;
    const wrapped = async (m, p, s) => { if (gate && m.startsWith("Emulation.")) await gate; return cdp(m, p, s); };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    let release; gate = new Promise((r) => { release = r; });
    let applied = false;
    const applying = browser.applySession(opened.tab_id, `sid-${opened.tab_id}`).then(() => { applied = true; });
    let shut = false;
    const shutting = browser.shutdown().then(() => { shut = true; });
    await new Promise((r) => setTimeout(r, 30));
    assert.equal(shut, false, "shutdown returned while applySession still in flight");
    release(); gate = null;
    await applying; await shutting;
    assert.equal(applied, true);
    calls.length = 0;
    await browser.applySession(opened.tab_id, `sid-${opened.tab_id}`);
    assert.equal(calls.some((c) => c.method.startsWith("Emulation.")), false, "applySession ran after shutdown summary");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave54: malformed timer config falls back instead of overflowing", async () => {
  const { cdp } = createMockCDP();
  const browser = new ProfileBrowser(cdp, { load: async () => [], save: async () => {}, delete: async () => {} },
    { shutdownTimeoutMs: 2 ** 31, commandTimeout: NaN, navigateTimeout: -1, navigateWait: Infinity, persistThrottleMs: -5 });
  assert.ok(browser.shutdownTimeoutMs <= 55000, `shutdownTimeoutMs=${browser.shutdownTimeoutMs}`);
  assert.equal(browser.commandTimeout, 12000);
  assert.equal(browser.navigateTimeout, 25000);
  assert.equal(browser.navigateWait, 2500);
  assert.equal(browser.persistThrottleMs, 1000);
});

test("wave54: early-close persist failure is reported, not swallowed", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave54-"));
  try {
    const { cdp, liveTargets } = createMockCDP();
    let denyCount = 0; let killAt = 0; let browser;
    const wrapped = async (m, p, s) => {
      const result = await cdp(m, p, s);
      if (m === "Browser.setDownloadBehavior" && p.behavior === "deny" && ++denyCount === killAt) {
        const [tabId] = [...liveTargets.keys()];
        liveTargets.delete(tabId);
        void browser.targetClosed(tabId);
      }
      return result;
    };
    const store = { directory: join(dir, "c"), load: async () => [], delete: async () => {},
      save: async () => { const e = new Error("disk full (simulated)"); e.code = "ENOSPC"; throw e; } };
    browser = new ProfileBrowser(wrapped, store, { navigateWait: 5 });
    const activate = async (t) => `sid-${t.targetId}`;
    await browser.open({ id: PROFILE_A, startup_urls: [] }, activate);
    denyCount = 0; killAt = 1;
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [] }, activate),
      (e) => e.code === "window_closed_during_open" && /Cookie 保存失败/.test(e.message));
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave54: reuse fallback skips destroyed last tab when live check fails", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave54-"));
  try {
    const { cdp, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const activated = [];
    const activate = async (t) => { activated.push(t.targetId); return `sid-${t.targetId}`; };
    const opened = await browser.open({ id: PROFILE_A, startup_urls: ["https://a.test/", "https://b.test/"] }, activate);
    const entry = browser.profiles.get(PROFILE_A);
    const dead = [...entry.targets].at(-1);
    assert.notEqual(dead, opened.tab_id);
    browser.rememberDestroyed(dead);
    faults.getTargets = true;
    const reopened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => {
      if (t.targetId === dead) throw new Error("activate dead tab (simulated)");
      return `sid-${t.targetId}`;
    });
    assert.equal(reopened.running, true);
    assert.equal(reopened.tab_id, opened.tab_id);
    faults.getTargets = false;
    await browser.close(PROFILE_A);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave55: foreign page arriving during close persist must not be dispose-killed", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave55-foreign-"));
  try {
    const { cdp, liveTargets, calls } = createMockCDP();
    let browser; let armed = false;
    const wrapped = async (m, p, s) => {
      if (armed && m === "Storage.getCookies") {
        armed = false;
        const entry = browser.profiles.get(PROFILE_A);
        browser.ownership.claim("victim55", "login:x");
        liveTargets.set("victim55", entry.browserContextId);
      }
      return cdp(m, p, s);
    };
    browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    const disposeBefore = calls.filter((c) => c.method === "Target.disposeBrowserContext").length;
    armed = true;
    await assert.rejects(browser.close(PROFILE_A), /关闭失败/);
    assert.equal(liveTargets.has("victim55"), true, "foreign page arriving in persist window killed by dispose");
    assert.equal(browser.profiles.has(PROFILE_A), true, "tracking dropped while foreign page live");
    assert.equal(calls.filter((c) => c.method === "Target.disposeBrowserContext").length, disposeBefore,
      "dispose issued despite foreign page arriving during persist");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave55: close deny failure stays visible after successful dispose", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave55-deny-"));
  try {
    const { cdp, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    (entry.navSuperseded ||= new Map()).set("stale-tab", 1);
    faults.denyDownloads = true;
    await browser.close(PROFILE_A);
    assert.equal(entry.navSuperseded.size, 0, "navSuperseded residue kept on closed entry");
    const record = browser.list().find((item) => item.id === PROFILE_A);
    assert.ok(record, "deny failure vanished with the entry: list() shows nothing");
    assert.equal(record.running, false);
    assert.equal(record.downloads_denied, false);
    assert.equal(record.downloads_reason, "deny_failed");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave55: reuse with every tab destroyed and live check failing never activates undefined", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave55-reuse-"));
  try {
    const { cdp, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    browser.rememberDestroyed(opened.tab_id);
    faults.getTargets = true;
    const activated = [];
    await assert.rejects(browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => {
      activated.push(t.targetId);
      return `sid-${t.targetId}`;
    }), /激活失败/);
    assert.deepEqual(activated, [], "activateTab called with no live tab: " + JSON.stringify(activated));
    faults.getTargets = false;
    await browser.close(PROFILE_A).catch(() => {});
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave56: leaf swapped during final allowAndName is caught by post-allow recheck and denied", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave56-allow-"));
  try {
    const { cdp, calls } = createMockCDP();
    const downloadBase = join(dir, "downloads");
    const shared = join(dir, "shared");
    mkdirSync(shared, { recursive: true });
    const leaf = join(downloadBase, "profile-" + PROFILE_A);
    let allows = 0;
    const wrapped = async (m, p, s) => {
      // Swap the leaf for a symlink while the final (handoff) allow is
      // in flight: pre-allow checks already passed, so only a
      // post-allow recheck can catch it before isolated=true returns.
      if (m === "Browser.setDownloadBehavior" && p.behavior === "allowAndName" && ++allows === 2) {
        rmSync(leaf, { recursive: true, force: true });
        symlinkSync(shared, leaf);
      }
      return cdp(m, p, s);
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { downloadBase, navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    assert.equal(opened.downloads_isolated, false, "swapped leaf still reported isolated");
    assert.equal(opened.downloads_denied, true);
    const behaviors = calls.filter((c) => c.method === "Browser.setDownloadBehavior").map((c) => c.params.behavior);
    assert.equal(behaviors[behaviors.length - 1], "deny", "allow left in effect after swap: " + behaviors.join(","));
    await browser.close(PROFILE_A).catch(() => {});
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave58: async closeTarget still closing gets a grace poll before close is refused", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave58-grace-"));
  try {
    const { cdp, liveTargets, faults } = createMockCDP();
    const wrapped = async (m, p, s) => {
      // Chromium closeTarget can return before the tab is actually
      // gone; the target disappears a little later.
      if (m === "Target.closeTarget") {
        setTimeout(() => liveTargets.delete(p.targetId), 260);
        return {};
      }
      return cdp(m, p, s);
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5, closeGraceMs: 150 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    faults.dispose = true; // force the residual closeTarget path
    await browser.close(PROFILE_A);
    assert.equal(browser.profiles.has(PROFILE_A), false, "close refused while tab was still closing");
    assert.equal(liveTargets.size, 0, "residual tab left live");
    assert.equal(browser.destroyedIds.has(opened.tab_id), true, "confirmed-closed tab not tombstoned");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave59: rotate/remove clear the deny_failed ghost record", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave59-deny-ghost-"));
  try {
    const { cdp, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    // Deny-failed close leaves the wave55 error-only record.
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    faults.denyDownloads = true;
    await browser.close(PROFILE_A);
    assert.equal(browser.list().find((i) => i.id === PROFILE_A)?.downloads_reason, "deny_failed");
    // Remove destroys the identity; the ghost must not outlive it.
    await browser.remove(PROFILE_A);
    assert.equal(browser.list().find((i) => i.id === PROFILE_A), undefined,
      "deny_failed ghost survived remove");
    // Same for rotate on a second profile.
    faults.denyDownloads = false;
    await browser.open({ id: PROFILE_B, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    faults.denyDownloads = true;
    await browser.close(PROFILE_B);
    assert.equal(browser.list().find((i) => i.id === PROFILE_B)?.downloads_reason, "deny_failed");
    await browser.rotate(PROFILE_B);
    assert.equal(browser.list().find((i) => i.id === PROFILE_B), undefined,
      "deny_failed ghost survived rotate");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave60: duplicate force close/targetClosed coalesce instead of piling up behind a blocked queue", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave60-dedupe-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    // Block the profile queue, then hammer it with duplicate cleanup
    // notices: force enqueue bypasses the cap (wave31: cleanup must
    // not be dropped), so without coalescing each duplicate is
    // retained and reruns deny/persist/precheck when the queue drains.
    let release;
    const gate = new Promise((r) => { release = r; });
    const blocker = browser.enqueue(PROFILE_A, () => gate, { force: true });
    const pending = [];
    for (let i = 0; i < 50; i++) {
      pending.push(browser.close(PROFILE_A));
      pending.push(browser.targetClosed(opened.tab_id));
    }
    assert.equal(browser.queuePending.get(PROFILE_A), 3,
      "duplicate close/targetClosed piled up: queuePending=" + browser.queuePending.get(PROFILE_A));
    // An intervening non-cleanup operation must break close
    // coalescing: a close requested after it has to run after it,
    // not share the earlier close that precedes it.
    pending.push(browser.enqueue(PROFILE_A, async () => {}, { force: true }));
    pending.push(browser.close(PROFILE_A));
    assert.equal(browser.queuePending.get(PROFILE_A), 5,
      "close after intervening op coalesced with the earlier close");
    // A different persistCookies choice is a different close.
    pending.push(browser.close(PROFILE_A, { persistCookies: false }));
    assert.equal(browser.queuePending.get(PROFILE_A), 6,
      "persistCookies:false close coalesced with persistCookies:true close");
    release();
    await blocker;
    await Promise.all(pending);
    assert.equal(browser.profiles.has(PROFILE_A), false, "coalesced close did not close the profile");
    assert.equal(browser.queuePending.has(PROFILE_A), false, "queue slot leaked after drain");
    assert.equal(browser.queueDeduped.size, 0, "dedupe record leaked after drain");
    assert.equal(browser.queueEpochs.has(PROFILE_A), false, "queue epoch leaked after drain");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave63: cap-rejected operation does not break close coalescing", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave63-epoch-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    // Fill the queue to the cap behind a blocked head, then request a
    // force close (bypasses the cap, deduped by epoch). A non-force
    // operation is now rejected profile_busy without ever queueing,
    // so it must not count as an intervening operation: if it bumps
    // the epoch, every repeat of (rejected op + duplicate close)
    // retains another force close behind the blocked queue,
    // unboundedly, defeating wave60 coalescing.
    let release;
    const gate = new Promise((r) => { release = r; });
    const pending = [browser.enqueue(PROFILE_A, () => gate, { force: true })];
    for (let i = 0; i < 15; i++) pending.push(browser.enqueue(PROFILE_A, async () => {}, { force: true }));
    assert.equal(browser.queuePending.get(PROFILE_A), 16);
    pending.push(browser.close(PROFILE_A));
    assert.equal(browser.queuePending.get(PROFILE_A), 17);
    for (let i = 0; i < 5; i++) {
      await assert.rejects(
        browser.enqueue(PROFILE_A, async () => {}),
        (e) => e.code === "profile_busy",
        "over-cap operation was not rejected profile_busy");
      pending.push(browser.close(PROFILE_A));
    }
    assert.equal(browser.queuePending.get(PROFILE_A), 17,
      "cap-rejected op broke close coalescing: queuePending=" + browser.queuePending.get(PROFILE_A));
    release();
    await Promise.all(pending);
    assert.equal(browser.profiles.has(PROFILE_A), false, "coalesced close did not close the profile");
    assert.equal(browser.queuePending.has(PROFILE_A), false, "queue slot leaked after drain");
    assert.equal(browser.queueEpochs.has(PROFILE_A), false, "queue epoch leaked after drain");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave65: deny_failed ghost surfaces in repeat close and shutdown summary", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave65-deny-ghost-"));
  try {
    const { cdp, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    faults.denyDownloads = true;
    await browser.close(PROFILE_A);
    // Repeat close must not report clean success over the ghost record.
    await assert.rejects(browser.close(PROFILE_A),
      (e) => e.code === "downloads_deny_failed",
      "repeat close washed the deny_failed ghost into clean success");
    // Rotate/remove path (persistCookies:false) still resolves.
    await browser.close(PROFILE_A, { persistCookies: false });
    // Pre-existing ghost for an idle profile is not shutdown's failure.
    const idleSummary = await browser.shutdown();
    assert.deepEqual(idleSummary.failures, [],
      "shutdown blamed a pre-existing deny_failed ghost: " + JSON.stringify(idleSummary));
  } finally { rmSync(dir, { recursive: true, force: true }); }

  const dir2 = mkdtempSync(join(tmpdir(), "nc-wave65-deny-shutdown-"));
  try {
    const { cdp, faults } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir2, "c")), { navigateWait: 5 });
    await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    faults.denyDownloads = true;
    const summary = await browser.shutdown();
    assert.ok(summary.failures.some((f) => f.id === PROFILE_A),
      "shutdown summary lost the deny_failed ghost: " + JSON.stringify(summary));
    assert.ok(!summary.closed.includes(PROFILE_A),
      "deny-failed profile counted as cleanly closed: " + JSON.stringify(summary));
  } finally { rmSync(dir2, { recursive: true, force: true }); }
});

test("wave69: remove re-pins a download base recreated during close", async () => {
  // Pin-null: base absent when remove() pins, an in-flight download
  // recreates base/profile-<id>/late.txt during the close window.
  // Before wave69 the delete segment was skipped entirely and remove
  // reported success with the download file left on disk.
  const dir = mkdtempSync(join(tmpdir(), "nc-wave69-repin-"));
  try {
    const base = join(dir, "Downloads");
    const { cdp } = createMockCDP();
    let recreated = false;
    const wrapped = async (method, params, sessionId) => {
      if (method === "Target.disposeBrowserContext" && !recreated) {
        recreated = true;
        mkdirSync(join(base, "profile-" + PROFILE_A), { recursive: true });
        writeFileSync(join(base, "profile-" + PROFILE_A, "late.txt"), "late");
      }
      return cdp(method, params, sessionId);
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5, downloadBase: base });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://a.example/"] }, async (tab) => `sid-${tab.targetId}`);
    rmSync(base, { recursive: true, force: true });
    await browser.remove(PROFILE_A);
    assert.equal(existsSync(join(base, "profile-" + PROFILE_A, "late.txt")), false,
      "recreated download leaf survived remove");
  } finally { rmSync(dir, { recursive: true, force: true }); }

  // Symmetric variant: base pinned, then deleted/renamed away and
  // recreated as a real directory during close. Deleting only the
  // pinned old inode leaves the new base's leaf behind on success.
  const dir2 = mkdtempSync(join(tmpdir(), "nc-wave69-newinode-"));
  try {
    const base = join(dir2, "Downloads");
    const { cdp } = createMockCDP();
    let swapped = false;
    const wrapped = async (method, params, sessionId) => {
      if (method === "Target.disposeBrowserContext" && !swapped) {
        swapped = true;
        const { renameSync } = await import("node:fs");
        renameSync(base, join(dir2, "Downloads-old"));
        mkdirSync(join(base, "profile-" + PROFILE_A), { recursive: true });
        writeFileSync(join(base, "profile-" + PROFILE_A, "new.txt"), "new");
      }
      return cdp(method, params, sessionId);
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir2, "c")), { navigateWait: 5, downloadBase: base });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://a.example/"] }, async (tab) => `sid-${tab.targetId}`);
    writeFileSync(join(base, "profile-" + PROFILE_A, "old.txt"), "old");
    await browser.remove(PROFILE_A);
    assert.equal(existsSync(join(dir2, "Downloads-old", "profile-" + PROFILE_A)), false,
      "pinned old download leaf not deleted");
    assert.equal(existsSync(join(base, "profile-" + PROFILE_A, "new.txt")), false,
      "recreated-base download leaf survived remove");
  } finally { rmSync(dir2, { recursive: true, force: true }); }

  // Pin-null + symlink rebuild: the leaf may sit in the link target,
  // which must not be followed; remove must fail closed instead of
  // reporting success over unverifiable residue.
  const dir3 = mkdtempSync(join(tmpdir(), "nc-wave69-symlink-"));
  try {
    const base = join(dir3, "Downloads"); const victim = join(dir3, "victim");
    mkdirSync(join(victim, "profile-" + PROFILE_A), { recursive: true });
    writeFileSync(join(victim, "profile-" + PROFILE_A, "keep.txt"), "keep");
    const { cdp } = createMockCDP();
    let linked = false;
    const wrapped = async (method, params, sessionId) => {
      if (method === "Target.disposeBrowserContext" && !linked) {
        linked = true;
        symlinkSync(victim, base);
      }
      return cdp(method, params, sessionId);
    };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir3, "c")), { navigateWait: 5, downloadBase: base });
    await browser.open({ id: PROFILE_A, startup_urls: ["https://a.example/"] }, async (tab) => `sid-${tab.targetId}`);
    rmSync(base, { recursive: true, force: true });
    await assert.rejects(browser.remove(PROFILE_A), /下载目录不安全/,
      "symlink-rebuilt base reported clean success");
    assert.equal(existsSync(join(victim, "profile-" + PROFILE_A, "keep.txt")), true,
      "victim file deleted through rebuilt symlink");
  } finally { rmSync(dir3, { recursive: true, force: true }); }
});

test("wave70: distinct targetClosed notices batch into one queue entry per epoch", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave70-targetclosed-batch-"));
  try {
    const { cdp } = createMockCDP();
    const browser = new ProfileBrowser(cdp, new AccountLoginCookies(join(dir, "c")), { navigateWait: 5 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    const entry = browser.profiles.get(PROFILE_A);
    const popups = [];
    for (let i = 0; i < 50; i++) {
      const targetId = "wave70-tab-" + i;
      browser.tab({ targetId, browserContextId: entry.browserContextId, type: "page" });
      popups.push(targetId);
    }
    // Block the profile queue, then deliver destroy notices for 50
    // distinct tabs. Wave60 coalesces only duplicates of the same
    // targetId, so distinct notices each retained a force queue entry
    // (unbounded behind a blocked queue, each rerunning the removal /
    // persist-throttle path on drain). They must batch into one entry.
    let release;
    const gate = new Promise((r) => { release = r; });
    const pending = [browser.enqueue(PROFILE_A, () => gate, { force: true })];
    for (const targetId of popups) pending.push(browser.targetClosed(targetId));
    assert.equal(browser.queuePending.get(PROFILE_A), 2,
      "distinct targetClosed notices piled up: queuePending=" + browser.queuePending.get(PROFILE_A));
    // An intervening non-cleanup operation breaks the batch: a notice
    // after it must run after it, not join the earlier batch.
    pending.push(browser.enqueue(PROFILE_A, async () => {}, { force: true }));
    pending.push(browser.targetClosed(opened.tab_id));
    assert.equal(browser.queuePending.get(PROFILE_A), 4,
      "targetClosed after intervening op joined the earlier batch: queuePending=" +
        browser.queuePending.get(PROFILE_A));
    release();
    await Promise.all(pending);
    assert.equal(browser.profiles.has(PROFILE_A), false,
      "batched last-tab notice did not close the profile");
    assert.equal(browser.queuePending.has(PROFILE_A), false, "queue slot leaked after drain");
    assert.equal(browser.targetClosedBatches?.size ?? 0, 0, "targetClosed batch leaked after drain");
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("wave73: shutdown deadline with applySession in flight is not a clean summary", async () => {
  const dir = mkdtempSync(join(tmpdir(), "nc-wave73-"));
  try {
    const { cdp } = createMockCDP();
    let gate = null;
    const wrapped = async (m, p, s) => { if (gate && m.startsWith("Emulation.")) await gate; return cdp(m, p, s); };
    const browser = new ProfileBrowser(wrapped, new AccountLoginCookies(join(dir, "c")),
      { navigateWait: 5, shutdownTimeoutMs: 100 });
    const opened = await browser.open({ id: PROFILE_A, startup_urls: [] }, async (t) => `sid-${t.targetId}`);
    let release; gate = new Promise((r) => { release = r; });
    const applying = browser.applySession(opened.tab_id, `sid-${opened.tab_id}`);
    // Profile closes and its queue drains, but the region replay is
    // still landing when the shutdown deadline expires: the summary
    // must report that instead of claiming a clean shutdown (wave54
    // drain defeated by the timeout path).
    const summary = await browser.shutdown();
    assert.ok(summary.failures.length > 0,
      "shutdown timed out with applySession in flight but summary was clean: " + JSON.stringify(summary));
    release(); gate = null;
    await applying;
  } finally { rmSync(dir, { recursive: true, force: true }); }
});
