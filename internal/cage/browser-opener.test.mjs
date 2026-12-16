// F1: the link opener must know which account sent a request from the socket
// it arrived on, never from what the request claims.
import test from "node:test";
import assert from "node:assert/strict";
import http from "node:http";
import { mkdtemp, mkdir, readFile, rm, rmdir, stat, symlink } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";

const A = "a".repeat(24), B = "b".repeat(24), C = "c".repeat(24);
const signIn = "https://claude.ai/login";

test("opener requests: the socket names the account, the request cannot", async () => {
  const { accountOpenerRequest } = await import("./browser-login.mjs");
  const hasRoute = id => id === B;
  // The shared socket takes no account claim: that is how another account's
  // cookies could be opened by anyone who reaches it.
  for (const claim of [{ account: A }, { route: B }, { route: B, account: B }]) {
    assert.throws(() => accountOpenerRequest("/new", { url: signIn, ...claim }, undefined, hasRoute), /shared socket/);
  }
  // Without a claim the shared socket behaves as before.
  assert.deepEqual(accountOpenerRequest("/new", { url: "https://example.com/" }, undefined, hasRoute), { route: undefined, account: undefined });
  assert.deepEqual(accountOpenerRequest("/new", { url: "http://localhost:5173/" }, undefined, hasRoute), { route: undefined, account: undefined });
  assert.throws(() => accountOpenerRequest("/new", { url: "http://169.254.169.254/" }, undefined, hasRoute), /not allowed/);
  // An account's own socket: a claim must name that account.
  assert.deepEqual(accountOpenerRequest("/new", { url: signIn, account: A }, A, hasRoute), { route: undefined, account: A });
  assert.throws(() => accountOpenerRequest("/new", { url: signIn, account: C }, A, hasRoute), /another account/);
  assert.throws(() => accountOpenerRequest("/new", { url: signIn, route: B }, A, hasRoute), /another account/);
  assert.throws(() => accountOpenerRequest("/login-open", { url: signIn, login: "d".repeat(24), account: B }, A, hasRoute), /another account/);
  assert.throws(() => accountOpenerRequest("/new", { url: signIn, route: B, account: A }, B, hasRoute), /another account/);
  // An unclaimed request stays unclaimed on an account without an exit.
  assert.deepEqual(accountOpenerRequest("/new", { url: "https://example.com/" }, A, hasRoute), { route: undefined, account: undefined });
  // An account with its own exit never opens a page on the shared exit,
  // whether or not the request names the route.
  assert.deepEqual(accountOpenerRequest("/new", { url: "https://example.com/" }, B, hasRoute), { route: B, account: undefined });
  assert.deepEqual(accountOpenerRequest("/login-open", { url: signIn, login: "d".repeat(24) }, B, hasRoute), { route: B, account: undefined });
  assert.deepEqual(accountOpenerRequest("/new", { url: signIn, route: B, account: B }, B, hasRoute), { route: B, account: B });
  assert.throws(() => accountOpenerRequest("/new", { url: "http://localhost:3000/" }, B, hasRoute), /account exit/);
  // A blank tab carries nothing and opens as before; other routes need no URL.
  assert.deepEqual(accountOpenerRequest("/new", { url: "about:blank" }, B, hasRoute), { route: undefined, account: undefined });
  assert.deepEqual(accountOpenerRequest("/login-finish", { login: "d".repeat(24) }, B, hasRoute), { route: undefined, account: undefined });
  for (const bad of ["", "A".repeat(24), "../" + "a".repeat(21), 7]) {
    assert.throws(() => accountOpenerRequest("/new", { url: signIn }, bad, hasRoute), /socket account/);
  }
});

function post(socketPath, body) {
  return new Promise((resolve, reject) => {
    const req = http.request({ socketPath, path: "/new", method: "POST" }, res => {
      let data = "";
      res.on("data", chunk => { data += chunk; });
      res.on("end", () => resolve({ status: res.statusCode, body: data }));
    });
    req.on("error", reject);
    req.end(JSON.stringify(body));
  });
}

async function until(check, what) {
  for (let i = 0; i < 200; i++) {
    if (await check()) return;
    await new Promise(resolve => setTimeout(resolve, 25));
  }
  assert.fail(`timed out waiting for ${what}`);
}

const exists = path => stat(path).then(() => true, () => false);

test("opener sockets: one per account folder, answering as that account", async () => {
  const { accountOpenerRequest, serveAccountOpeners } = await import("./browser-login.mjs");
  // A socket path is limited to about 104 bytes; macOS's temporary folder
  // alone takes half of that.
  const dir = await mkdtemp(join(process.platform === "darwin" ? "/tmp" : tmpdir(), "op-"));
  const accounts = join(dir, "accounts");
  await mkdir(join(accounts, A), { recursive: true });
  await mkdir(join(accounts, B));
  await mkdir(join(accounts, "not-an-account"));
  await mkdir(join(dir, "elsewhere"));
  await symlink(join(dir, "elsewhere"), join(accounts, C));
  const hasRoute = id => id === B;
  const seen = [];
  const handler = async (req, res, socketAccount) => {
    let text = "";
    for await (const chunk of req) text += chunk;
    try {
      const decided = accountOpenerRequest(req.url, JSON.parse(text), socketAccount, hasRoute);
      seen.push(socketAccount);
      res.end(JSON.stringify(decided));
    } catch (error) {
      res.writeHead(400);
      res.end(error.message);
    }
  };
  const openers = serveAccountOpeners(accounts, handler, { interval: 50 });
  try {
    await until(() => openers.accounts().length === 2, "both account sockets");
    assert.deepEqual(openers.accounts(), [A, B]);
    assert.equal((await stat(join(accounts, A, "open.sock"))).mode & 0o777, 0o660);
    // Neither a folder with another name nor a link to elsewhere is served.
    assert.equal(await exists(join(dir, "elsewhere", "open.sock")), false);
    assert.equal(await exists(join(accounts, "not-an-account", "open.sock")), false);

    // Account A's processes cannot have account B's cookies opened.
    const stolen = await post(join(accounts, A, "open.sock"), { url: signIn, account: B });
    assert.equal(stolen.status, 400);
    assert.match(stolen.body, /another account/);
    const own = await post(join(accounts, A, "open.sock"), { url: signIn, account: A });
    assert.deepEqual([own.status, JSON.parse(own.body)], [200, { account: A }]);
    // Account B, with its own exit, opens even an unclaimed page on that exit.
    const routed = await post(join(accounts, B, "open.sock"), { url: "https://example.com/" });
    assert.deepEqual([routed.status, JSON.parse(routed.body)], [200, { route: B }]);
    assert.deepEqual(seen, [A, B]);

    // A folder made later gets its socket; a folder that goes away loses it.
    await mkdir(join(accounts, C.replace(/c/g, "e")));
    await until(() => openers.accounts().includes("e".repeat(24)), "a new account socket");
    await rm(join(accounts, A, "open.sock"));
    await rmdir(join(accounts, A));
    await until(() => !openers.accounts().includes(A), "the removed account's socket to close");
    // A socket removed under a folder that stays is placed again.
    await rm(join(accounts, B, "open.sock"));
    await until(() => exists(join(accounts, B, "open.sock")), "the account socket again");
    const again = await post(join(accounts, B, "open.sock"), { url: signIn, account: B });
    assert.equal(again.status, 200);
  } finally {
    openers.close();
    await rm(dir, { recursive: true, force: true });
  }
});

test("browser agent: every opener request is decided by the socket it arrived on", async () => {
  const source = await readFile(new URL("./browser-agent.mjs", import.meta.url), "utf8");
  // The claim alone used to decide (openerRequestRoute(req.url, input, ...)).
  assert.doesNotMatch(source, /openerRequestRoute\(/, "the opener handler decides from the request's own claim");
  assert.match(source, /async function handleOpener\(req, res, socketAccount\)/);
  assert.match(source, /accountOpenerRequest\(req\.url, input, socketAccount, /);
  assert.match(source, /http\.createServer\(\(req, res\) => handleOpener\(req, res, undefined\)\)/,
    "the shared socket must decide as no account");
  assert.match(source, /serveAccountOpeners\(accountsDir, handleOpener, /);
});
