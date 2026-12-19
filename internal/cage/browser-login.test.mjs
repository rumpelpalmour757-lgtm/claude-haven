import assert from "node:assert/strict";
import test from "node:test";
import { spawnSync } from "node:child_process";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { AccountLoginCookies } from "./browser-cookies.mjs";
import { LoginBrowser, browserPolicy, formatCDPDiagnostic, isClaudeSignIn, publicBrowserLink } from "./browser-login.mjs";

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

function slowLogin(t, slowSession = "opening") {
  const account = "a".repeat(24);
  const events = [];
  let release, reject;
  const gate = new Promise((resolve, fail) => { release = resolve; reject = fail; });
  const watchdog = setTimeout(release, 3000);
  t.after(() => { clearTimeout(watchdog); release(); });
  const browser = new LoginBrowser(async (method, params, session) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx" };
    if (method === "Target.createTarget") return { targetId: "tab" };
    if (method === "Page.navigate") {
      if (session === slowSession) {
        await gate;
        events.push("committed");
      }
      return { frameId: "frame" };
    }
    if (method === "Storage.getCookies") { events.push("read"); return { cookies: [] }; }
    if (method === "Target.disposeBrowserContext") events.push("disposed");
    return {};
  }, { load: async () => [], save: async () => { events.push("saved"); } }, { navigateWait: 5 });
  const open = () => browser.open(account, "https://claude.ai/oauth/authorize?state=fixture",
    async () => "opening", { private: false, account });
  return { browser, account, open, events, release, reject };
}

test("finish waits for the handed-off login before saving and closes exactly once", async t => {
  const { browser, account, open, events, release } = slowLogin(t);
  await open();
  const finishing = browser.finish(account);
  let early = false;
  const duplicate = browser.finish(account).then(() => { early = true; });
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(events, []);
  assert.equal(early, false);
  release();
  await Promise.all([finishing, duplicate]);
  assert.deepEqual(events, ["committed", "read", "saved", "disposed"]);
  assert.equal(browser.logins.size, 0);
});

test("shutdown waits for handed-off authorization resumption", async t => {
  const { browser, open, events, release } = slowLogin(t, "resuming");
  await open();
  await browser.resumeAuthorization("tab", async () => "resuming");
  const closing = browser.shutdown();
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(events, []);
  release();
  await closing;
  assert.deepEqual(events, ["committed", "read", "saved", "disposed"]);
  await assert.rejects(open(), /退出/);
});

test("a failed navigation cannot overwrite a saved login with an incomplete snapshot", async t => {
  const { browser, account, open, events, reject } = slowLogin(t);
  await open();
  const finishing = browser.finish(account);
  reject(new Error("Browser command timed out: Page.navigate"));
  await finishing;
  assert.deepEqual(events, ["disposed"]);
});

test("finish during activation never opens the stale page or disposes it twice", async () => {
  const account = "b".repeat(24);
  const commands = [];
  const browser = new LoginBrowser(async method => {
    commands.push(method);
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx" };
    if (method === "Target.createTarget") return { targetId: "tab" };
    return { frameId: "frame" };
  });
  await assert.rejects(browser.open(account, "https://claude.ai/login", async () => {
    await browser.finish(account);
    return "stale";
  }), /未能打开/);
  assert.ok(!commands.includes("Page.navigate"));
  assert.equal(commands.filter(command => command === "Target.disposeBrowserContext").length, 1);
});

test("finishing during reattachment cancels authorization before dispatch", async t => {
  const { browser, account, open, events } = slowLogin(t, "resuming");
  await open();
  await assert.rejects(browser.resumeAuthorization("tab", async () => {
    await browser.finish(account);
    return "resuming";
  }), /关闭/);
  assert.deepEqual(events, ["read", "saved", "disposed"]);
});

test("a stuck navigation cannot hold shutdown or replace the last saved login", async t => {
  const { browser, open, events, release } = slowLogin(t);
  await open();
  browser.navigationDrainMs = 25;
  await assert.rejects(browser.shutdown(), /超时/);
  assert.deepEqual(events, ["disposed"]);
  release();
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(events, ["disposed", "committed"]);
});

test("shutdown serializes two saves to the same account and drains after a failure", async () => {
  const account = "a".repeat(24);
  let counter = 0, active = 0, peak = 0, saves = 0, disposed = 0;
  const browser = new LoginBrowser(async method => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx" };
    if (method === "Target.createTarget") return { targetId: "tab" + ++counter };
    if (method === "Storage.getCookies") return { cookies: [] };
    if (method === "Target.disposeBrowserContext") disposed++;
    return { frameId: "frame" };
  }, { load: async () => [], save: async () => {
    peak = Math.max(peak, ++active);
    await new Promise(resolve => setImmediate(resolve));
    active--;
    if (++saves === 1) throw new Error("simulated disk failure");
  } });
  for (const id of ["a", "b"]) {
    await browser.open(id.repeat(24), "https://claude.ai/login", async () => "session",
      { private: false, account });
  }
  await assert.rejects(browser.shutdown(), /simulated disk failure/);
  assert.deepEqual({ peak, saves, disposed }, { peak: 1, saves: 2, disposed: 1 });
});

test("a successful authorization retry can be saved after a failed attempt", async () => {
  const account = "c".repeat(24);
  let saves = 0;
  const browser = new LoginBrowser(async (method, params, session) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx" };
    if (method === "Target.createTarget") return { targetId: "tab" };
    if (method === "Page.navigate" && session === "failed") return { errorText: "cancelled" };
    if (method === "Storage.getCookies") return { cookies: [] };
    return { frameId: "frame" };
  }, { load: async () => [], save: async () => { saves++; } });
  await browser.open(account, "https://claude.ai/oauth/authorize?state=fixture",
    async () => "initial", { private: false, account });
  await assert.rejects(browser.resumeAuthorization("tab", async () => "failed"), /未能打开/);
  await browser.resumeAuthorization("tab", async () => "retry");
  await browser.finish(account);
  assert.equal(saves, 1);
  assert.equal(browser.finishTails.size, 0);
});

test("a late error from the initial page cannot undo a completed retry", async t => {
  const { browser, account, open, events, reject } = slowLogin(t);
  await open();
  await browser.resumeAuthorization("tab", async () => "retry");
  reject(new Error("cancelled"));
  await browser.finish(account);
  assert.deepEqual(events, ["read", "saved", "disposed"]);
});

test("a delegated guest keeps only editor and isolated sign-in tabs", () => {
  const main = browserPolicy("main"), child = browserPolicy("launcher"), legacy = browserPolicy();
  const web = { url: "https://example.org/" };
  for (const request of ["/profile-open", "/profile-list", "/profile-rotate", "/profile-delete"]) {
    assert.equal(main.allows(request, {}), false);
    assert.equal(child.allows(request, {}), false);
    assert.equal(legacy.allows(request, {}), true);
  }
  assert.equal(main.allows("/new", web), true);
  assert.equal(main.visible(web), true);
  for (const request of ["/new", "/navigate", "/settings", "/history", "/cookies", "/internal-page"])
    assert.equal(child.allows(request, web), false, request);
  assert.equal(child.allows("/new", { ...web, incognito: true }), false);
  assert.equal(child.allows("/new", { url: "https://claude.ai/oauth/authorize?state=test" }), true);
  assert.equal(child.allows("/new", { url: "https://login.tailscale.com/a/test", incognito: true }), true);
  assert.equal(child.allows("/new", { url: "https://login.tailscale.com/a/test" }), false);
  assert.equal(child.allows("/new", { url: "https://login.tailscale.com.example.org/a/test", incognito: true }), false);
  for (const path of ["/health", "/editor", "/editor-restart", "/login-open", "/login-finish", "/desktop-focus", "/desktop-update"])
    assert.equal(child.allows(path, {}), true, path);
  assert.equal(child.visible(web), false);
  assert.equal(child.visible({ url: "about:blank" }), false);
  assert.equal(child.visible({ url: "https://claude.ai", login: true }), true);
  assert.equal(child.visible({ url: "http://127.0.0.1:18080/?folder=/project" }), true);
});

test("desktop link prompts accept only simple public HTTPS links", () => {
  assert.equal(publicBrowserLink("https://example.org"), "https://example.org/");
  assert.equal(publicBrowserLink("https://docs.example.org/project/path"), "https://docs.example.org/project/path");
  for (const url of ["http://example.org/", "https://example.org/secret", "https://example.org/login",
    "https://example.org/auth", "https://example.org/u?name", "https://user@example.org", "https://example.org/#token",
    "https://example.org:8443", "https://127.0.0.1", "https://[::1]/", "https://test.local",
    "https://local", "https://login.tailscale.com/a/test", "https://claude.com/magic-link", "https://example.org/%61",
    "https://docs.lan", "https://docs.localhost", "https://example.org/" + "x".repeat(2050)])
    assert.equal(publicBrowserLink(url), "", url);
});

test("Tailscale authorization uses a separate disposable login context", async () => {
  let closed = false;
  const browser = new LoginBrowser(async (method, params) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "temporary" };
    if (method === "Target.createTarget") {
      assert.equal(params.browserContextId, "temporary");
      return { targetId: "tab" };
    }
    if (method === "Target.disposeBrowserContext") closed = true;
  });
  const id = "a".repeat(24);
  const address = "https://login.tailscale.com/c/test";
  const tab = await browser.open(id, address, async raw => {
    assert.equal(browser.tab(raw).url, "https://login.tailscale.com");
    return "session";
  }, { tailnet: true, private: true });
  assert.equal(tab.incognito, true);
  await browser.finish(id);
  assert.equal(closed, true);
  await assert.rejects(browser.open(id, address, async () => "session", { tailnet: true, private: false }));
});
