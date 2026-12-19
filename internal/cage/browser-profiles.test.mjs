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

test("failed profile save retains the context and last saved count until a confirmed retry", async () => {
  const { cdp, calls, contextCookies } = createMockCDP();
  let fail = true;
  const saved = [];
  const browser = new ProfileBrowser(cdp, {
    load: async () => [],
    save: async (id, items) => {
      if (fail) throw new Error("ENOSPC /private/synthetic");
      saved.push({ id, items });
    },
  });
  const { tab_id } = await browser.open({ id: PROFILE_A }, async () => "session");
  const entry = browser.profiles.get(PROFILE_A);
  contextCookies.set(entry.browserContextId, [{ domain: ".example.invalid", name: "test", value: "synthetic" }]);
  await assert.rejects(browser.close(PROFILE_A), { message: "保存失败" });
  assert.equal(calls.some(({ method }) => method === "Target.disposeBrowserContext"), false);
  assert.equal(browser.list()[0].cookie_count, 0);
  assert.equal(browser.list()[0].close_issue, "save_failed");
  assert.equal(browser.targets.get(tab_id), entry);
  // Closing the last tab manually must not make a failed save invisible.
  await assert.rejects(browser.targetClosed(tab_id), { message: "保存失败" });
  assert.equal(browser.list()[0].tab_count, 0);
  assert.equal(browser.list()[0].running, false);
  assert.equal(browser.list()[0].close_issue, "save_failed");
  fail = false;
  assert.deepEqual(await browser.close(PROFILE_A), { ok: true, id: PROFILE_A, closed: true, cookie_saved: true });
  assert.equal(saved.length, 1);
  assert.equal(saved[0].items.length, 1);
  assert.equal(browser.list().length, 0);
  assert.equal(await browser.close(PROFILE_A), undefined);
});

test("failed context disposal never closes another target or loses retry state", async () => {
  const { cdp, calls, contextCookies } = createMockCDP();
  let fail = true;
  const saved = [];
  const browser = new ProfileBrowser(async (method, ...args) => {
    if (fail && method === "Target.disposeBrowserContext") throw new Error("timeout /private/synthetic");
    return cdp(method, ...args);
  }, { load: async () => [], save: async (id) => saved.push(id) });
  const a = await browser.open({ id: PROFILE_A }, async () => "session-a");
  const b = await browser.open({ id: PROFILE_B }, async () => "session-b");
  await assert.rejects(browser.close(PROFILE_A), { message: "关闭环境失败" });
  assert.deepEqual(saved, [PROFILE_A]);
  assert.equal(browser.list()[0].close_issue, "close_failed");
  assert.equal(browser.targets.get(a.tab_id).id, PROFILE_A);
  assert.equal(browser.targets.get(b.tab_id).id, PROFILE_B);
  assert.equal(contextCookies.size, 2);
  assert.equal(calls.some(({ method }) => method === "Target.closeTarget"), false);
  fail = false;
  assert.equal((await browser.close(PROFILE_A)).closed, true);
  assert.equal(browser.list().length, 1);
  assert.equal(browser.list()[0].id, PROFILE_B);
  assert.equal(contextCookies.size, 1);
});

test("incomplete cookie responses cannot overwrite the stored jar", async () => {
  const { cdp } = createMockCDP();
  let writes = 0;
  const browser = new ProfileBrowser(async (method, ...args) => {
    if (method === "Storage.getCookies") return {};
    return cdp(method, ...args);
  }, { load: async () => [], save: async () => { writes++; } });
  await browser.open({ id: PROFILE_A }, async () => "session");
  await assert.rejects(browser.close(PROFILE_A), { message: "保存失败" });
  assert.equal(writes, 0);
  assert.equal(browser.list()[0].close_issue, "save_failed");
});

test("a delayed close cannot race a new session or a destructive reset", async () => {
  const { cdp } = createMockCDP();
  let rejectSave;
  const save = new Promise((_, reject) => { rejectSave = reject; });
  const browser = new ProfileBrowser(cdp, { load: async () => [], save: () => save });
  await browser.open({ id: PROFILE_A }, async () => "session");
  const pending = browser.close(PROFILE_A);
  await assert.rejects(browser.open({ id: PROFILE_A }, async () => "other"), /关闭环境失败/);
  await assert.rejects(browser.rotate(PROFILE_A), /关闭环境失败/);
  await assert.rejects(browser.close(PROFILE_A), /关闭环境失败/);
  rejectSave(new Error("delayed failure"));
  await assert.rejects(pending, { message: "保存失败" });
  assert.equal(browser.list()[0].close_issue, "save_failed");
});
