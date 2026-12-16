import test from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, existsSync } from "node:fs";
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

    // Download path uses shared downloadBase so DownloadManager/save-download can publish files
    assert.equal(
      calls.some((c) => c.method === "Browser.setDownloadBehavior" && c.params.downloadPath === downloadBase),
      true,
    );

    // Focusing / re-opening an already-running profile reuses its active tab without crashing on Set.length
    let focusedTab = null;
    const refocused = await browser.open(
      {
        id: PROFILE_A,
        number: 1,
        name: "US Store 01",
        timezone: "America/New_York",
        browser_language: "en-US",
        startup_urls: ["https://example.com/shop"],
      },
      async (tab) => {
        focusedTab = tab;
        return `sid-${tab.targetId}`;
      },
    );
    assert.equal(refocused.reused, true);
    assert.equal(refocused.tab_id, opened.tab_id);
    assert.equal(focusedTab?.targetId, opened.tab_id);
    assert.equal(focusedTab?.reuse, true);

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
