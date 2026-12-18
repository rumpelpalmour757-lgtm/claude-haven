import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { Readable } from "node:stream";
import test from "node:test";
import vm from "node:vm";
import { accountOpenerRequest } from "./browser-login.mjs";

test("the local opener accepts desktop links and denies control commands", async () => {
  // Exercise the actual request handler in isolation, without starting Chromium,
  // listening on a network interface, or reading the guest's control token.
  const source = readFileSync(new URL("./browser-agent.mjs", import.meta.url), "utf8");
  const start = source.indexOf("async function handleOpener(");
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
    accountOpenerRequest,
    existsSync: path => path === `/run/netns/net-${routed}`,
    randomUUID: () => "e".repeat(24),
    loginBrowser: { open: async (login, address, activate, options) => { logins.push({ address, route: options.route, account: options.account }); return { ok: true }; } },
    mutate: fn => fn(),
    newTab: url => { opened.push(url); return { ok: true }; },
  };
  vm.runInNewContext(source.slice(start, end), state);
  const url = "https://example.invalid/测试";
  // handle serves the shared socket; an account's own socket is the same
  // handler told which account's folder the request arrived in.
  async function request(path, body = { url }, options = {}, socketAccount) {
    const bytes = Buffer.from(JSON.stringify(body));
    const req = Object.assign(Readable.from([bytes.subarray(0, -3), bytes.subarray(-3)]),
      { url: path, method: "POST", headers: {}, ...options });
    let status = 200;
    let response;
    const res = { setHeader() {}, writeHead(code) { status = code; }, end(data) { response = data; } };
    await (socketAccount === undefined ? handle(req, res) : state.handleOpener(req, res, socketAccount));
    assert.ok(response);
    return status;
  }
  const own = (path, body, socketAccount = routed) => request(path, body, {}, socketAccount);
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
  assert.equal(await own("/new", { url, route: routed, account: "c".repeat(24) }), 400);
  assert.equal(await request("/new", { url: "http://169.254.169.254/latest/meta-data/" }), 400);
  assert.equal(await request("/new", { url: "http://[::ffff:a9fe:a9fe]/" }), 400);
  // On an account exit only public https links open.
  assert.equal(await own("/new", { url: "http://example.invalid/", route: routed }), 400);
  assert.equal(await own("/new", { url: "https://10.0.0.1/", route: routed }), 400);
  assert.equal(await own("/new", { url: "http://example.invalid/" }), 400);
  // The shared socket takes no account or route claim at all: anyone who
  // reaches it could otherwise open any account's cookies (F1).
  for (const claim of [{ account: routed }, { route: routed }, { route: routed, account: routed }, { account: "c".repeat(24) }]) {
    assert.equal(await request("/new", { url: "https://claude.ai/login", ...claim }), 400);
    assert.equal(await request("/login-open", { url: "https://claude.ai/oauth/authorize", login: "e".repeat(24), ...claim }), 400);
  }
  assert.deepEqual(logins, []);
  // An account's own socket takes no claim of another account.
  assert.equal(await own("/new", { url: "https://claude.ai/login", account: "c".repeat(24) }), 400);
  assert.equal(await own("/new", { url: "https://claude.ai/login", route: routed }, "c".repeat(24)), 400);
  assert.deepEqual(logins, []);
  // A routed account's sign-in cookies are opened on its own exit even when
  // the caller left the route out.
  assert.equal(await own("/new", { url: "https://claude.ai/login", account: routed }), 200);
  assert.deepEqual(logins, [{ address: "https://claude.ai/login", route: routed, account: routed }]);
  // The window has to belong to the account named. A route whose exit is
  // gone opens nowhere: not in the shared browser and not on another exit.
  logins.length = 0;
  const work = "https://example.invalid/work?q=fictional";
  const gone = "d".repeat(24);
  assert.equal(await own("/new", { url: work, route: gone }, gone), 400);
  assert.equal(await own("/login-open", { url: work, route: gone, login: "e".repeat(24) }, gone), 400);
  assert.deepEqual(logins, []);
  // A work link that lost its route on the way still comes from the routed
  // account's own socket, so it opens on that account's exit, never in the
  // shared browser. (Before, the request alone named the account, and such
  // a link could only be refused.)
  assert.equal(await own("/new", { url: work, account: routed }), 200);
  assert.equal(await own("/new", { url: work }), 200);
  // The work desktop's own handoff opens once, on its exit, and its sign-in
  // stays there with or without the route.
  assert.equal(await own("/new", { url: work, route: routed, account: routed }), 200);
  assert.equal(await own("/login-open", { url: "https://claude.ai/oauth/authorize", account: routed, login: "e".repeat(24) }), 200);
  // A sign-in from the ordinary desktop uses the shared sign-in window.
  assert.equal(await request("/login-open", { url: "https://claude.ai/oauth/authorize", login: "e".repeat(24) }), 200);
  assert.deepEqual(logins, [
    { address: work, route: routed, account: routed },
    { address: work, route: routed, account: undefined },
    { address: work, route: routed, account: routed },
    { address: "https://claude.ai/oauth/authorize", route: routed, account: routed },
    { address: "https://claude.ai/oauth/authorize", route: undefined, account: undefined },
  ]);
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

// Which window a link reaches is decided in two places: guest-open.sh, which
// works out the desktop the request came from, and the browser's open socket,
// which maps a request to a window. These tests run both for real. The shell
// script and each account's opener (taken from account-network.sh) run with
// their fixed paths moved into a temporary directory, and the socket runs the
// actual request handler from browser-agent.mjs, with openerRequestRoute from
// browser-login.mjs where this version has it. Only the windows themselves
// are recorded instead of opened.
const workAccount = "b".repeat(24);
const otherAccount = "a".repeat(24);
const loginID = "c".repeat(24);
const undetermined = "无法确认所属账户，请回到原桌面重试\n";

async function openerHarness(t, { selfNamespace = true } = {}) {
  const fs = await import("node:fs");
  const { tmpdir } = await import("node:os");
  const { join } = await import("node:path");
  const { spawn } = await import("node:child_process");
  const http = await import("node:http");
  const login = await import("./browser-login.mjs");
  const root = fs.mkdtempSync(join(tmpdir(), "open-owner-"));
  const socket = join(root, "open.sock");
  const routes = join(root, "routes");
  const netns = join(root, "netns");
  const run = join(root, "run");
  const selfFile = join(root, "self-ns");
  const windows = [];
  fs.mkdirSync(netns);
  fs.mkdirSync(join(run, "desktop-session"), { recursive: true });
  fs.writeFileSync(selfFile, "");

  // The browser side: the real handler, recording each window it would open.
  const agent = readFileSync(new URL("./browser-agent.mjs", import.meta.url), "utf8");
  const start = agent.indexOf("async function handleOpener(");
  const end = agent.indexOf("if (existsSync(openSocketDir))", start);
  assert.ok(start >= 0 && end > start);
  let handle;
  const state = {
    Buffer, URL, ready: true, shuttingDown: false, openingTargets: 0,
    http: { createServer(fn) { handle = fn; return {}; } },
    isClaudeSignIn: login.isClaudeSignIn,
    existsSync: path => path.startsWith("/run/netns/") && fs.existsSync(join(netns, path.slice("/run/netns/".length))),
    randomUUID: () => "new-window",
    mutate: fn => fn(),
    loginBrowser: {
      async open(id, url, _activate, options) {
        windows.push({ window: options.external ? "account" : "login", url, login: id === "new-window" ? undefined : id,
          route: options.route, account: options.account });
        return { ok: true };
      },
      async finish(id) { windows.push({ window: "finish-login", login: id }); },
    },
    newTab: url => { windows.push({ window: "shared", url }); return { ok: true }; },
    broadcastState: () => windows.push({ window: "desktop-focus" }),
    events: new Set([{ write: () => windows.push({ window: "desktop-update" }) }]),
  };
  state.accountOpenerRequest = login.accountOpenerRequest;
  vm.runInNewContext(agent.slice(start, end), state);
  // /run/workbench-browser/open.sock is the socket of the account whose
  // confined command or Desktop the process runs in: a process in one
  // account's namespace, or the default Desktop bound to an account by its
  // marker, reaches that account's own socket. The ordinary desktop reaches
  // the shared one, whose requests decide as no account.
  let socketAccount;
  let namespaces = [];
  let bound;
  const reachable = () => namespaces.length === 1 ? namespaces[0] : namespaces.length === 0 ? bound : undefined;
  const server = http.createServer((req, res) => {
    socketAccount = reachable();
    return socketAccount === undefined ? handle(req, res) : state.handleOpener(req, res, socketAccount);
  });
  await new Promise(resolve => server.listen(socket, resolve));
  t.after(async () => {
    await new Promise(resolve => server.close(resolve));
    fs.rmSync(root, { recursive: true, force: true });
  });

  const source = readFileSync(new URL("./guest-open.sh", import.meta.url), "utf8")
    .replaceAll("/usr/local/lib/account-routes/", routes + "/")
    .replaceAll("/run/workbench-browser/open.sock", socket)
    .replaceAll("/run/netns/", netns + "/")
    .replaceAll("/run/desktop-", run + "/desktop-")
    .replaceAll("/usr/bin/gio", join(root, "gio"))
    .replaceAll("/usr/bin/node", process.execPath)
    .replaceAll("/proc/self/ns/net", selfNamespace ? selfFile : join(root, "unreadable-ns"));
  const script = join(root, "guest-open.sh");
  fs.writeFileSync(script, source);
  fs.writeFileSync(join(root, "xdg-open"), `#!/bin/sh\nexec /bin/sh '${script}' "$@"\n`);
  fs.chmodSync(join(root, "xdg-open"), 0o755);
  fs.writeFileSync(join(root, "gio"), `#!/bin/sh\nprintf '%s\\n' "$*" >> '${join(root, "gio.log")}'\n`);
  fs.chmodSync(join(root, "gio"), 0o755);

  // Each account's opener is the one account-network.sh installs, with one
  // line added that records how it was called.
  const network = readFileSync(new URL("../workbench/account-network.sh", import.meta.url), "utf8");
  const template = network.slice(network.indexOf("<<'OPEN'\n") + "<<'OPEN'\n".length, network.indexOf("\nOPEN\n") + 1)
    .replace("set -euo pipefail\n", "set -euo pipefail\nprintf '%s\\n' \"$*\" >>\"$0.calls\"\n")
    .replaceAll("/usr/local/bin/xdg-open", join(root, "xdg-open"))
    .replaceAll("/run/workbench-browser/open.sock", socket);
  assert.match(template, /^#!\/bin\/bash\n/);
  for (const id of [workAccount, otherAccount]) {
    fs.mkdirSync(join(routes, id), { recursive: true });
    fs.writeFileSync(join(routes, id, "open"), template);
    fs.chmodSync(join(routes, id, "open"), 0o755);
  }

  const read = path => fs.existsSync(path) ? fs.readFileSync(path, "utf8").split("\n").filter(Boolean) : [];
  return {
    windows,
    // Put this process in an account's namespace, or leave every one.
    inside(...ids) {
      namespaces = ids;
      for (const name of fs.readdirSync(netns)) fs.rmSync(join(netns, name), { force: true });
      for (const id of [workAccount, otherAccount]) {
        if (ids.includes(id)) fs.linkSync(selfFile, join(netns, `net-${id}`));
        else fs.writeFileSync(join(netns, `net-${id}`), "");
      }
    },
    noNamespaces() {
      namespaces = [];
      for (const name of fs.readdirSync(netns)) fs.rmSync(join(netns, name), { force: true });
    },
    brokenNamespace(id) { fs.rmSync(join(netns, `net-${id}`), { force: true }); fs.symlinkSync(join(root, "gone"), join(netns, `net-${id}`)); },
    // The account marker of the ordinary desktop, as desktop_registry.go writes it.
    scope(text) {
      bound = /^([a-f0-9]{24}) (shared|dedicated|node) /.exec(text ?? "")?.[1];
      const path = join(run, "desktop-session", "account-scope");
      fs.rmSync(path, { recursive: true, force: true });
      if (text === "directory") fs.mkdirSync(path);
      else if (text !== undefined) fs.writeFileSync(path, text);
    },
    desktopSession: join(run, "desktop-session"),
    profile(name) {
      fs.mkdirSync(join(run, `desktop-${name}`), { recursive: true });
      return { HOME: join(root, ".local/share/desktop-profiles", name, "home"), XDG_RUNTIME_DIR: join(run, `desktop-${name}`) };
    },
    opener: id => read(join(routes, id, "open.calls")),
    gio: () => read(join(root, "gio.log")),
    open(args, env = {}, input = "") {
      return new Promise((resolve, reject) => {
        const child = spawn("/bin/sh", [script, ...args], { env, timeout: 10000 });
        let stderr = "";
        child.stderr.on("data", chunk => { stderr += chunk; });
        child.on("error", reject);
        child.on("close", status => resolve({ status, stderr }));
        child.stdin.end(input);
      });
    },
  };
}

function assertStopped(h, result, url) {
  assert.notEqual(result.status, 0);
  assert.equal(result.stderr, undetermined);
  assert.ok(!result.stderr.includes(url));
  assert.deepEqual(h.windows, [], "nothing may open");
  assert.deepEqual(h.opener(workAccount), []);
  assert.deepEqual(h.opener(otherAccount), []);
  assert.deepEqual(h.gio(), []);
}

function assertWorkWindow(h, result, url, account = workAccount) {
  assert.equal(result.status, 0, result.stderr);
  assert.deepEqual(h.windows, [{ window: "account", url, login: undefined, route: account, account }]);
  const other = account === workAccount ? otherAccount : workAccount;
  assert.deepEqual(h.opener(account), [`--account-id ${account} --stdin`]);
  assert.deepEqual(h.opener(other), []);
}

test("a work desktop's link opens once in its own account window", async t => {
  const h = await openerHarness(t);
  h.inside(workAccount);
  const url = "https://example.invalid/work?q=fictional";
  assertWorkWindow(h, await h.open([url]), url);
});

test("a login left in the environment does not move a work desktop's link", async t => {
  const h = await openerHarness(t);
  h.inside(workAccount);
  const url = "https://example.invalid/after-login";
  assertWorkWindow(h, await h.open([url], { LOGIN_ID: loginID }), url);
});

test("the ordinary desktop's account marker does not move a work desktop's link", async t => {
  for (const marker of [`${workAccount} shared x y\n`, `${otherAccount} shared x y\n`, `${otherAccount} node x y\n`, `${otherAccount} dedicated x y\n`]) {
    const h = await openerHarness(t);
    h.inside(workAccount);
    h.scope(marker);
    const url = "https://example.invalid/marker";
    assertWorkWindow(h, await h.open([url], { XDG_RUNTIME_DIR: h.desktopSession }), url);
  }
});

test("a login and a desktop marker left together do not move a work desktop's link", async t => {
  const h = await openerHarness(t);
  h.inside(workAccount);
  h.scope(`${otherAccount} shared x y\n`);
  const url = "https://example.invalid/both";
  assertWorkWindow(h, await h.open([url], { LOGIN_ID: loginID, XDG_RUNTIME_DIR: h.desktopSession }), url);
});

test("a work desktop whose identity cannot be read opens nothing", async t => {
  const url = "https://example.invalid/unknown?q=fictional";
  // This process's own namespace cannot be read while account namespaces exist.
  let h = await openerHarness(t, { selfNamespace: false });
  h.inside(workAccount);
  assertStopped(h, await h.open([url]), url);
  h = await openerHarness(t, { selfNamespace: false });
  h.inside(workAccount);
  assertStopped(h, await h.open([url], { LOGIN_ID: loginID }), url);
  // One account's namespace entry cannot be read.
  h = await openerHarness(t);
  h.inside();
  h.brokenNamespace(workAccount);
  assertStopped(h, await h.open([url]), url);
  // The ordinary desktop's marker cannot be read or names no account.
  for (const marker of ["directory", "not-an-account shared x y\n", `${workAccount} unknown x y\n`]) {
    h = await openerHarness(t);
    h.inside();
    h.scope(marker);
    assertStopped(h, await h.open([url], { XDG_RUNTIME_DIR: h.desktopSession }), url);
  }
});

test("two accounts that both match open nothing, in either order", async t => {
  const url = "https://example.invalid/both-match";
  for (const env of [{}, { LOGIN_ID: loginID }]) {
    const h = await openerHarness(t);
    h.inside(workAccount, otherAccount);
    assertStopped(h, await h.open([url], env), url);
  }
  // A single match decides wherever it falls in the listing.
  for (const id of [otherAccount, workAccount]) {
    const h = await openerHarness(t);
    h.inside(id);
    assertWorkWindow(h, await h.open([url]), url, id);
  }
});

test("ownership that contradicts itself opens nothing", async t => {
  const url = "https://example.invalid/contradiction";
  // The kernel says one account, the caller another.
  let h = await openerHarness(t);
  h.inside(workAccount);
  assertStopped(h, await h.open(["--account-id", otherAccount, url]), url);
  // A handoff that names another account's route.
  h = await openerHarness(t);
  h.inside(workAccount);
  assertStopped(h, await h.open(["--route-id", otherAccount, "--stdin"], {}, url), url);
  // A route and an account that disagree.
  h = await openerHarness(t);
  h.inside(workAccount);
  assertStopped(h, await h.open(["--route-id", workAccount, "--account-id", otherAccount, "--stdin"], {}, url), url);
  // A route handoff from outside every account namespace while the
  // browser socket is present, where the real handoff never runs.
  h = await openerHarness(t);
  h.inside();
  assertStopped(h, await h.open(["--route-id", workAccount, "--stdin"], {}, url), url);
  // The ordinary desktop says it runs in an account's namespace, but it does
  // not, or says it is on the shared network for an account with its own exit.
  for (const marker of [`${workAccount} node x y\n`, `${workAccount} shared x y\n`]) {
    h = await openerHarness(t);
    h.inside();
    h.scope(marker);
    assertStopped(h, await h.open([url], { XDG_RUNTIME_DIR: h.desktopSession }), url);
  }
  // A caller outside every account namespace names an account with its own exit.
  h = await openerHarness(t);
  h.inside();
  assertStopped(h, await h.open(["--account-id", workAccount, url]), url);
});

test("the ordinary desktop keeps opening links in the shared browser", async t => {
  const url = "https://example.invalid/main";
  let h = await openerHarness(t);
  h.inside();
  let result = await h.open([url]);
  assert.equal(result.status, 0, result.stderr);
  assert.deepEqual(h.windows, [{ window: "shared", url }]);
  assert.deepEqual([h.opener(workAccount), h.opener(otherAccount)], [[], []]);
  // No account namespaces at all, as on a guest without routed accounts or a
  // host without /proc: nothing to belong to, so nothing to confirm.
  h = await openerHarness(t, { selfNamespace: false });
  h.noNamespaces();
  result = await h.open([url]);
  assert.equal(result.status, 0, result.stderr);
  assert.deepEqual(h.windows, [{ window: "shared", url }]);
  // Assigned to an account on the shared network, which has no exit of its own.
  h = await openerHarness(t);
  h.noNamespaces();
  h.scope(`${workAccount} shared x y\n`);
  result = await h.open([url], { XDG_RUNTIME_DIR: h.desktopSession });
  assert.equal(result.status, 0, result.stderr);
  assert.equal(h.windows.length, 1);
  assert.equal(h.windows[0].url, url);
  assert.equal(h.windows[0].route, undefined);
  // A login started on the ordinary desktop before an update.
  h = await openerHarness(t);
  h.inside();
  const signIn = "https://claude.ai/oauth/authorize?state=fictional";
  result = await h.open([signIn], { LOGIN_ID: loginID });
  assert.equal(result.status, 0, result.stderr);
  assert.deepEqual(h.windows, [{ window: "login", url: signIn, login: loginID, route: undefined, account: undefined }]);
});

test("independent desktops open links with their own handlers", async t => {
  const url = "https://example.invalid/profile";
  for (const env of [{}, { LOGIN_ID: loginID }]) {
    const h = await openerHarness(t);
    h.inside(workAccount);
    const result = await h.open([url], { ...h.profile("second"), ...env });
    assert.equal(result.status, 0, result.stderr);
    assert.deepEqual(h.gio(), [`open ${url}`]);
    assert.deepEqual(h.windows, []);
    assert.deepEqual([h.opener(workAccount), h.opener(otherAccount)], [[], []]);
  }
  // Another desktop's runtime directory cannot vouch for this one.
  const h = await openerHarness(t);
  h.inside();
  const { HOME } = h.profile("second");
  const { XDG_RUNTIME_DIR } = h.profile("first");
  assertStopped(h, await h.open([url], { HOME, XDG_RUNTIME_DIR }), url);
});

test("sign-in links and their completion stay with the account that started them", async t => {
  const signIn = "https://claude.ai/oauth/authorize?state=fictional";
  // The login launcher in claude-account.py names the account and the login.
  let h = await openerHarness(t);
  h.inside(workAccount);
  let result = await h.open(["--account-id", workAccount, "--login-id", loginID, signIn]);
  assert.equal(result.status, 0, result.stderr);
  assert.deepEqual(h.windows, [{ window: "login", url: signIn, login: loginID, route: workAccount, account: workAccount }]);
  assert.deepEqual(h.opener(workAccount), [`--account-id ${workAccount} --login-id ${loginID} --stdin`]);
  // Without the account, the namespace still keeps the login on its exit.
  h = await openerHarness(t);
  h.inside(workAccount);
  result = await h.open(["--login-id", loginID, signIn]);
  assert.equal(result.status, 0, result.stderr);
  assert.deepEqual(h.windows, [{ window: "login", url: signIn, login: loginID, route: workAccount, account: workAccount }]);
  // The account's opener finishes the login through the same route.
  h = await openerHarness(t);
  h.inside(workAccount);
  result = await h.open(["--route-id", workAccount, "--account-id", workAccount, "--login-id", loginID, "--finish-login"]);
  assert.equal(result.status, 0, result.stderr);
  assert.deepEqual(h.windows, [{ window: "finish-login", login: loginID }]);
  // A login on the ordinary desktop uses the shared sign-in window.
  h = await openerHarness(t);
  h.inside();
  result = await h.open(["--login-id", loginID, signIn]);
  assert.equal(result.status, 0, result.stderr);
  assert.deepEqual(h.windows, [{ window: "login", url: signIn, login: loginID, route: undefined, account: undefined }]);
});

test("a blank page opens once and never takes an account's route", async t => {
  for (const ids of [[], [workAccount]]) {
    const h = await openerHarness(t);
    h.inside(...ids);
    const result = await h.open(["about:blank"], { LOGIN_ID: loginID });
    assert.equal(result.status, 0, result.stderr);
    assert.deepEqual(h.windows, [{ window: "shared", url: "about:blank" }]);
    assert.deepEqual([h.opener(workAccount), h.opener(otherAccount)], [[], []]);
  }
});

test("documentation links follow the desktop they came from", async t => {
  const update = "https://code.claude.com/docs/desktop-linux#update";
  const docs = "https://code.claude.com/docs/en/overview";
  // The update button on the ordinary desktop signals the in-app updater
  // and never sends the link anywhere.
  let h = await openerHarness(t);
  h.inside();
  let result = await h.open([update], { XDG_RUNTIME_DIR: h.desktopSession });
  assert.equal(result.status, 0, result.stderr);
  assert.deepEqual(h.windows, [{ window: "desktop-update" }]);
  // Any other documentation page opens like any other link.
  h = await openerHarness(t);
  h.inside();
  result = await h.open([docs], { XDG_RUNTIME_DIR: h.desktopSession });
  assert.equal(result.status, 0, result.stderr);
  assert.deepEqual(h.windows, [{ window: "shared", url: docs }]);
  // In a work desktop both go through that account, once.
  for (const url of [docs, update]) {
    h = await openerHarness(t);
    h.inside(workAccount);
    assertWorkWindow(h, await h.open([url], { LOGIN_ID: loginID }), url);
  }
});

test("a program outside an account cannot open that account's window by naming it", async t => {
  // The ordinary desktop and any other program outside every account reach
  // only the shared socket. Naming an account there opened that account's
  // sign-in cookies before (F1); now nothing opens.
  const signIn = "https://claude.ai/login";
  for (const args of [["--account-id", workAccount, signIn], ["--account-id", workAccount, "--login-id", loginID, signIn]]) {
    const h = await openerHarness(t);
    h.noNamespaces();
    const result = await h.open(args);
    assert.notEqual(result.status, 0);
    assert.deepEqual(h.windows, [], "nothing may open");
  }
  // The same account's own processes still open it on their own socket.
  const h = await openerHarness(t);
  h.noNamespaces();
  h.scope(`${workAccount} shared x y\n`);
  const result = await h.open([signIn], { XDG_RUNTIME_DIR: h.desktopSession });
  assert.equal(result.status, 0, result.stderr);
  assert.deepEqual(h.windows, [{ window: "login", url: signIn, login: undefined, route: undefined, account: workAccount }]);
});
