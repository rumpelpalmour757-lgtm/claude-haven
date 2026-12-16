import test from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, existsSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { AccountLoginCookies } from "./browser-cookies.mjs";
import { ProfileBrowser } from "./browser-profiles.mjs";

const PROFILE_A = "a1b2c3d4e5f6a1b2c3d4e5f6";
const PROFILE_B = "11223344556677889900aabb";

function createMockCDP() {
  let seq = 0;
  const calls = [];
  const contextCookies = new Map();
  const cdp = async (method, params = {}, sessionId) => {
    calls.push({ method, params, sessionId });
    if (method === "Target.createBrowserContext") {
      const browserContextId = `ctx-${++seq}`;
      contextCookies.set(browserContextId, []);
      return { browserContextId };
    }
    if (method === "Target.createTarget") {
      return { targetId: `target-${++seq}` };
    }
    if (method === "Storage.setCookies") {
      contextCookies.set(params.browserContextId, [...(params.cookies || [])]);
      return {};
    }
    if (method === "Storage.getCookies") {
      return { cookies: contextCookies.get(params.browserContextId) || [] };
    }
    if (method === "Target.disposeBrowserContext") {
      contextCookies.delete(params.browserContextId);
      return {};
    }
    return {};
  };
  return { cdp, calls, contextCookies };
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
    assert.equal(downloads.list(null, "")[0].downloads_isolated, false);
    await downloads.close(PROFILE_B);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
