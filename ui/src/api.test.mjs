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
  await assert.rejects(native("clipboardCopySelection", { text: "private selection" }), { message: "无法写入本机剪贴板" });
  delete window.webkit;
  await assert.rejects(writeSensitiveClipboard("fixture", { requireNative: true }), /无法写入本机剪贴板/);
  await assert.rejects(writeSensitiveClipboard("browser only"), /无法写入本机剪贴板/);
  assert.deepEqual(diagnostics, []);
  assert.deepEqual(copies, []);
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

import { registerActiveAccountSession } from "./account-lock.mjs";
import { getClientContext, setClientContext } from "./client-context.mjs";
import { uploadFile } from "./api.js";

for (const kind of ["fetch", "upload"]) {
  for (const change of ["connection", "generation", "during-renewal"]) {
    test(`${kind}: an old unauthorized request never replays after a ${change} change`, async (t) => {
      const saved = getClientContext();
      const oldXHR = globalThis.XMLHttpRequest;
      const next = (id) => setClientContext({ mode: "local", connection_id: id });
      next("first");
      t.after(() => {
        setClientContext(saved);
        if (oldXHR === undefined) delete globalThis.XMLHttpRequest;
        else globalThis.XMLHttpRequest = oldXHR;
      });
      let generation = 1;
      t.after(registerActiveAccountSession(() => ({
        connectionId: getClientContext().connection_id, generation, binding: "same",
      })));
      const started = Promise.withResolvers();
      const renewal = Promise.withResolvers();
      let rejectFirst, sends = 0, renews = 0, exchanges = 0;
      globalThis.XMLHttpRequest = class {
        upload = {};
        open() {}
        setRequestHeader() {}
        getResponseHeader() { return "application/json"; }
        send() {
          this.responseText = "{}";
          this.status = ++sends === 1 ? 401 : 200;
          if (sends === 1) rejectFirst = () => this.onload();
          else this.onload();
        }
      };
      nativeRuntime(t, async path => {
        if (path === "/api/session") { exchanges++; return json({}); }
        if (++sends > 1) return json({});
        return new Promise(resolve => { rejectFirst = () => resolve(json({}, 401)); });
      }, async () => {
        renews++;
        started.resolve();
        if (change === "during-renewal") await renewal.promise;
        return { url: "http://localhost:17777/#fictional" };
      });
      const events = [];
      window.dispatchEvent = event => events.push(event.type);
      const request = kind === "fetch" ? api("/stop", {}) : uploadFile("/file", new Blob(["test"]));
      if (change === "connection") next("second");
      if (change === "generation") generation++;
      rejectFirst();
      if (change === "during-renewal") {
        await started.promise;
        generation++;
        renewal.resolve();
      }
      await assert.rejects(request);
      assert.equal(sends, 1);
      assert.equal(renews, change === "during-renewal" ? 1 : 0);
      assert.equal(exchanges, 0);
      assert.deepEqual(events, []);
    });
  }
}

for (const status of [401, 423]) {
  test(`a ${status} from an unmounted owner cannot signal the next owner on the same account`, async t => {
    const owner = () => ({ connectionId: getClientContext().connection_id, epoch: 1, generation: 1, binding: "same" });
    const finish = Promise.withResolvers();
    const events = [];
    nativeRuntime(t, () => finish.promise, null);
    delete window.webkit;
    window.dispatchEvent = event => events.push(event.type);
    const unregister = registerActiveAccountSession(owner);
    const request = api("/status");
    unregister();
    t.after(registerActiveAccountSession(owner));
    finish.resolve(json({}, status));
    await assert.rejects(request, { status });
    assert.deepEqual(events, []);
  });
}

test("account switch after ticket exchange starts prevents an old write from replaying", async t => {
  const exchange = Promise.withResolvers(), entered = Promise.withResolvers();
  let generation = 1, calls = 0;
  t.after(registerActiveAccountSession(() => ({
    connectionId: getClientContext().connection_id, generation, binding: "same",
  })));
  nativeRuntime(t, async path => {
    if (path === "/api/session") {
      entered.resolve();
      return exchange.promise;
    }
    calls++;
    return json({}, 401);
  }, async () => ({ url: "http://localhost:17777/#fixture" }));
  const events = [];
  window.dispatchEvent = event => events.push(event.type);
  const req = api("/stop", {});
  await entered.promise;
  generation++;
  exchange.resolve(json({}));
  await assert.rejects(req, { status: 401 });
  assert.equal(calls, 1);
  assert.deepEqual(events, []);
});

for (const scenario of ["browser", "desktop", "implicit retry", "absent", "wrong receipt", "wrong owner", "different file",
  "switched", "locked", "aborted", "server rejection", "malformed", "no matching request"]) {
  test(`lost file acknowledgement: ${scenario}`, async (t) => {
    const old = getClientContext();
    const oldXHR = globalThis.XMLHttpRequest;
    const controller = new AbortController();
    const target = scenario === "desktop" ? "desktop" : "browser";
    const owner = { id: crypto.randomUUID(), target, ...(target === "desktop" ? { desktop: "b".repeat(24) } : {}) };
    let generation = 1;
    setClientContext({ mode: "local", connection_id: "first" });
    t.after(registerActiveAccountSession(() => ({ connectionId: "first", binding: "A", generation })));
    t.after(() => {
      setClientContext(old);
      if (oldXHR === undefined) delete globalThis.XMLHttpRequest;
      else globalThis.XMLHttpRequest = oldXHR;
    });
    const sent = [], probes = [], delivered = [], tokens = new Set();
    globalThis.XMLHttpRequest = class {
      upload = {};
      headers = {};
      abort() { this.onabort(); }
      open(method, path) { assert.equal(method, "POST"); this.path = path; }
      setRequestHeader(key, value) { this.headers[key] = value; }
      send(file) {
        sent.push(file.name);
        if (file.name === "B") {
          if (scenario === "server rejection" || scenario === "malformed") {
            this.status = scenario === "malformed" ? 200 : 409;
            this.responseText = "";
            this.getResponseHeader = () => "text/plain";
            this.onload();
            return;
          }
          if (scenario === "aborted") controller.abort();
          if (scenario === "locked") generation++;
          tokens.add(this.headers["X-Haven-Upload-Receipt"]);
          if (scenario === "implicit retry") {
            this.status = 409;
            this.getResponseHeader = key => key === "X-Haven-Upload-Check" ? "receipt" : "text/plain";
            this.onload();
          } else this.onerror();
          return;
        }
        this.status = 200; this.responseText = '{"ok":true}'; this.onload();
      }
    };
    nativeRuntime(t, async (url, options) => {
      assert.equal(url, "/api/input/files/receipt");
      assert.equal(options.method, "POST");
      const probe = JSON.parse(options.body);
      probes.push(probe.name);
      assert.match(probe.receipt, /^[0-9a-f-]{36}$/);
      assert.ok(tokens.has(probe.receipt));
      assert.deepEqual(probe, { ...owner, name: "B", receipt: probe.receipt });
      if (scenario === "absent") return json({}, 409);
      if (scenario === "wrong receipt") probe.receipt = crypto.randomUUID();
      if (scenario === "wrong owner") probe.id = crypto.randomUUID();
      if (scenario === "different file") probe.name = "C";
      if (scenario === "switched") setClientContext({ mode: "local", connection_id: "second" });
      return json({ ok: true, ...probe });
    });
    const run = async () => {
      for (const name of ["A", "B", "C"]) {
        const path = `/input/files/${target}/${owner.id}?name=${name}`;
        const result = await uploadFile(path, { name }, {
          signal: controller.signal,
          owner: scenario === "no matching request" ? undefined : owner,
        });
        assert.equal(result.ok, true);
        delivered.push(name);
      }
    };
    if (["browser", "desktop", "implicit retry"].includes(scenario)) {
      await run();
      assert.deepEqual(delivered, ["A", "B", "C"]);
      assert.deepEqual(sent, delivered);
    } else {
      await assert.rejects(run());
      assert.deepEqual(delivered, ["A"]);
      assert.deepEqual(sent, ["A", "B"]);
    }
    const skipped = ["aborted", "locked", "server rejection", "malformed", "no matching request"];
    assert.deepEqual(probes, skipped.includes(scenario) ? [] : ["B"]);
  });
}
