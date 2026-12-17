// R3 第三批｜#18(P) 与 #22(G, 253eb23) 下载/复用窗口组合的验收测试。
// 放到候选整合副本的 internal/cage/ 目录，执行：
//   node --test r3-download-acceptance.test.mjs
// 仅测试代码；虚构档案 A/B、临时目录与文件；不接触真实下载、真实账户或网络。
// 验收契约：
//  1) A 取消/关闭与 B 下载完成交错时，两份同名不同内容文件的归属与校验值正确；
//  2) 一方的清理不得删除另一方的文件，也不得留下自己的暂存文件；
//  3) 下载设置失败不得被显示为成功（必须报错或给出明确未隔离标记）；
//  4) 复用窗口时必须选中该档案最后打开的标签页，不新增标签页。

import test from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mkdtempSync, readdirSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, dirname } from "node:path";
import { AccountLoginCookies } from "./browser-cookies.mjs";
import { ProfileBrowser } from "./browser-profiles.mjs";

const A = "a1b2c3d4e5f6a1b2c3d4e5f6";
const B = "11223344556677889900aabb";

function result(name, data) {
  console.log("R3DOWNLOAD " + JSON.stringify({ test: name, ...data }));
}

function sha(path) {
  return createHash("sha256").update(readFileSync(path)).digest("hex");
}

function mockCDP(faults = {}) {
  let seq = 0;
  const calls = [];
  const live = new Map();
  const cdp = async (method, params = {}) => {
    calls.push({ method, params });
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx-" + ++seq };
    if (method === "Target.createTarget") {
      const targetId = "target-" + ++seq;
      live.set(targetId, params.browserContextId);
      return { targetId };
    }
    if (method === "Target.getTargets") {
      return {
        targetInfos: [...live].map(([targetId, browserContextId]) => ({ targetId, browserContextId, type: "page" })),
      };
    }
    if (method === "Target.disposeBrowserContext") {
      for (const [t, c] of live) if (c === params.browserContextId) live.delete(t);
      return {};
    }
    if (method === "Browser.setDownloadBehavior") {
      if (faults.allowDownload && params.behavior !== "deny") throw new Error("allowAndName failed (simulated)");
      if (faults.denyDownload && params.behavior === "deny") throw new Error("deny failed (simulated)");
      return {};
    }
    return {};
  };
  return { cdp, calls, live };
}

function newBrowser(dir, cdp, faults = {}) {
  return new ProfileBrowser(
    cdp,
    new AccountLoginCookies(join(dir, "cookies-" + Math.random().toString(16).slice(2))),
    { downloadBase: join(dir, "downloads"), navigateWait: 5, ...faults },
  );
}

// 找到每个档案在 CDP 中被设置的下载目录（G 用共享根目录，P 用 profile-<id> 子目录）。
function stagedPaths(calls) {
  const out = [];
  for (const call of calls) {
    if (call.method === "Browser.setDownloadBehavior" && call.params.behavior === "allowAndName") {
      out.push(call.params.downloadPath);
    }
  }
  return out;
}

async function scenario(t, firstCancel) {
  const dir = mkdtempSync(join(tmpdir(), "r3-download-a-"));
  try {
    const { cdp, calls } = mockCDP();
    const browser = newBrowser(dir, cdp);
    const activate = async () => "sid";
    const openA = await browser.open({ id: A, startup_urls: ["https://example.test/a"] }, activate);
    const openB = await browser.open({ id: B, startup_urls: ["https://example.test/b"] }, activate);

    const paths = stagedPaths(calls);
    assert.equal(paths.length, 2, "both profiles must configure a download directory");
    // 同名不同内容：若实现给每个档案独立目录，同名文件分别落在两处；
    // 若实现用共享根目录，按 allowAndName 的 GUID 命名分别建两份。
    const unique = paths[0] === paths[1];
    const name = unique ? "same-name.bin" : "same-name.bin";
    const fileA = join(paths[0], unique ? "guid-A" : name);
    const fileB = join(paths[1], unique ? "guid-B" : name);
    for (const p of [fileA, fileB]) {
      const { mkdirSync } = await import("node:fs");
      mkdirSync(dirname(p), { recursive: true });
    }
    writeFileSync(fileA, "A-内容-0001");
    writeFileSync(fileB, "B-内容-0002");
    const hashA = sha(fileA);
    const hashB = sha(fileB);
    assert.notEqual(hashA, hashB, "fixture files must differ");

    // 跨模块交接：一方取消/清理，另一方同时完成并关闭。
    const cancelled = firstCancel ? A : B;
    const completed = firstCancel ? B : A;
    const fileCancelled = firstCancel ? fileA : fileB;
    const fileCompleted = firstCancel ? fileB : fileA;
    await Promise.all([
      browser.remove(cancelled),
      browser.close(completed, { persistCookies: true }).catch(() => {}),
    ]);

    // 对方文件及校验值必须保持不变。
    assert.equal(statSync(fileCompleted, { throwIfNoEntry: false }) !== undefined, true, "completed file vanished");
    assert.equal(sha(fileCompleted), firstCancel ? hashB : hashA, "completed file checksum changed");
    // 取消方的暂存文件必须被清理，不能残留在共享下载根目录。
    const leftovers = [];
    for (const root of new Set(paths)) {
      let entries = [];
      try {
        entries = readdirSync(root);
      } catch (error) {
        if (error?.code === "ENOENT") continue; // 实现已清掉整个暂存目录：合格
        throw error;
      }
      for (const entry of entries) {
        const p = join(root, entry);
        if (!statSync(p).isFile()) continue;
        const h = sha(p);
        if (h === (firstCancel ? hashA : hashB)) leftovers.push(p);
      }
    }
    result(t.name, { order: firstCancel ? "A-cancels-B-completes" : "B-cancels-A-completes", leftovers });
    assert.equal(leftovers.length, 0, "cancelled profile's staged file was left behind");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

test("A cancels while B completes: ownership and checksums survive, swapped", async (t) => {
  await t.test("A-cancels-B-completes", () => scenario(t, true));
  await t.test("B-cancels-A-completes", () => scenario(t, false));
});

test("download setup failure is never reported as success", async () => {
  const dir = mkdtempSync(join(tmpdir(), "r3-download-b-"));
  try {
    const { cdp } = mockCDP({ allowDownload: true });
    const browser = newBrowser(dir, cdp);
    let opened;
    try {
      opened = await browser.open({ id: A, startup_urls: ["https://example.test/a"] }, async () => "sid");
    } catch (error) {
      result("download-failure", { reported: "rejected" });
      return; // 明确报错是合格行为
    }
    const isolated = opened.downloads_isolated;
    const denied = opened.downloads_denied;
    result("download-failure", { reported: "resolved", isolated, denied });
    assert.equal(
      isolated === false || denied === true,
      true,
      "download setup failed but open() reported success without an explicit unisolated/denied marker",
    );
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("reusing a profile window selects its last tab and creates no new one", async () => {
  const dir = mkdtempSync(join(tmpdir(), "r3-download-c-"));
  try {
    const { cdp, live } = mockCDP();
    const browser = newBrowser(dir, cdp);
    const first = await browser.open({ id: A, startup_urls: ["https://example.test/a"] }, async () => "sid");
    const second = await browser.open({ id: A, startup_urls: ["https://example.test/a2"] }, async () => "sid");
    result("reuse", { first: first.tab_id, second: second.tab_id, reused: second.reused, live: live.size });
    assert.equal(second.reused, true, "second open did not reuse the window");
    assert.equal(second.tab_id, first.tab_id, "reuse selected a different tab");
    assert.equal(live.size, 1, "reuse created an extra tab");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
