import assert from "node:assert/strict";
import test from "node:test";
import { spawnSync } from "node:child_process";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { AccountLoginCookies } from "./browser-cookies.mjs";
import { LoginBrowser, formatCDPDiagnostic, isClaudeSignIn } from "./browser-login.mjs";

test("login redirects and popups stay private, closing one login leaves the other open", async () => {
  const closed = [];
  let contexts = 0;
  const browser = new LoginBrowser(async (method, params, sessionId) => {
    if (method === "Target.createBrowserContext") return { browserContextId: String(++contexts) };
    if (method === "Target.createTarget") {
      assert.equal(params.url, "about:blank", "login must be prepared before navigation");
      return { targetId: "tab-" + params.browserContextId };
    }
    if (method === "Page.navigate") assert.equal(sessionId, "prepared-page");
    if (method === "Target.disposeBrowserContext") closed.push(params.browserContextId);
  });
  const page = { url: "https://claude.ai/oauth/authorize?state=secret", title: "secret" };
  assert.equal(browser.tab(page), page);
  for (const id of ["a", "b"]) {
    await browser.open(id.repeat(24), page.url, async tab => {
      assert.equal(browser.tab(tab).url, "https://claude.ai");
      return "prepared-page";
    });
  }
  const popup = { ...page, targetId: "popup", browserContextId: "1", url: "http://localhost:9123/callback?code=secret" };
  const privateTab = browser.tab(popup);
  assert.equal(privateTab.title, "账号授权");
  assert.equal(privateTab.url, "http://localhost:9123");
  await browser.finish("a".repeat(24));
  assert.deepEqual(closed, ["1"]);
  assert.equal(browser.tab(popup, privateTab).url, privateTab.url);
  await browser.finish("b".repeat(24));
  assert.deepEqual(closed, ["1", "2"]);
});

test("regular account cookies survive a browser restart without entering other logins", async t => {
  const root = await mkdtemp(join(tmpdir(), "login-cookies-"));
  t.after(() => rm(root,{recursive:true, force:true}));
  const authorization = "https://claude.ai/oauth/authorize?state=synthetic";
  const a = "a".repeat(24), b = "b".repeat(24);
  const cookie = {name:"test", value:"account-a-only", domain:"claude.ai",path:"/",secure:true,httpOnly:true,session:true};
  function launch() {
    const contexts=new Map();
    let sequence=0;
    const cdp=async (action,params) => {
      if (action==="Target.createBrowserContext") {
        const id=String(++sequence); contexts.set(id,[]); return {browserContextId:id};
      }
      if (action==="Target.createTarget") return {targetId:"tab-"+sequence};
      if (action==="Storage.getCookies") return {cookies:contexts.get(params.browserContextId)};
      if (action==="Storage.setCookies") contexts.set(params.browserContextId,params.cookies.map(c => ({...c, domain:c.domain || new URL(c.url).hostname})));
      if (action==="Target.disposeBrowserContext") contexts.delete(params.browserContextId);
    };
    return {browser:new LoginBrowser(cdp,new AccountLoginCookies(root)),contexts};
  }
  const first=launch();
  await first.browser.open(a,authorization,async ({browserContextId})=>{
    first.contexts.set(browserContextId,[cookie]); return "session";
  },{private:false,account:a});
  await first.browser.finish(a);
  assert.equal(first.contexts.size,0);
  assert.ok(!(await readFile(join(root,a))).includes(Buffer.from(cookie.value)));
  const second=launch();
  for(const [account,privateMode,want] of [[b,false,[]],[a,true,[]],[a,false,[cookie.value]]]){
    await second.browser.open(account,authorization,async ({browserContextId})=>{
      assert.deepEqual(second.contexts.get(browserContextId).map(c=>c.value),want);
      return "session";
    },{private:privateMode,account});
    await second.browser.finish(account);
  }
});

test("only official sign-in paths opt external links into login handling", () => {
  for (const address of ["https://claude.ai/login/app-google-auth","https://claude.com/cai/login/app-google-auth","https://claude.ai/magic-link","https://claude.ai/sso-callback","https://claude.ai/login/sso-providers","https://claude.com/cai/oauth/authorize?state=one","https://api.workos.com/sso/authorize?redirect_uri=https://claude.ai/sso-callback","https://accounts.google.com/o/oauth2/v2/auth?redirect_uri=https://claude.com/auth"])
    assert.equal(isClaudeSignIn(address), true, address);
  for (const address of ["https://claude.ai/chat/123","https://claude.ai.example.org/login","https://docs.example.org/login","https://claude.ai:445/login","https://api.workos.com/sso/authorize","https://api.workos.com/sso/authorize?redirect_uri=https://example.org/auth","https://accounts.google.com/o/oauth2/v2/auth?redirect_uri=https://claude.ai.example.org/auth"])
    assert.equal(isClaudeSignIn(address), false, address);
  assert.equal(isClaudeSignIn("https://api.workos.com/sso/authorize", true), true);
});

test("navigation handoff completes without another active event-loop handle", () => {
  // A test runner can keep Node alive even when the only timeout was unref'ed.
  const child = spawnSync(process.execPath, ["--input-type=module", "--eval", `
    import { LoginBrowser } from "${new URL("./browser-login.mjs", import.meta.url).href}";
    const browser = new LoginBrowser(() => new Promise(() => {}), undefined, {navigateWait: 15});
    await browser.navigate("https://example.invalid/", "session");
    console.log("handed off");
  `], { encoding: "utf8", timeout: 5000 });
  assert.equal(child.status, 0, child.error?.message || child.stderr);
  assert.equal(child.stdout.trim(), "handed off");
});

test("slow Page.navigate hands off the live login tab instead of disposing it (#791)", async () => {
  const timeouts = new Map();
  const disposed = [];
  let finishNavigate;
  const navigatePending = new Promise((resolve, reject) => {
    finishNavigate = { resolve, reject };
  });
  const browser = new LoginBrowser(
    (method, params, sessionId, timeout) => {
      timeouts.set(method, timeout);
      if (method === "Target.createBrowserContext") return Promise.resolve({ browserContextId: "ctx-1" });
      if (method === "Target.createTarget") return Promise.resolve({ targetId: "tab-1" });
      if (method === "Page.navigate") {
        assert.equal(sessionId, "session-1");
        return navigatePending;
      }
      if (method === "Target.disposeBrowserContext") {
        disposed.push(params.browserContextId);
        return Promise.resolve({});
      }
      return Promise.resolve({});
    },
    undefined,
    { commandTimeout: 12000, navigateTimeout: 30000, navigateWait: 25 },
  );

  const opened = await browser.open(
    "c".repeat(24),
    "https://claude.ai/oauth/authorize?state=slow-proxy",
    async () => "session-1",
  );
  assert.deepEqual(opened, { id: "tab-1", incognito: true });
  assert.deepEqual(disposed, [], "slow navigation must not dispose the login browser context");
  assert.equal(timeouts.get("Target.createBrowserContext"), 12000);
  assert.equal(timeouts.get("Target.createTarget"), 12000);
  assert.equal(timeouts.get("Page.navigate"), 30000);

  // Late failure after handoff is logged cleanly without an unhandled rejection.
  const errors = [];
  const origError = console.error;
  console.error = (...args) => errors.push(args.join(" "));
  try {
    finishNavigate.reject(new Error("Browser command timed out: Page.navigate"));
    await new Promise(resolve => setTimeout(resolve, 10));
  } finally {
    console.error = origError;
  }
  assert.ok(errors.some(line => line.includes("stage=navigate") && line.includes("Page/navigate")), errors.join("\n"));

  await browser.finish("c".repeat(24));
  assert.deepEqual(disposed, ["ctx-1"]);
});

test("login open failures log stage and redaction-safe CDP method and still clean up (#791)", async () => {
  const cases = [
    {
      name: "create-context",
      failAt: "Target.createBrowserContext",
      wantStage: "stage=create-context",
      wantMethod: "Target/createBrowserContext",
    },
    {
      name: "create-target",
      failAt: "Target.createTarget",
      wantStage: "stage=create-target",
      wantMethod: "Target/createTarget",
    },
    {
      name: "navigate",
      failAt: "Page.navigate",
      wantStage: "stage=navigate",
      wantMethod: "Page/navigate",
    },
  ];
  for (const tc of cases) {
    const disposed = [];
    const errors = [];
    const origError = console.error;
    console.error = (...args) => errors.push(args.join(" "));
    try {
      const browser = new LoginBrowser(async (method, params) => {
        if (method === tc.failAt) throw new Error(`Browser command timed out: ${method}`);
        if (method === "Target.createBrowserContext") return { browserContextId: "ctx-" + tc.name };
        if (method === "Target.createTarget") return { targetId: "tab-" + tc.name };
        if (method === "Target.disposeBrowserContext") {
          disposed.push(params.browserContextId);
          throw new Error("dispose failed");
        }
      });
      await assert.rejects(
        browser.open("d".repeat(24), "https://claude.ai/oauth/authorize?state=fail", async () => "session"),
        /授权页面未能打开/,
      );
    } finally {
      console.error = origError;
    }
    assert.ok(
      errors.some(line => line.includes(tc.wantStage) && line.includes(tc.wantMethod)),
      `${tc.name}: unexpected error logs: ${errors.join(" | ")}`,
    );
    if (tc.failAt !== "Target.createBrowserContext") {
      assert.deepEqual(disposed, ["ctx-" + tc.name], `${tc.name}: context should be disposed`);
    }
  }
});

test("formatCDPDiagnostic rewrites only fixed CDP methods and leaves hostnames untouched", () => {
  assert.equal(
    formatCDPDiagnostic(new Error("Browser command timed out: Target.createTarget")),
    "Browser command timed out: Target/createTarget",
  );
  assert.equal(
    formatCDPDiagnostic(new Error("Browser command timed out: Page.navigate at example.com")),
    "Browser command timed out: Page/navigate at example.com",
  );
});

test("a signed-in Claude homepage can resume its own Code authorization in the same tab", async () => {
  const navigations = [];
  let targets = 0;
  const browser = new LoginBrowser(async (method, params, session) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "context-" + targets };
    if (method === "Target.createTarget") return { targetId: "tab-" + ++targets };
    if (method === "Page.navigate") navigations.push([session, params.url]);
    return {};
  });
  const id = "a".repeat(24);
  const url = "https://claude.com/cai/oauth/authorize?state=fixture";
  await browser.open(id, url, async () => "original");
  const tab = browser.tab({ targetId: "tab-1", url: "https://claude.ai/new", title: "private" });
  const popup = browser.tab({ targetId: "popup", openerId: "tab-1", url: "https://claude.ai/new" });
  assert.equal(popup.resumeAuthorization, false);
  await assert.rejects(browser.resumeAuthorization("popup", async () => "popup-session"));
  assert.equal(tab.resumeAuthorization, true);
  assert.equal(JSON.stringify(tab).includes("fixture"), false);
  await browser.resumeAuthorization("tab-1", async () => "original");
  assert.deepEqual(navigations, [["original", url], ["original", url]]);
  assert.equal(targets, 1);
  await browser.finish(id);
  await assert.rejects(browser.resumeAuthorization("tab-1", async () => "original"));
});

test("opener hosts: link-local and metadata are never opened, private ones stay off account exits", async () => {
  const { openerHostClass } = await import("./browser-login.mjs");
  for (const address of ["http://169.254.169.254/latest", "http://2852039166/", "http://0xa9fea9fe/",
    "http://[fe80::1]/", "http://[::ffff:169.254.169.254]/", "http://0.1.2.3/",
    "http://metadata.google.internal/", "http://metadata/",
    // AWS IPv6, Alibaba Cloud and NAT64-wrapped metadata addresses.
    "http://[fd00:ec2::254]/", "http://100.100.100.200/", "http://[64:ff9b::a9fe:a9fe]/", "http://[64:ff9b::169.254.169.254]/"]) {
    assert.equal(openerHostClass(new URL(address).hostname), "blocked", address);
  }
  for (const address of ["http://localhost:5173/", "http://app.localhost/", "http://127.0.0.1/", "http://10.0.2.2/",
    "http://172.16.0.1/", "http://192.168.1.1/", "http://100.64.0.1/", "http://[::1]/", "http://[fd00::1]/",
    "http://[::ffff:10.0.0.1]/", "http://0.0.0.0:3000/", "http://[::]:8080/", "http://[64:ff9b::a00:1]/"]) {
    assert.equal(openerHostClass(new URL(address).hostname), "private", address);
  }
  for (const address of ["https://example.com/", "https://8.8.8.8/", "https://[2001:db8::1]/", "https://claude.ai/",
    "https://[64:ff9b::808:808]/", "https://1.1.1.1/"]) {
    assert.equal(openerHostClass(new URL(address).hostname), "public", address);
  }
});

test("opener requests: an account's cookies never leave its own exit", async () => {
  const { openerRequestRoute } = await import("./browser-login.mjs");
  const routed = "a".repeat(24), shared = "b".repeat(24), other = "c".repeat(24);
  const hasRoute = id => id === routed;
  const signIn = "https://claude.ai/login";
  // A routed account named alone is sent through its own exit, never the shared one.
  assert.deepEqual(openerRequestRoute("/new", { url: signIn, account: routed }, hasRoute), { route: routed, account: routed });
  assert.deepEqual(openerRequestRoute("/new", { url: "https://claude.ai/", account: routed }, hasRoute), { route: routed, account: routed });
  assert.deepEqual(openerRequestRoute("/login-open", { url: signIn, account: routed, login: "d".repeat(24) }, hasRoute), { route: routed, account: routed });
  // An account without an exit keeps the shared exit.
  assert.deepEqual(openerRequestRoute("/new", { url: signIn, account: shared }, hasRoute), { route: undefined, account: shared });
  // A link of an account with its own exit never falls back to the shared browser.
  assert.throws(() => openerRequestRoute("/new", { url: "http://localhost:3000/", account: routed }, hasRoute), /outside its own exit/);
  // The claimed route and account must agree.
  assert.throws(() => openerRequestRoute("/new", { url: signIn, route: routed, account: other }, hasRoute), /does not match/);
  // On an account exit only public https links open.
  assert.deepEqual(openerRequestRoute("/new", { url: "https://example.com/", route: routed }, hasRoute), { route: routed, account: undefined });
  for (const url of ["http://example.com/", "https://10.0.0.1/", "https://localhost/", "about:blank"]) {
    assert.throws(() => openerRequestRoute("/new", { url, route: routed }, hasRoute), /account exit/, url);
  }
  // Link-local is refused everywhere, including the shared browser.
  assert.throws(() => openerRequestRoute("/new", { url: "http://169.254.169.254/" }, hasRoute), /not allowed/);
  assert.throws(() => openerRequestRoute("/new", { url: "http://[fe80::1]/" }, hasRoute), /not allowed/);
  // The shared browser still opens local development servers and blank tabs.
  assert.deepEqual(openerRequestRoute("/new", { url: "http://localhost:5173/" }, hasRoute), { route: undefined, account: undefined });
  assert.deepEqual(openerRequestRoute("/new", { url: "http://0.0.0.0:3000/" }, hasRoute), { route: undefined, account: undefined });
  assert.throws(() => openerRequestRoute("/new", { url: "https://0.0.0.0/", route: routed }, hasRoute), /account exit/);
  assert.deepEqual(openerRequestRoute("/new", { url: "about:blank" }, hasRoute), { route: undefined, account: undefined });
  assert.deepEqual(openerRequestRoute("/login-finish", { login: "d".repeat(24) }, hasRoute), { route: undefined, account: undefined });
});

test("opener requests: the window that opens belongs to the account the request names", async () => {
  const { openerRequestRoute } = await import("./browser-login.mjs");
  const work = "b".repeat(24), plain = "c".repeat(24), gone = "d".repeat(24), login = "e".repeat(24);
  const hasRoute = id => id === work;
  const link = "https://example.invalid/work?q=fictional";
  // A work link that arrives without its account's route, as from an opener
  // that followed a stale marker, opens nowhere instead of in the shared browser.
  for (const path of ["/new"]) {
    assert.throws(() => openerRequestRoute(path, { url: link, account: work }, hasRoute), /outside its own exit/);
    assert.throws(() => openerRequestRoute(path, { url: "about:blank", account: work }, hasRoute), /outside its own exit/);
  }
  // A route opens a window on that exit only while the exit exists.
  for (const path of ["/new", "/login-open"]) {
    assert.throws(() => openerRequestRoute(path, { url: link, route: gone, login }, hasRoute), /no account exit/);
    assert.throws(() => openerRequestRoute(path, { url: link, route: gone, account: gone, login }, hasRoute), /no account exit/);
  }
  // The existing check stays: a route and an account that disagree.
  assert.throws(() => openerRequestRoute("/new", { url: link, route: work, account: plain }, hasRoute), /does not match/);
  assert.throws(() => openerRequestRoute("/login-open", { url: link, route: work, account: gone, login }, hasRoute), /does not match/);
  // The work desktop's own handoff.
  assert.deepEqual(openerRequestRoute("/new", { url: link, route: work, account: work }, hasRoute), { route: work, account: work });
  // Its sign-in, with or without the route, stays on its exit.
  const signIn = "https://claude.ai/oauth/authorize?state=fictional";
  assert.deepEqual(openerRequestRoute("/login-open", { url: signIn, route: work, account: work, login }, hasRoute), { route: work, account: work });
  assert.deepEqual(openerRequestRoute("/login-open", { url: signIn, account: work, login }, hasRoute), { route: work, account: work });
  // Finishing a login closes its window; an exit removed meanwhile does not block that.
  assert.deepEqual(openerRequestRoute("/login-finish", { route: gone, account: gone, login }, hasRoute), { route: gone, account: gone });
  // The ordinary desktop, an account without its own exit, a blank page and
  // documentation keep opening in the shared browser.
  assert.deepEqual(openerRequestRoute("/new", { url: link }, hasRoute), { route: undefined, account: undefined });
  assert.deepEqual(openerRequestRoute("/new", { url: link, account: plain }, hasRoute), { route: undefined, account: plain });
  assert.deepEqual(openerRequestRoute("/login-open", { url: signIn, login }, hasRoute), { route: undefined, account: undefined });
  assert.deepEqual(openerRequestRoute("/new", { url: "about:blank" }, hasRoute), { route: undefined, account: undefined });
  const docs = "https://code.claude.com/docs/en/overview";
  assert.deepEqual(openerRequestRoute("/new", { url: docs }, hasRoute), { route: undefined, account: undefined });
  assert.deepEqual(openerRequestRoute("/new", { url: docs, route: work, account: work }, hasRoute), { route: work, account: work });
});
