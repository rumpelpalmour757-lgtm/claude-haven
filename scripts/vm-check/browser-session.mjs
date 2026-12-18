// Launch a disposable browser. Intercept all page requests and return only
// synthetic test content. Never open the user's browser or a real login.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtemp, rm, readFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { AccountLoginCookies } from "../../internal/cage/browser-cookies.mjs";
import { LoginBrowser } from "../../internal/cage/browser-login.mjs";

async function temporaryBrowser(t, dir) {
  const child = spawn("google-chrome", [
    "--headless=new", "--user-data-dir=" + dir, "--no-first-run",
    "--disable-background-networking", "--disable-sync", "--no-proxy-server",
    "--host-resolver-rules=MAP * ~NOTFOUND", "--remote-debugging-pipe", "about:blank",
  ], { stdio: ["ignore", "ignore", "ignore", "pipe", "pipe"] });
  const exit = once(child, "exit");
  const pending = new Map();
  let sequence = 0, buffer = "";
  const send = (method, params = {}, sessionId) => new Promise((resolve, reject) => {
    const id = ++sequence;
    const timer = setTimeout(() => {
      pending.delete(id);
      reject(new Error("Timed out: " + method));
    }, 10000);
    pending.set(id, msg => {
      clearTimeout(timer);
      if (msg.error) reject(new Error(method + " failed: " + msg.error.code));
      else resolve(msg.result);
    });
    child.stdio[3].write(JSON.stringify({ id, method, params, sessionId }) + "\0");
  });
  const requests = new Map();
  child.stdio[4].setEncoding("utf8");
  child.stdio[4].on("data", chunk => {
    buffer += chunk;
    let end;
    while ((end = buffer.indexOf("\0")) !== -1) {
      const msg = JSON.parse(buffer.slice(0, end));
      buffer = buffer.slice(end + 1);
      if (msg.method === "Fetch.requestPaused") {
        const { requestId, resourceType } = msg.params;
        if (resourceType === "Document" && requests.has(msg.sessionId)) {
          requests.get(msg.sessionId)(requestId);
          requests.delete(msg.sessionId);
        } else {
          void send("Fetch.failRequest", { requestId, errorReason: "BlockedByClient" }, msg.sessionId).catch(() => {});
        }
      }
      if (pending.has(msg.id)) {
        pending.get(msg.id)(msg);
        pending.delete(msg.id);
      }
    }
  });
  t.after(async () => {
    if (child.exitCode === null && child.signalCode === null) {
      await send("Browser.close").catch(() => {});
      const timer = setTimeout(() => child.kill(), 2500);
      try { await exit; } finally { clearTimeout(timer); }
    }
    await rm(dir, { recursive: true, force: true, maxRetries: 4 });
  });
  await send("Browser.getVersion");
  return { send, requests };
}

test("a real delayed browser response persists only in the synthetic owner's next context", { timeout: 35000 }, async t => {
  const root = await mkdtemp(join(tmpdir(), "haven-synthetic-"));
  const { send, requests } = await temporaryBrowser(t, root);
  const store = new AccountLoginCookies(join(root, "test-storage"));
  const owner = "a".repeat(24), other = "b".repeat(24);
  const marker = "haven-local-fixture";
  const address = "https://claude.ai/login";
  for (const [account, expected] of [[owner, false], [other, false], [owner, true]]) {
    const browser = new LoginBrowser(send, store, { navigateWait: 20 });
    let session, receive;
    const paused = new Promise(resolve => { receive = resolve; });
    const opening = browser.open(account, address, async tab => {
      const { cookies } = await send("Storage.getCookies", { browserContextId: tab.browserContextId });
      assert.equal(cookies.some(c => c.name === marker && c.value === "fixture"), expected);
      session = (await send("Target.attachToTarget", { targetId: tab.targetId, flatten: true })).sessionId;
      requests.set(session, receive);
      await send("Fetch.enable", { patterns: [{ urlPattern: "*" }] }, session);
      return session;
    }, { private: false, account });
    const [, requestId] = await Promise.all([opening, paused]);
    // No response yet. The early UI handoff must not cause a stale snapshot.
    const finishing = browser.finish(account);
    const headers = [{ name: "Content-Type", value: "text/html" }];
    if (account === owner) headers.push({ name: "Set-Cookie", value: marker + "=fixture; Secure; HttpOnly; Path=/" });
    await Promise.all([finishing, send("Fetch.fulfillRequest", {
      requestId, responseCode: 200, responseHeaders: headers,
      body: Buffer.from("<!doctype html><title>Local test</title>").toString("base64"),
    }, session)]);
    assert.equal((await store.load(account)).some(c => c.name === marker), account === owner);
    assert.equal((await readFile(join(root, "test-storage", account))).includes(Buffer.from(marker)), false);
    assert.equal(browser.logins.size, 0);
  }
});
