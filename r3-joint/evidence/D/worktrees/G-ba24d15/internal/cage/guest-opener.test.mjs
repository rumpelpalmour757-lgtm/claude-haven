import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { Readable } from "node:stream";
import test from "node:test";
import vm from "node:vm";

test("the local opener accepts desktop links and denies control commands", async () => {
  // Exercise the actual request handler in isolation, without starting Chromium,
  // listening on a network interface, or reading the guest's control token.
  const source = readFileSync(new URL("./browser-agent.mjs", import.meta.url), "utf8");
  const start = source.indexOf("const openServer = http.createServer(");
  const end = source.indexOf("if (existsSync(openSocketDir))", start);
  assert.ok(start >= 0 && end > start);
  let handle;
  const opened = [];
  const state = {
    Buffer, URL, ready: true, shuttingDown: false,
    http: { createServer(fn) { handle = fn; return {}; } },
    isClaudeSignIn: () => false,
    mutate: fn => fn(),
    newTab: url => { opened.push(url); return { ok: true }; },
  };
  vm.runInNewContext(source.slice(start, end), state);
  const url = "https://example.invalid/测试";
  async function request(path, body = { url }, options = {}) {
    const bytes = Buffer.from(JSON.stringify(body));
    const req = Object.assign(Readable.from([bytes.subarray(0, -3), bytes.subarray(-3)]),
      { url: path, method: "POST", headers: {}, ...options });
    let status = 200;
    let response;
    await handle(req, { setHeader() {}, writeHead(code) { status = code; }, end(data) { response = data; } });
    assert.ok(response);
    return status;
  }
  assert.equal(await request("/new"), 200);
  assert.equal(await request("/new", { url: "about:blank" }), 200);
  assert.equal(await request("/admin"), 403);
  assert.equal(await request("/new", { url }, { method: "GET" }), 403);
  assert.equal(await request("/new", { url }, { headers: {origin: "https://example.invalid"} }), 403);
  assert.equal(await request("/new", { url: "file:///tmp/example" }), 400);
  assert.equal(await request("/new", { url, account: "unknown" }), 400);
  assert.equal(await request("/new", { url, incognito: true }), 400);
  state.ready = false;
  assert.equal(await request("/new"), 503);
  assert.deepEqual(opened, [url, "about:blank"]);
});
