import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { Readable } from "node:stream";
import test from "node:test";
import vm from "node:vm";
import { openerRequestRoute } from "./browser-login.mjs";

test("the local opener accepts desktop links and denies control commands", async () => {
  // Exercise the actual request handler in isolation, without starting Chromium,
  // listening on a network interface, or reading the guest's control token.
  const source = readFileSync(new URL("./browser-agent.mjs", import.meta.url), "utf8");
  const start = source.indexOf("const openServer = http.createServer(");
  const end = source.indexOf("if (existsSync(openSocketDir))", start);
  assert.ok(start >= 0 && end > start);
  let handle;
  const opened = [];
  const logins = [];
  const routed = "a".repeat(24);
  const state = {
    Buffer, URL, ready: true, shuttingDown: false, openingTargets: 0,
    http: { createServer(fn) { handle = fn; return {}; } },
    isClaudeSignIn: address => address.startsWith("https://claude.ai/login"),
    openerRequestRoute,
    existsSync: path => path === `/run/netns/net-${routed}`,
    randomUUID: () => "e".repeat(24),
    loginBrowser: { open: async (login, address, activate, options) => { logins.push({ address, route: options.route, account: options.account }); return { ok: true }; } },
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
  // The caller's route and account must agree, and link-local hosts never open.
  assert.equal(await request("/new", { url, route: routed, account: "c".repeat(24) }), 400);
  assert.equal(await request("/new", { url: "http://169.254.169.254/latest/meta-data/" }), 400);
  assert.equal(await request("/new", { url: "http://[::ffff:a9fe:a9fe]/" }), 400);
  // On an account exit only public https links open.
  assert.equal(await request("/new", { url: "http://example.invalid/", route: routed }), 400);
  assert.equal(await request("/new", { url: "https://10.0.0.1/", route: routed }), 400);
  // A routed account's sign-in cookies are opened on its own exit even when
  // the caller left the route out.
  assert.equal(await request("/new", { url: "https://claude.ai/login", account: routed }), 200);
  assert.deepEqual(logins, [{ address: "https://claude.ai/login", route: routed, account: routed }]);
  // The window has to belong to the account named. A work link that lost its
  // route on the way, or a route whose exit is gone, opens nowhere: not in
  // the shared browser and not on another exit.
  logins.length = 0;
  const work = "https://example.invalid/work?q=fictional";
  assert.equal(await request("/new", { url: work, account: routed }), 400);
  assert.equal(await request("/new", { url: work, route: "d".repeat(24) }), 400);
  assert.equal(await request("/login-open", { url: work, route: "d".repeat(24), login: "e".repeat(24) }), 400);
  assert.deepEqual(logins, []);
  // The work desktop's own handoff opens once, on its exit, and its sign-in
  // stays there with or without the route.
  assert.equal(await request("/new", { url: work, route: routed, account: routed }), 200);
  assert.equal(await request("/login-open", { url: "https://claude.ai/oauth/authorize", account: routed, login: "e".repeat(24) }), 200);
  // A sign-in from the ordinary desktop uses the shared sign-in window.
  assert.equal(await request("/login-open", { url: "https://claude.ai/oauth/authorize", login: "e".repeat(24) }), 200);
  assert.deepEqual(logins, [
    { address: work, route: routed, account: routed },
    { address: "https://claude.ai/oauth/authorize", route: routed, account: routed },
    { address: "https://claude.ai/oauth/authorize", route: undefined, account: undefined },
  ]);
  state.ready = false;
  assert.equal(await request("/new"), 503);
  assert.deepEqual(opened, [url, "about:blank"]);
});
