import test from "node:test";
import assert from "node:assert/strict";
import { normalizeURL } from "./api.js";
test("address input retains loopback inside guest and rejects active schemes", () => {
  assert.equal(normalizeURL("localhost:3000"), "http://localhost:3000/");
  assert.equal(
    normalizeURL("127.0.0.1:18881/test"),
    "http://127.0.0.1:18881/test",
  );
  assert.equal(normalizeURL("example.com"), "https://example.com/");
  assert.equal(
    normalizeURL("hello cage"),
    "https://www.google.com/search?q=hello%20cage",
  );
  assert.throws(() => normalizeURL("javascript:alert(1)"));
  assert.throws(() => normalizeURL("file:///etc/passwd"));
});

import { api, native, nativeAvailable, readClipboard, writeClipboard, writeSensitiveClipboard } from "./api.js";
function nativeRuntime(t, fetcher, bridge) {
  const saved = {
    fetch: globalThis.fetch,
    window: globalThis.window,
    location: globalThis.location,
  };
  globalThis.fetch = fetcher;
  globalThis.window = {
    webkit: { messageHandlers: { cage: { postMessage: bridge } } },
  };
  globalThis.location = new URL("http://localhost:17777/");
  t.after(() => {
    for (const [key, value] of Object.entries(saved)) {
      if (value === undefined) delete globalThis[key];
      else globalThis[key] = value;
    }
  });
}
const json = (data, status = 200) =>
  new Response(JSON.stringify(data), { status });
test("explicit clipboard reads and sensitive native copies keep normal writes unchanged", async t => {
  const calls = [];
  nativeRuntime(t, () => { throw Error("unexpected request"); }, async request => {
    calls.push(request);
    return request.action === "clipboardRead" ? "fixture" : true;
  });
  assert.equal(await readClipboard(), "fixture");
  await writeClipboard("ordinary");
  await writeSensitiveClipboard("sample");
  assert.deepEqual(calls.map(({ connection_id, ...request }) => request), [
    { action: "clipboardRead", explicit: true },
    { action: "clipboardWrite", text: "ordinary" },
    { action: "clipboardWrite", text: "sample", sensitive: true },
  ]);
});
test("sensitive copies never retry via the browser after native refusal or failure", async t => {
  const saved = Object.getOwnPropertyDescriptor(globalThis, "navigator");
  const copies = [];
  Object.defineProperty(globalThis, "navigator", { configurable: true,
    value: { clipboard: { writeText: async text => copies.push(text) } } });
  t.after(() => {
    if (saved) Object.defineProperty(globalThis, "navigator", saved);
    else delete globalThis.navigator;
  });
  const diagnostics = [];
  nativeRuntime(t, async path => { diagnostics.push(path); return json({}); }, null);
  const bridge = window.webkit.messageHandlers.cage;
  for (const result of [false, null, undefined, { accepted: false }]) {
    bridge.postMessage = async () => result;
    await assert.rejects(writeSensitiveClipboard("fixture"), /无法写入本机剪贴板/);
  }
  bridge.postMessage = async request => { throw new Error(request.text); };
  await assert.rejects(writeSensitiveClipboard("fixture"), { message: "无法写入本机剪贴板" });
  delete window.webkit;
  await assert.rejects(writeSensitiveClipboard("fixture", { requireNative: true }), /无法写入本机剪贴板/);
  assert.deepEqual(diagnostics, []);
  assert.deepEqual(copies, []);
  await writeSensitiveClipboard("browser only");
  assert.deepEqual(copies, ["browser only"]);
});
test("aborted session opens preserve their cancellation reason and do not replay", async t => {
  const controller = new AbortController();
  const reason = new Error("打开会话超时");
  let calls = 0;
  nativeRuntime(t, async (_path, options) => {
    calls++;
    assert.equal(options.signal, controller.signal);
    return new Promise((_, reject) => options.signal.addEventListener("abort", () => reject(options.signal.reason), {once:true}));
  }, () => { throw new Error("unexpected renewal"); });
  const pending = api("/cli/sessions/test/open", {}, undefined, {}, {signal:controller.signal});
  controller.abort(reason);
  await assert.rejects(pending, error => error === reason);
  assert.equal(calls,1);
});
test("cancelling while reading a session catalog preserves the reason and sends no diagnostic", async t => {
  const controller = new AbortController();
  const paths = [];
  let reading;
  const started = new Promise(resolve => { reading = resolve; });
  nativeRuntime(t, async (path, { signal }) => {
    paths.push(path);
    if (path !== "/api/cli/sessions") return json({});
    return { ok: true, status: 200, json: () => new Promise((_, reject) => {
      signal.addEventListener("abort", () => reject(signal.reason), { once: true });
      reading();
    }) };
  }, () => { throw new Error("unexpected renewal"); });
  const pending = api("/cli/sessions", undefined, undefined, {}, { signal: controller.signal });
  await started;
  controller.abort();
  await assert.rejects(pending, error => error === controller.signal.reason);
  assert.deepEqual(paths, ["/api/cli/sessions"]);
});
test("Linux native calls survive WebKit's transient messageHandlers objects", async (t) => {
  const calls = [];
  nativeRuntime(t, () => { throw Error("unexpected request"); }, () => {});
  Object.defineProperty(window, "webkit", {
    get: () => ({ messageHandlers: {} }),
  });
  window.cageNativeBridge = {
    postMessage: async (request) => { calls.push(request); return "clipboard text"; },
  };
  assert.equal(nativeAvailable(), true);
  assert.equal(await native("clipboardRead"), "clipboard text");
  assert.equal(calls.length, 1);
  assert.equal(calls[0].action, "clipboardRead");
});
test("expired concurrent requests renew once and accept the rejected stop exactly once", async (t) => {
  let authorized = false,
    renewals = 0,
    stops = 0,
    exchanges = 0,
    release;
  const entry = new Promise((resolve) => {
    release = resolve;
  });
  nativeRuntime(
    t,
    async (path, options) => {
      if (path === "/api/session") {
        assert.equal(JSON.parse(options.body).token, "one-use-test-ticket");
        authorized = true;
        exchanges++;
        return json({});
      }
      if (!authorized) return new Response("expired", { status: 401 });
      if (path === "/api/stop") {
        stops++;
        return json({ id: "requested-stop" });
      }
      return json({ vm_running: true });
    },
    async ({ action }) => {
      assert.equal(action, "refreshSession");
      renewals++;
      return entry;
    },
  );
  const requests = Promise.all([api("/stop", {}), api("/status")]);
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(renewals, 1);
  release({ url: "http://localhost:17777/#one-use-test-ticket" });
  const [stop] = await requests;
  assert.equal(stop.id, "requested-stop");
  assert.equal(stops, 1);
  assert.equal(exchanges, 1);
});
test("non-authentication failures never replay a mutation", async (t) => {
  let calls = 0;
  nativeRuntime(
    t,
    async () => {
      calls++;
      return new Response("operation failed", { status: 500 });
    },
    () => {
      throw Error("unexpected renewal");
    },
  );
  await assert.rejects(api("/stop", {}), { status: 500 });
  assert.equal(calls, 1);
});
test("a rejected renewed session has a bounded retry", async (t) => {
  let attempts = 0,
    renewals = 0;
  nativeRuntime(
    t,
    async (path) => {
      if (path === "/api/session") return json({});
      attempts++;
      return new Response("expired", { status: 401 });
    },
    async () => {
      renewals++;
      return { url: "http://localhost:17777/#test-ticket" };
    },
  );
  await assert.rejects(api("/stop", {}), { status: 401 });
  assert.equal(attempts, 2);
  assert.equal(renewals, 1);
});
test("a new control address reconnects without sending a ticket to the old origin", async (t) => {
  const actions = [];
  nativeRuntime(
    t,
    async (path) => {
      assert.equal(path, "/api/stop");
      return new Response("expired", { status: 401 });
    },
    async ({ action }) => {
      actions.push(action);
      return { url: "http://localhost:17778/#test-ticket" };
    },
  );
  await assert.rejects(api("/stop", {}), /地址已更新/);
  assert.deepEqual(actions, ["refreshSession", "reconnect"]);
});
