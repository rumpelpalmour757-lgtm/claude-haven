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
  state.ready = false;
  assert.equal(await request("/new"), 503);
  assert.deepEqual(opened, [url, "about:blank"]);
});

test("links opened inside a routed account's network namespace use its own opener, never the shared browser", async () => {
  // Run the real guest opener with its fixed paths moved into a temporary
  // directory. The shared browser socket records any request it receives.
  const { mkdtempSync, writeFileSync, readFileSync: read, chmodSync, mkdirSync, existsSync, rmSync, linkSync } = await import("node:fs");
  const { tmpdir } = await import("node:os");
  const { join } = await import("node:path");
  const { spawn, spawnSync } = await import("node:child_process");
  const http = await import("node:http");
  const root = mkdtempSync(join(tmpdir(), "routed-open-"));
  const socket = join(root, "open.sock");
  const shared = [];
  const server = http.createServer((req, res) => {
    let body = "";
    req.on("data", chunk => { body += chunk; });
    req.on("end", () => { shared.push({ path: req.url, ...JSON.parse(body) }); res.end("{}"); });
  });
  await new Promise(resolve => server.listen(socket, resolve));
  try {
    const id = "b".repeat(24);
    const routes = join(root, "routes");
    const netns = join(root, "netns");
    mkdirSync(join(routes, id), { recursive: true });
    mkdirSync(netns);
    const routed = join(root, "routed");
    const opener = join(routes, id, "open");
    writeFileSync(opener, `#!/bin/sh\n{ printf '%s\\n' "$@"; printf 'url=%s\\n' "$(cat)"; } >> '${routed}'\n`);
    chmodSync(opener, 0o755);
    // Stand-in for this process's network namespace: a file whose identity
    // the script compares with each /run/netns entry, as it does /proc.
    const selfNamespace = join(root, "self-ns");
    writeFileSync(selfNamespace, "");
    const source = readFileSync(new URL("./guest-open.sh", import.meta.url), "utf8")
      .replaceAll("/usr/local/lib/account-routes/", routes + "/")
      .replaceAll("/run/workbench-browser/open.sock", socket)
      .replaceAll("/run/netns/", netns + "/")
      .replaceAll("/usr/bin/node", process.execPath);
    const script = join(root, "guest-open.sh");
    const simulated = join(root, "guest-open-simulated.sh");
    writeFileSync(script, source);
    writeFileSync(simulated, source.replaceAll("/proc/self/ns/net", selfNamespace));
    const namespaceFile = join(netns, `net-${id}`);
    const enter = () => { rmSync(namespaceFile, { force: true }); linkSync(selfNamespace, namespaceFile); };
    const leave = () => { rmSync(namespaceFile, { force: true }); writeFileSync(namespaceFile, ""); };
    // The shared browser socket is served by this process, so the opener runs
    // asynchronously; a synchronous child would block its replies.
    const run = (command, args, env, input = "") => new Promise((resolve, reject) => {
      const child = spawn(command, args, { env, timeout: 10000 });
      let stderr = "";
      child.stderr.on("data", chunk => { stderr += chunk; });
      child.on("error", reject);
      child.on("close", status => resolve({ status, stderr }));
      child.stdin.end(input);
    });
    // A program in the namespace may run with an empty environment: no
    // PATH, BROWSER or ACCOUNT_BROWSER. The namespace alone decides.
    const open = (args, input) => run("/bin/sh", [simulated, ...args], {}, input);
    const reset = () => { shared.length = 0; rmSync(routed, { force: true }); };
    const routedCalls = () => read(routed, "utf8").split("\n").filter(Boolean);

    enter();
    let result = await open(["https://example.invalid/a"]);
    assert.equal(result.status, 0, result.stderr);
    assert.deepEqual(routedCalls(), ["--account-id", id, "--stdin", "url=https://example.invalid/a"]);
    assert.deepEqual(shared, []);

    // The account's opener only accepts https. Other web links are refused
    // here instead of falling back to the shared browser and its exit.
    reset();
    result = await open(["http://169.254.169.254/latest"]);
    assert.equal(result.status, 2);
    assert.equal(existsSync(routed), false);
    assert.deepEqual(shared, []);

    // The account's opener calls back with --route-id; that request goes to
    // the browser with its route and does not loop.
    reset();
    result = await open(["--route-id", id, "--stdin"], "https://example.invalid/d");
    assert.equal(result.status, 0, result.stderr);
    assert.equal(existsSync(routed), false);
    assert.deepEqual(shared.map(item => [item.path, item.url, item.route]), [["/new", "https://example.invalid/d", id]]);

    // Without the account's opener, the link stays closed.
    reset();
    chmodSync(opener, 0o644);
    result = await open(["https://example.invalid/e"]);
    chmodSync(opener, 0o755);
    assert.equal(result.status, 2);
    assert.deepEqual(shared, []);

    // Outside every account namespace the shared browser is used as before.
    reset();
    leave();
    result = await open(["https://example.invalid/c"]);
    assert.equal(result.status, 0, result.stderr);
    assert.equal(existsSync(routed), false);
    assert.deepEqual(shared.map(item => [item.path, item.url, item.route]), [["/new", "https://example.invalid/c", undefined]]);

    // Where the kernel lets this test make its own network namespace, check
    // the real comparison: the namespace is bound to /run/netns/net-<id>.
    const unshare = ["/usr/bin/unshare", "/bin/unshare"].find(path => existsSync(path));
    if (unshare && spawnSync(unshare, ["-rnm", "true"]).status === 0) {
      const inside = `mount --bind /proc/self/ns/net "$1" && shift && exec /bin/sh "$@"`;
      reset();
      result = await run(unshare, ["-rnm", "/bin/sh", "-c", inside, "sh", namespaceFile, script, "https://example.invalid/kernel"], {});
      assert.equal(result.status, 0, result.stderr);
      assert.deepEqual(routedCalls(), ["--account-id", id, "--stdin", "url=https://example.invalid/kernel"]);
      assert.deepEqual(shared, []);
      // Another namespace that is not bound under net-<id> is not routed.
      reset();
      result = await run(unshare, ["-rn", "/bin/sh", script, "https://example.invalid/other"], {});
      assert.equal(result.status, 0, result.stderr);
      assert.equal(existsSync(routed), false);
      assert.deepEqual(shared.map(item => item.url), ["https://example.invalid/other"]);
    }
  } finally {
    await new Promise(resolve => server.close(resolve));
    rmSync(root, { recursive: true, force: true });
  }
});
