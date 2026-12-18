import test from "node:test";
import assert from "node:assert/strict";
import { PrivateBrowser } from "./browser-private.mjs";
test("wave21: private prune disposes context when only service worker remains", async () => {
  let disposed = 0; let targets = [{ targetId: "sw1", browserContextId: "ctx1", type: "service_worker" }];
  const cdp = async (method) => {
    if (method === "Target.getTargets") return { targetInfos: targets };
    if (method === "Target.disposeBrowserContext") { disposed++; return {}; }
    return {};
  };
  const b = new PrivateBrowser(cdp, "/tmp");
  b.context = "ctx1";
  await b.prune();
  assert.equal(disposed, 1);
  assert.equal(b.context, "");
});
test("wave21: prune requested during in-flight prune reruns", async () => {
  let disposed = 0; let calls = 0; let release;
  const gate = new Promise(r => release = r);
  const cdp = async (method) => {
    if (method === "Target.getTargets") { calls++; if (calls === 1) { await gate; return { targetInfos: [{ targetId: "p1", browserContextId: "ctx1", type: "page" }] }; } return { targetInfos: [] }; }
    if (method === "Target.disposeBrowserContext") { disposed++; return {}; }
    return {};
  };
  const b = new PrivateBrowser(cdp, "/tmp");
  b.context = "ctx1"; b.targetIds.add("p1");
  const first = b.prune();
  await new Promise(r => setTimeout(r, 10));
  const second = b.prune(); // tab closed during first snapshot
  release();
  await Promise.all([first, second]);
  assert.equal(disposed, 1, "second prune was coalesced away");
});
test("wave24: concurrent prune during dispose failure burns one retry", async () => {
  let disposed = 0; let release;
  const gate = new Promise(r => release = r);
  const cdp = async (method) => {
    if (method === "Target.getTargets") { await gate; return { targetInfos: [] }; }
    if (method === "Target.disposeBrowserContext") { disposed++; throw new Error("dispose failed"); }
    return {};
  };
  const b = new PrivateBrowser(cdp, "/tmp");
  b.context = "ctx1";
  const first = b.prune();
  await new Promise(r => setTimeout(r, 10));
  const second = b.prune();
  release();
  await Promise.all([first, second]);
  assert.equal(disposed, 1, `dispose retry budget burned, disposed=${disposed}`);
  assert.equal(b.context, "ctx1");
});
