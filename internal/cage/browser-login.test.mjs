import assert from "node:assert/strict";
import test from "node:test";
import net from "node:net";
import { once } from "node:events";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { AccountLoginCookies } from "./browser-cookies.mjs";
import { LoginBrowser, formatCDPDiagnostic, isClaudeSignIn, routeProxy } from "./browser-login.mjs";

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
    if (method === "Target.disposeBrowserContext") { closed.push(params.browserContextId); return { frameId: "frame-1" }; }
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
      if (action==="Storage.setCookies") { contexts.set(params.browserContextId,params.cookies.map(c => ({secure:false,httpOnly:false,session:!c.expires,expires:c.expires ?? -1,...c, domain:c.domain || new URL(c.url).hostname}))); return { frameId: "frame-1" }; }
      if (action==="Target.disposeBrowserContext") { contexts.delete(params.browserContextId); return { frameId: "frame-1" }; }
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
    return { frameId: "frame-1" };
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

test("wave5: account/external context popup without opener is claimed and redacted", async () => {
  const browser = new LoginBrowser(async (method) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx-account" };
    if (method === "Target.createTarget") return { targetId: "tab-1" };
    return { frameId: "frame-1" };
  }, { load: async () => [], save: async () => {} });
  const account = "a".repeat(24);
  await browser.open("b".repeat(24), "https://claude.ai/login", async () => "sid", { private: false, account });
  const popup = browser.tab({ targetId: "popup", browserContextId: "ctx-account", url: "https://claude.ai/oauth/callback?code=secret", title: "x" });
  assert.equal(popup.login, true);
  assert.equal(popup.url, "https://claude.ai");
  assert.equal(JSON.stringify(popup).includes("secret"), false);
});

test("wave6: popup during finish and external-opener popup stay redacted", async () => {
  let releaseCookies; const gate = new Promise(r => releaseCookies = r);
  let ctx = 0, tab = 0;
  const browser = new LoginBrowser(async (method) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx-" + (++ctx) };
    if (method === "Target.createTarget") return { targetId: "tab-" + (++tab) };
    if (method === "Storage.getCookies") { await gate; return { cookies: [] }; }
    return { frameId: "frame-1" };
  }, { load: async () => [], save: async () => {} });
  const account = "a".repeat(24);
  await browser.open("b".repeat(24), "https://claude.ai/login", async () => "sid", { private: false, account });
  const finishing = browser.finish("b".repeat(24));
  const popup = browser.tab({ targetId: "popup", browserContextId: "ctx-1", url: "https://claude.ai/oauth/callback?code=secret", title: "x" });
  assert.equal(JSON.stringify(popup).includes("secret"), false);
  releaseCookies(); await finishing;
  // external opener in shared context must not expose callback when a login shares it
  await browser.open("c".repeat(24), "https://example.com/", async () => "sid", { private: false, account, route: account, external: true });
  await browser.open("d".repeat(24), "https://claude.ai/login", async () => "sid", { private: false, account, route: account });
  const extTab = [...browser.targets.entries()].find(([,e])=>e.external)[0];
  const ctxId = [...browser.contexts.keys()][0];
  const popup2 = browser.tab({ targetId: "popup2", openerId: extTab, browserContextId: ctxId, url: "https://claude.ai/oauth/callback?code=secret2", title: "x" });
  assert.equal(JSON.stringify(popup2).includes("secret2"), false);
  await browser.finish("c".repeat(24)); await browser.finish("d".repeat(24));
});

test("wave7: shared-context finish, concurrent finish, dispose failure keep redaction", async () => {
  let ctx=0, tab=0, disposeFails=false;
  const browser=new LoginBrowser(async(method)=>{
    if(method==="Target.createBrowserContext")return{browserContextId:"ctx-"+(++ctx)};
    if(method==="Target.createTarget")return{targetId:"tab-"+(++tab)};
    if(method==="Storage.getCookies")return{cookies:[]};
    if(method==="Target.disposeBrowserContext"&&disposeFails)throw new Error("dispose fail");
    return{frameId:"frame-1"};
  },{load:async()=>[],save:async()=>{}});
  const account="a".repeat(24);
  await browser.open("e".repeat(24),"https://example.com/",async()=>"sid",{private:false,account,route:account,external:true});
  await browser.open("f".repeat(24),"https://claude.ai/login",async()=>"sid",{private:false,account,route:account});
  const ctxId=[...browser.contexts.keys()][0];
  await browser.finish("f".repeat(24));
  const late=browser.tab({targetId:"late",browserContextId:ctxId,url:"https://claude.ai/oauth/callback?code=SECRET7",title:"x"});
  assert.equal(JSON.stringify(late).includes("SECRET7"),false);
  const prev=browser.tab({targetId:"late2",browserContextId:ctxId,url:"https://claude.ai/oauth/callback?code=SECRET8",title:"x"},{login:true});
  assert.equal(JSON.stringify(prev).includes("SECRET8"),false);
  await browser.finish("e".repeat(24));
  disposeFails=true;
  await browser.open("1".repeat(24),"https://claude.ai/login",async()=>"sid",{private:false,account:"b".repeat(24)});
  const ctx2=[...browser.contexts.keys()][0];
  await assert.rejects(()=>browser.finish("1".repeat(24)));
  const orphanPopup=browser.tab({targetId:"late3",browserContextId:ctx2,url:"https://claude.ai/oauth/callback?code=SECRET9",title:"x"});
  assert.equal(JSON.stringify(orphanPopup).includes("SECRET9"),false);
});

test("wave8: tombstone eviction protects active, open dispose failure orphans, private prune malformed", async () => {
  const { PrivateBrowser } = await import("./browser-private.mjs");
  let ctx=0, tab=0, disposeFails=false, loadFails=false;
  const browser=new LoginBrowser(async(method)=>{
    if(method==="Target.createBrowserContext")return{browserContextId:"ctx-8-"+(++ctx)};
    if(method==="Target.createTarget")return{targetId:"tab-8-"+(++tab)};
    if(method==="Storage.getCookies")return{cookies:[]};
    if(method==="Target.disposeBrowserContext"&&disposeFails)throw new Error("dispose fail");
    return{frameId:"frame-1"};
  },{load:async()=>{if(loadFails)throw new Error("load fail");return[];},save:async()=>{}});
  // active tombstone must survive eviction pressure
  browser.finishingContexts.set("ctx-active",{count:1,expires:Infinity});
  for(let i=0;i<600;i++)browser.finishingContexts.set("ctx-old-"+i,{count:0,expires:Date.now()-1000});
  // trigger eviction path via a real finish
  const account="c".repeat(24);
  await browser.open("2".repeat(24),"https://example.com/",async()=>"sid",{private:false,account,route:account,external:true});
  await browser.open("3".repeat(24),"https://claude.ai/login",async()=>"sid",{private:false,account,route:account});
  await browser.finish("3".repeat(24));
  assert.equal(browser.finishingContexts.has("ctx-active"),true);
  await browser.finish("2".repeat(24));
  // open early failure + dispose failure leaves orphan + tombstone
  loadFails=true; disposeFails=true;
  await assert.rejects(()=>browser.open("4".repeat(24),"https://claude.ai/login",async()=>"sid",{private:false,account:"d".repeat(24)}));
  assert.ok(browser.orphanProfiles.size>=1);
  const orphanCtx=[...browser.orphanProfiles.keys()].at(-1);
  const popup=browser.tab({targetId:"late8",browserContextId:orphanCtx,url:"https://claude.ai/oauth/callback?code=SECRET8W",title:"x"});
  assert.equal(JSON.stringify(popup).includes("SECRET8W"),false);
  // private prune: malformed snapshot must not dispose live context; dispose failure clears
  let disposed=0;
  const priv=new PrivateBrowser(async(method)=>{
    if(method==="Target.getTargets")return{targetInfos:[{}]};
    if(method==="Target.disposeBrowserContext"){disposed++;throw new Error("no");}
    return{frameId:"frame-1"};
  },"/tmp");
  priv.context="priv-ctx";
  await priv.prune();
  assert.equal(disposed,0); assert.equal(priv.context,"priv-ctx");
});

test("wave9: private prune missing context id, dispose failure retains, tombstone cap", async () => {
  const { PrivateBrowser } = await import("./browser-private.mjs");
  let disposed=0, failDispose=true, infos=[{type:"page",targetId:"live1"}];
  const priv=new PrivateBrowser(async(method)=>{
    if(method==="Target.getTargets")return{targetInfos:infos};
    if(method==="Target.disposeBrowserContext"){disposed++;if(failDispose)throw new Error("no");return{frameId:"frame-1"};}
    return{frameId:"frame-1"};
  },"/tmp");
  priv.context="priv9";
  await priv.prune();
  assert.equal(disposed,1,"missing browserContextId is default context, dispose attempted");
  infos=[];
  await priv.prune();
  assert.equal(priv.context,"priv9","dispose failure retains context for retry");
  failDispose=false;
  await priv.prune();
  assert.equal(priv.context,"");
  // tombstone cap: 600 unexpired idle + finish must stay <=512, active kept
  let ctx=0,tab=0;
  const browser=new LoginBrowser(async(method)=>{
    if(method==="Target.createBrowserContext")return{browserContextId:"ctx9-"+(++ctx)};
    if(method==="Target.createTarget")return{targetId:"tab9-"+(++tab)};
    if(method==="Storage.getCookies")return{cookies:[]};
    return{frameId:"frame-1"};
  },{load:async()=>[],save:async()=>{}});
  browser.finishingContexts.set("ctx9-active",{count:1,expires:Infinity});
  for(let i=0;i<600;i++)browser.finishingContexts.set("ctx9-old-"+i,{count:0,expires:Date.now()+600000});
  await browser.open("5".repeat(24),"https://claude.ai/login",async()=>"sid",{private:false,account:"e".repeat(24)});
  await browser.finish("5".repeat(24));
  assert.ok(browser.finishingContexts.size<=512,`size ${browser.finishingContexts.size}`);
  assert.equal(browser.finishingContexts.has("ctx9-active"),true);
});

test("wave10: private prune default-context page, wedge recovery, tombstone hard cap", async () => {
  const { PrivateBrowser } = await import("./browser-private.mjs");
  // Ordinary page without browserContextId (default context) must not block dispose.
  let disposed = 0;
  const priv = new PrivateBrowser(async (method) => {
    if (method === "Target.getTargets") return { targetInfos: [{ type: "page", targetId: "normal1" }, { type: "page", targetId: "normal2", browserContextId: "" }] };
    if (method === "Target.disposeBrowserContext") { disposed++; return { frameId: "frame-1" }; }
    return { frameId: "frame-1" };
  }, "/tmp");
  priv.context = "priv10";
  await priv.prune();
  assert.equal(disposed, 1); assert.equal(priv.context, "");
  // Wave21: a leftover service worker no longer blocks dispose; keeping
  // the context would carry cookies/storage into the next private session.
  const priv2 = new PrivateBrowser(async (method) => {
    if (method === "Target.getTargets") return { targetInfos: [{ type: "service_worker", targetId: "sw1", browserContextId: "priv10b" }] };
    if (method === "Target.disposeBrowserContext") { disposed++; return { frameId: "frame-1" }; }
    return { frameId: "frame-1" };
  }, "/tmp");
  priv2.context = "priv10b";
  await priv2.prune();
  assert.equal(priv2.context, "");
  // Permanent dispose failure must not wedge forever: after bounded retries context clears.
  const priv3 = new PrivateBrowser(async (method) => {
    if (method === "Target.getTargets") return { targetInfos: [] };
    if (method === "Target.disposeBrowserContext") throw new Error("context does not exist");
    return { frameId: "frame-1" };
  }, "/tmp");
  priv3.context = "priv10c";
  for (let i = 0; i < 5; i++) await priv3.prune();
  assert.equal(priv3.context, "", "permanent dispose failure must self-heal");
  // Tombstone hard cap covers active entries under failure flood.
  let ctx = 0;
  const browser = new LoginBrowser(async (method) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "flood-" + (++ctx) };
    if (method === "Storage.setCookies") throw new Error("inject fail");
    if (method === "Target.disposeBrowserContext") throw new Error("dispose fail");
    return { frameId: "frame-1" };
  }, { load: async () => [{ name: "a", value: "b", domain: "example.com" }], save: async () => {} });
  for (let i = 0; i < 600; i++) {
    await browser.open(String(i).padStart(24, "0"), "https://claude.ai/login", async () => "sid", { private: false, account: "f".repeat(24) }).catch(() => {});
  }
  assert.ok(browser.finishingContexts.size <= 512, `finishingContexts ${browser.finishingContexts.size} exceeds cap`);
});

test("wave11: login save failure retained, shutdown waits in-flight finish, tombstone rebuilt after eviction", async () => {
  const account = "c".repeat(24);
  let releaseSave; const saveGate = new Promise(r => { releaseSave = r; });
  const browser = new LoginBrowser(async (method) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx-save" };
    if (method === "Target.createTarget") return { targetId: "tab-save" };
    if (method === "Storage.getCookies") return { cookies: [] };
    if (method === "Target.disposeBrowserContext") throw new Error("dispose fail");
    return { frameId: "frame-1" };
  }, { load: async () => [], save: async () => { await saveGate; const e = new Error("ENOSPC /tmp/x"); e.code = "ENOSPC"; throw e; } });
  await browser.open(account, "https://claude.ai/login", async () => "sid", { private: false, account });
  const finishing = browser.finish(account).catch(e => e);
  // Evict the in-flight tombstone with a flood, then let save fail.
  for (let i = 0; i < 600; i++) browser.finishingContexts.set("flood-" + i, { count: 1, expires: Infinity });
  browser.capFinishingContexts("flood-599");
  let shutdownDone = false;
  const shutting = browser.shutdown().then(r => { shutdownDone = true; return r; });
  await new Promise(r => setTimeout(r, 20));
  assert.equal(shutdownDone, false, "shutdown must wait in-flight finish");
  releaseSave();
  const err = await finishing;
  assert.ok(err instanceof Error);
  const summary = await shutting;
  assert.ok(summary.failures.length >= 1);
  assert.ok(browser.cookieSaveErrors?.get(account)?.includes("磁盘"), "save error retained by account key");
  assert.equal(browser.cookieSaveErrorCodes?.get(account), "ENOSPC");
  assert.ok(browser.finishingContexts.has("ctx-save"), "tombstone rebuilt after eviction+dispose failure");
  const popup = browser.tab({ targetId: "late", browserContextId: "ctx-save", url: "https://claude.ai/oauth/callback?code=SECRET" });
  assert.ok(!popup.url.includes("SECRET"));
});

test("wave12: login tab adopt veto still redacts; foreign route rejected", async () => {
  const account = "d".repeat(24);
  const browser = new LoginBrowser(async (method) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx12" };
    if (method === "Target.createTarget") return { targetId: "tab12" };
    return { frameId: "frame-1" };
  }, { load: async () => [], save: async () => {} });
  await browser.open(account, "https://claude.ai/login", async () => "sid", { private: false, account });
  browser.ownership.claim("victim", "profile:a");
  const out = browser.tab({ targetId: "victim", browserContextId: "ctx12", url: "https://claude.ai/oauth/callback?code=SECRET", type: "page" });
  assert.ok(!out.url.includes("SECRET"), out.url);
  await assert.rejects(browser.open("e".repeat(24), "https://example.com/", async () => "sid", { private: false, external: true, route: "a".repeat(24), account: "b".repeat(24) }));
});

async function proxyPair(t) {
  const dir = await mkdtemp(join(tmpdir(), "route-"));
  const path = process.platform === "win32" ? "\\\\.\\pipe\\haven-" + dir.split("\\").at(-1) : join(dir, "p");
  const upstream = net.createServer();
  t.after(async () => {
    upstream.close();
    await rm(dir, { recursive: true, force: true });
  });
  upstream.listen(path);
  await once(upstream, "listening");
  const proxy = await routeProxy("prof-" + "a".repeat(24), { socketPath: path });
  t.after(() => proxy.close());
  const accepted = once(proxy.server, "connection");
  const connected = once(upstream, "connection");
  const client = net.connect(proxy.server.address().port, "127.0.0.1");
  const [[local], [relay]] = await Promise.all([accepted, connected]);
  t.after(() => { client.destroy(); relay.destroy(); });
  return { client, local, relay };
}

// Wait for each fragment to cross the bridge before sending the next one.
async function transfer(from, to, bytes) {
  const received = once(to, "data");
  from.write(Buffer.from(bytes));
  const [chunk] = await received;
  assert.deepEqual(chunk, Buffer.from(bytes));
}

test("wave14 routeProxy reaps a 1-byte stall with a connected relay", { timeout: 5000 }, async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const { client, local, relay } = await proxyPair(t);
  await transfer(client, relay, [5]);
  t.mock.timers.tick(30_001);
  assert.ok(local.destroyed);
});

async function requestTunnel(client, relay) {
  await transfer(client, relay, [5, 1, 0]);
  await transfer(relay, client, [5, 0]);
  await transfer(client, relay, [5, 1, 0, 1, 192, 0, 2, 1, 1, 187]);
}

for (const [name, reply] of [
  ["partial", [5, 0, 0, 1, 0, 0, 0, 0, 0]],
  ["unsuccessful", [5, 1, 0, 1, 0, 0, 0, 0, 0, 0]],
]) {
  test(`routeProxy still times out on ${name} connect replies`, { timeout: 5000 }, async (t) => {
    t.mock.timers.enable({ apis: ["setTimeout"] });
    const { client, local, relay } = await proxyPair(t);
    await requestTunnel(client, relay);
    await transfer(relay, client, reply);
    t.mock.timers.tick(30_001);
    assert.ok(local.destroyed);
  });
}

test("routeProxy keeps established tunnels alive after a quiet period", { timeout: 5000 }, async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const { client, local, relay } = await proxyPair(t);
  await requestTunnel(client, relay);
  await transfer(relay, client, [5, 0, 0, 1]);
  await transfer(relay, client, [0, 0, 0, 0, 0, 0]);
  t.mock.timers.tick(30_001);
  assert.equal(local.destroyed, false, "handshake timeout closed an established tunnel");
  await transfer(client, relay, [17]);
  t.mock.timers.tick(30_001);
  assert.equal(local.destroyed, false, "application traffic rearmed the handshake timer");
  await transfer(relay, client, [18]);
});

test("failed shared login close retries only its failed tab on the next open", { timeout: 5000 }, async () => {
  const closingPopup = Promise.withResolvers();
  const releasePopup = Promise.withResolvers();
  const account = "a".repeat(24);
  const closed = [], disposed = [];
  let tabs = 0, contexts = 0;
  const browser = new LoginBrowser(async (method, params) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx-" + ++contexts };
    if (method === "Target.createTarget") return { targetId: "tab-" + ++tabs };
    if (method === "Storage.getCookies") return { cookies: [] };
    if (method === "Target.closeTarget") {
      closed.push(params.targetId);
      if (params.targetId === "popup") {
        closingPopup.resolve();
        await releasePopup.promise;
      }
      return { success: closed.length !== 1 };
    }
    if (method === "Target.disposeBrowserContext") disposed.push(params.browserContextId);
    return { frameId: "frame" };
  }, { load: async () => [], save: async () => {} });
  const open = (id) => browser.open(id.repeat(24), "https://claude.ai/login", async () => "sid", { private: false, account });
  const a = await open("1");
  const b = await open("2");
  browser.tab({ targetId: "popup", openerId: a.id, browserContextId: "ctx-1", url: "about:blank" });
  const finished = assert.rejects(browser.finish("1".repeat(24)), /closeTarget/);
  await closingPopup.promise;
  // Another open can trigger orphan cleanup while the popup is still closing.
  await browser.retryOrphans();
  releasePopup.resolve();
  await finished;
  await open("3");
  assert.deepEqual(disposed, [], "another login still owns this context");
  assert.deepEqual(closed, [a.id, "popup", a.id]);
  assert.equal(contexts, 1);
  assert.equal(browser.targets.get(b.id).login, "2".repeat(24));
  await browser.finish("2".repeat(24));
  await browser.finish("3".repeat(24));
  await browser.retryOrphans();
  assert.deepEqual(disposed, ["ctx-1"]);
  assert.deepEqual(closed, [a.id, "popup", a.id, b.id]);
});

test("closed tabs and retired shared contexts leave no stale close retries", async () => {
  const closed = [], disposed = [];
  let tabs = 0;
  const browser = new LoginBrowser(async (method, params) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "shared" };
    if (method === "Target.createTarget") return { targetId: "tab-" + ++tabs };
    if (method === "Storage.getCookies") return { cookies: [] };
    if (method === "Target.closeTarget") { closed.push(params.targetId); throw new Error("close failed"); }
    if (method === "Target.disposeBrowserContext") disposed.push(params.browserContextId);
    return { frameId: "frame" };
  }, { load: async () => [], save: async () => {} });
  const open = (id) => browser.open(id.repeat(24), "https://claude.ai/login", async () => "sid", { private: false, account: "a".repeat(24) });
  const a = await open("1");
  const b = await open("2");
  await open("3");
  await assert.rejects(browser.finish("1".repeat(24)), /close failed/);
  await browser.targetClosed(a.id);
  await browser.retryOrphans();
  assert.deepEqual(disposed, []);
  await assert.rejects(browser.finish("2".repeat(24)), /close failed/);
  await browser.finish("3".repeat(24));
  await browser.retryOrphans();
  assert.deepEqual(closed, [a.id, b.id]);
  assert.deepEqual(disposed, ["shared"]);
});

test("wave18: private finish does not delete shared account profile registry", async () => {
  let seq = 0;
  const browser = new LoginBrowser(async (method, params) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx-" + (++seq) };
    if (method === "Target.createTarget") return { targetId: "tab-" + seq + "-" + Math.random() };
    if (method === "Storage.getCookies") return { cookies: [] };
    return { frameId: "frame-1" };
  }, { load: async () => [], save: async () => {} });
  const account = "f".repeat(24);
  await browser.open(account, "https://claude.ai/login", async () => "sid", { private: false, account });
  const shared = [...browser.accountProfiles.values()][0];
  assert.ok(shared);
  const priv = "1".repeat(24);
  await browser.open(priv, "https://claude.ai/login", async () => "sid", { private: true, account });
  await browser.finish(priv);
  assert.equal([...browser.accountProfiles.values()][0], shared, "shared registry must survive private finish");
  await browser.finish(account);
});

test("wave19: private unknown snapshot never discards live context; concurrent prune coalesces", async () => {
  const { PrivateBrowser } = await import("./browser-private.mjs");
  let mode = "fail";
  let disposed = 0;
  const priv = new PrivateBrowser(async (method) => {
    if (method === "Target.getTargets") {
      if (mode === "fail") throw new Error("cdp down");
      if (mode === "malformed") return { targetInfos: [{}] };
      return { targetInfos: [] };
    }
    if (method === "Target.disposeBrowserContext") { disposed++; throw new Error("dispose fail"); }
    return { frameId: "frame-1" };
  }, "/tmp");
  priv.context = "priv19";
  priv.targetIds.add("live19");
  for (let i = 0; i < 4; i++) await priv.prune();
  assert.equal(priv.context, "priv19", "getTargets failures discarded a live private context");
  mode = "malformed";
  for (let i = 0; i < 4; i++) await priv.prune();
  assert.equal(priv.context, "priv19", "malformed snapshots discarded a live private context");
  assert.equal(disposed, 0);
  // Confirmed-empty + dispose failure: concurrent prunes are one attempt,
  // not three strikes from a single /close.
  priv.targetIds.clear();
  mode = "empty";
  await Promise.all([priv.prune(), priv.prune(), priv.prune()]);
  assert.equal(disposed, 1, `concurrent prune burned ${disposed} dispose attempts`);
  assert.equal(priv.context, "priv19");
});

test("wave19: login open waits for finish chains started while waiting", async () => {
  let ctx = 0, tab = 0;
  const browser = new LoginBrowser(async (method) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx19-" + (++ctx) };
    if (method === "Target.createTarget") return { targetId: "tab19-" + (++tab) };
    if (method === "Storage.getCookies") return { cookies: [] };
    return { frameId: "frame-1" };
  }, { load: async () => [], save: async () => {} });
  const account = "a".repeat(24);
  const key = "shared:" + account;
  browser.finishChains = new Map();
  let secondDone = false;
  // First chain resolves, and while open waits on it a second finish for
  // the same profileKey starts (targetClosed/expiry path).
  browser.finishChains.set(key, new Promise((resolve) => setTimeout(() => {
    browser.finishChains.set(key, new Promise((r2) => setTimeout(() => { secondDone = true; r2(); }, 30)));
    resolve();
  }, 10)));
  await browser.open("9".repeat(24), "https://claude.ai/login", async () => "sid", { private: false, account });
  assert.equal(secondDone, true, "open proceeded before the later finish chain settled");
  await browser.finish("9".repeat(24));
});

test("wave32: login jar rejects malformed cookies and keeps last good jar", async () => {
  const dir = await mkdtemp(join(tmpdir(), "nc-wave32-login-"));
  try {
    const store = new AccountLoginCookies(join(dir, "c"));
    const key = "a".repeat(24);
    await store.save(key, [{ name: "good", value: "1", url: "https://example.com/", path: "/", secure: true }]);
    let contexts = 0;
    const browser = new LoginBrowser(async (method, params) => {
      if (method === "Target.createBrowserContext") return { browserContextId: String(++contexts) };
      if (method === "Target.createTarget") return { targetId: "tab-" + params.browserContextId };
      if (method === "Storage.getCookies") return { cookies: [
        { name: "__Host-x", value: "v", domain: ".example.com", path: "/nested", secure: false,
          sameSite: "None", expires: "tomorrow", evil: { nested: 1 } }] };
      if (method === "Target.disposeBrowserContext") return { frameId: "frame-1" };
      return { frameId: "frame-1" };
    }, store);
    await browser.open(key, "https://claude.ai/oauth/authorize", async () => "sid", { private: false, account: key });
    await assert.rejects(browser.finish(key), /malformed|保存失败/);
    assert.deepEqual((await store.load(key)).map((c) => c.name), ["good"], "malformed cookie poisoned login jar");
  } finally { await rm(dir, { recursive: true, force: true }); }
});

test("wave32: bad key does not quarantine jars; loose permissions are tightened", async () => {
  const { chmod, mkdir, stat, writeFile, readdir } = await import("node:fs/promises");
  const dir = await mkdtemp(join(tmpdir(), "nc-wave32-key-"));
  try {
    const jarDir = join(dir, "c");
    const store = new AccountLoginCookies(jarDir);
    const key = "b".repeat(24);
    await store.save(key, [{ name: "good", value: "1", url: "https://example.com/", path: "/", secure: true }]);
    await chmod(jarDir, 0o755); await chmod(join(jarDir, ".key"), 0o644);
    await writeFile(join(jarDir, ".key"), Buffer.alloc(5)); // torn key
    await assert.rejects(store.load(key), /key|密钥/i);
    const names = await readdir(jarDir);
    assert.ok(names.includes(key), "jar was quarantined for a key error");
    assert.ok(!names.some((n) => n.includes(".corrupt-")), "jar quarantined as corrupt");
    assert.equal((await stat(jarDir)).mode & 0o777, 0o700, "directory mode not tightened");
  } finally { await rm(dir, { recursive: true, force: true }); }
});

test("wave44: login shutdown deadline returns summary; unknown-context orphan self-heals", async () => {
  const account = "e".repeat(24);
  let releaseSave; const saveGate = new Promise(r => { releaseSave = r; });
  const browser = new LoginBrowser(async (method, params) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx-hang" };
    if (method === "Target.createTarget") return { targetId: "tab-hang" };
    if (method === "Storage.getCookies") return { cookies: [] };
    if (method === "Target.disposeBrowserContext") throw new Error(`Failed to find context with id ${params.browserContextId}`);
    return { frameId: "frame-1" };
  }, { load: async () => [], save: async () => { await saveGate; } }, { shutdownTimeoutMs: 100 });
  await browser.open(account, "https://claude.ai/login", async () => "sid", { private: false, account });
  const summary = await Promise.race([
    browser.shutdown(),
    new Promise((_, rej) => setTimeout(() => rej(new Error("login summary never returned")), 1500)),
  ]);
  assert.ok(summary.failures.some(f => /timed out|超时/.test(f.error)), JSON.stringify(summary));
  releaseSave();
  await new Promise(r => setTimeout(r, 50));
  assert.equal(browser.orphanProfiles.size, 0, "unknown-context login orphan retained");
});

test("wave45: login open rollback unknown-context self-heals, no orphan/tombstone", async () => {
  const account = "f".repeat(24);
  const browser = new LoginBrowser(async (method, params) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx-gone" };
    if (method === "Target.createTarget") return { targetId: "tab-gone" };
    if (method === "Target.disposeBrowserContext") throw new Error(`Failed to find context with id ${params.browserContextId}`);
    return { frameId: "frame-1" };
  }, { load: async () => { throw new Error("load failed (simulated)"); }, save: async () => {} });
  await assert.rejects(browser.open(account, "https://claude.ai/login", async () => "sid", { private: false, account }), /未能打开/);
  assert.equal(browser.orphanProfiles.size, 0, "dead context registered as login orphan");
  assert.equal(browser.finishingContexts.has("ctx-gone"), false, "dead context tombstoned forever");
});

test("wave45: login shutdown orphan dispose bounded by deadline", async () => {
  const browser = new LoginBrowser(async (method) => {
    if (method === "Target.disposeBrowserContext") return new Promise(() => {});
    return { frameId: "frame-1" };
  }, { load: async () => [], save: async () => {} }, { shutdownTimeoutMs: 80 });
  browser.orphanProfiles.set("ctx-orphan-1", { browserContextId: "ctx-orphan-1", contextToken: null, proxy: null });
  browser.orphanProfiles.set("ctx-orphan-2", { browserContextId: "ctx-orphan-2", contextToken: null, proxy: null });
  const summary = await Promise.race([
    browser.shutdown(),
    new Promise((_, rej) => setTimeout(() => rej(new Error("login orphan shutdown never returned")), 1500)),
  ]);
  assert.ok(summary.failures.some((f) => f.id === "ctx-orphan-1"), JSON.stringify(summary));
  assert.ok(summary.failures.some((f) => f.id === "ctx-orphan-2"), JSON.stringify(summary));
});

test("wave46: login dispose malformed void reply is not success (rollback/finish/shutdown orphan)", async () => {
  const account = "e".repeat(24);
  // Rollback: load fails, dispose replies undefined -> orphan + tombstone.
  {
    const browser = new LoginBrowser(async (method) => {
      if (method === "Target.createBrowserContext") return { browserContextId: "ctx-malformed" };
      if (method === "Target.createTarget") return { targetId: "tab-malformed" };
      if (method === "Target.disposeBrowserContext") return undefined;
      return { frameId: "frame-1" };
    }, { load: async () => { throw new Error("load failed (simulated)"); }, save: async () => {} });
    await assert.rejects(browser.open(account, "https://claude.ai/login", async () => "sid", { private: false, account }), /未能打开/);
    assert.equal(browser.orphanProfiles.size, 1, "malformed rollback dispose not registered as orphan");
    assert.equal(browser.finishingContexts.has("ctx-malformed"), true, "malformed rollback dispose not tombstoned");
  }
  // Finish: dispose replies {success:false} -> finish rejects, orphan kept.
  {
    const browser = new LoginBrowser(async (method, params) => {
      if (method === "Target.createBrowserContext") return { browserContextId: "ctx-finish" };
      if (method === "Target.createTarget") return { targetId: "tab-finish" };
      if (method === "Storage.getCookies") return { cookies: [] };
      if (method === "Target.disposeBrowserContext") return { success: false };
      return { frameId: "frame-1" };
    }, { load: async () => [], save: async () => {} });
    await browser.open(account, "https://claude.ai/login", async () => "sid", { private: false, account });
    await assert.rejects(browser.finish(account), /malformed/);
    assert.equal(browser.orphanProfiles.size, 1, "malformed finish dispose not kept as orphan");
  }
  // Shutdown orphan: malformed reply -> failure, orphan retained.
  {
    const browser = new LoginBrowser(async (method) => {
      if (method === "Target.disposeBrowserContext") return { success: false };
      return { frameId: "frame-1" };
    }, { load: async () => [], save: async () => {} });
    browser.orphanProfiles.set("ctx-shutdown", { browserContextId: "ctx-shutdown", contextToken: null, proxy: null });
    const summary = await browser.shutdown();
    assert.ok(summary.failures.some((f) => f.id === "ctx-shutdown"), JSON.stringify(summary));
    assert.equal(browser.orphanProfiles.has("ctx-shutdown"), true, "malformed shutdown dispose dropped orphan");
  }
});

test("wave46: login shutdown is idempotent, second call keeps failure summary", async () => {
  const account = "d".repeat(24);
  const browser = new LoginBrowser(async (method) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx-idem" };
    if (method === "Target.createTarget") return { targetId: "tab-idem" };
    if (method === "Storage.getCookies") return { cookies: [] };
    if (method === "Target.disposeBrowserContext") return { frameId: "frame-1" };
    return { frameId: "frame-1" };
  }, { load: async () => [], save: async () => { throw new Error("save boom"); } });
  await browser.open(account, "https://claude.ai/login", async () => "sid", { private: false, account });
  const first = await browser.shutdown();
  assert.ok(first.failures.length, JSON.stringify(first));
  const second = await browser.shutdown();
  assert.deepEqual(second.failures, first.failures, "second login shutdown washed failures clean");
});

test("wave48: login shutdown waits in-flight open, open does not succeed after shutdown begins", async () => {
  const account = "a".repeat(24);
  let releaseContext;
  const gate = new Promise((resolve) => { releaseContext = resolve; });
  const disposed = [];
  const browser = new LoginBrowser(async (method, params) => {
    if (method === "Target.createBrowserContext") { await gate; return { browserContextId: "ctx-inflight" }; }
    if (method === "Target.createTarget") return { targetId: "tab-inflight" };
    if (method === "Target.disposeBrowserContext") { disposed.push(params.browserContextId); return { frameId: "frame-1" }; }
    return { frameId: "frame-1" };
  }, { load: async () => [], save: async () => {} });
  const opening = browser.open(account, "https://claude.ai/login", async () => "sid", { private: false, account });
  const openingRejected = assert.rejects(opening, /未能打开/);
  await new Promise((resolve) => setTimeout(resolve, 10));
  let shutdownSettled = false;
  const shutting = browser.shutdown().then((summary) => { shutdownSettled = true; return summary; });
  await new Promise((resolve) => setTimeout(resolve, 30));
  assert.equal(shutdownSettled, false, "shutdown returned clean while open still in flight");
  releaseContext();
  await openingRejected;
  const summary = await shutting;
  assert.equal(browser.logins.size, 0);
  assert.deepEqual(disposed, ["ctx-inflight"], "aborted open context not disposed");
  assert.equal(summary.failures.length, 0, JSON.stringify(summary));
});

test("wave48: login navigate errorText is not reported as open success", async () => {
  const account = "b".repeat(24);
  const disposed = [];
  const browser = new LoginBrowser(async (method, params) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx-naverr" };
    if (method === "Target.createTarget") return { targetId: "tab-naverr" };
    if (method === "Page.navigate") return { frameId: "f1", errorText: "net::ERR_NAME_NOT_RESOLVED" };
    if (method === "Storage.getCookies") return { cookies: [] };
    if (method === "Target.disposeBrowserContext") { disposed.push(params.browserContextId); return { frameId: "frame-1" }; }
    return { frameId: "frame-1" };
  }, { load: async () => [], save: async () => {} });
  await assert.rejects(browser.open(account, "https://claude.ai/login", async () => "sid", { private: false, account }), /未能打开/);
  assert.equal(browser.logins.size, 0, "login entry retained after navigate errorText");
  assert.deepEqual(disposed, ["ctx-naverr"]);
});

test("wave48: login orphan cap drop is counted and reported in shutdown summary", async () => {
  const account = "c".repeat(24);
  const browser = new LoginBrowser(async (method) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx-dropped" };
    if (method === "Target.disposeBrowserContext") throw new Error("dispose failed (simulated)");
    return { frameId: "frame-1" };
  }, { load: async () => { throw new Error("load failed (simulated)"); }, save: async () => {} });
  for (let i = 0; i < 64; i++) browser.orphanProfiles.set("ctx-cap-" + i, { browserContextId: "ctx-cap-" + i, contextToken: null, proxy: null });
  await assert.rejects(browser.open(account, "https://claude.ai/login", async () => "sid", { private: false, account, route: account }), /未能打开/);
  assert.equal(browser.droppedOrphans, 1, "cap-dropped login orphan not counted");
  const summary = await browser.shutdown();
  assert.ok(summary.failures.some((f) => /dropped/.test(f.error)), "dropped orphan washed clean in summary: " + JSON.stringify(summary.failures.slice(-2)));
});

test("wave48: login open retries retained orphan contexts", async () => {
  const account = "d".repeat(24);
  const disposed = [];
  const browser = new LoginBrowser(async (method, params) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx-new" };
    if (method === "Target.createTarget") return { targetId: "tab-new" };
    if (method === "Target.disposeBrowserContext") { disposed.push(params.browserContextId); return { frameId: "frame-1" }; }
    if (method === "Storage.getCookies") return { cookies: [] };
    return { frameId: "frame-1" };
  }, { load: async () => [], save: async () => {} });
  browser.orphanProfiles.set("ctx-old", { browserContextId: "ctx-old", contextToken: null, proxy: null });
  await browser.open(account, "https://claude.ai/login", async () => "sid", { private: false, account });
  assert.equal(browser.orphanProfiles.has("ctx-old"), false, "retained login orphan never retried on open");
  assert.ok(disposed.includes("ctx-old"));
  await browser.finish(account);
});

test("wave49: login orphan retry cools down after failure, new orphan still tried", async () => {
  let disposeCalls = 0;
  const browser = new LoginBrowser(async (method) => {
    if (method === "Target.disposeBrowserContext") { disposeCalls++; throw new Error("dispose failed (simulated)"); }
    return { frameId: "frame-1" };
  }, { load: async () => [], save: async () => {} });
  browser.orphanProfiles.set("ctx-stuck", { browserContextId: "ctx-stuck", contextToken: null, proxy: null });
  await browser.retryOrphans();
  await browser.retryOrphans();
  assert.equal(disposeCalls, 1, "failing login orphan re-fired on every retry/open");
  browser.orphanProfiles.set("ctx-fresh", { browserContextId: "ctx-fresh", contextToken: null, proxy: null });
  await browser.retryOrphans();
  assert.equal(disposeCalls, 2, "fresh login orphan not tried during other's cooldown");
});

test("wave49: login download/malformed navigate reply fails open, not blank success", async () => {
  for (const reply of [{ frameId: "f", isDownload: true }, {}, { frameId: 123 }]) {
    const account = "e".repeat(24);
    const browser = new LoginBrowser(async (method) => {
      if (method === "Target.createBrowserContext") return { browserContextId: "ctx-nav" };
      if (method === "Target.createTarget") return { targetId: "tab-nav" };
      if (method === "Page.navigate") return reply;
      if (method === "Storage.getCookies") return { cookies: [] };
      return { frameId: "frame-1" };
    }, { load: async () => [], save: async () => {} });
    await assert.rejects(
      browser.open(account, "https://claude.ai/login", async () => "sid", { private: false, account }),
      /未能打开/, "navigate reply " + JSON.stringify(reply) + " reported success");
  }
});

test("wave51: login shutdown does not finish clean under an in-flight resumeAuthorization", async () => {
  const navigations = [], disposed = [];
  const browser = new LoginBrowser(async (method, params) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx-resume" };
    if (method === "Target.createTarget") return { targetId: "tab-1" };
    if (method === "Page.navigate") { navigations.push(params.url); return { frameId: "frame-1" }; }
    if (method === "Storage.getCookies") return { cookies: [] };
    if (method === "Target.disposeBrowserContext") { disposed.push(params.browserContextId); return { frameId: "frame-1" }; }
    return { frameId: "frame-1" };
  }, { load: async () => [], save: async () => {} });
  const account = "a".repeat(24);
  await browser.open(account, "https://claude.com/cai/oauth/authorize?state=fixture",
    async () => "original", { private: false, account });
  let releaseSession;
  const gate = new Promise((resolve) => { releaseSession = resolve; });
  const resuming = browser.resumeAuthorization("tab-1", async () => { await gate; return "original"; });
  const resumeRejected = assert.rejects(resuming, /已关闭|正在退出/);
  await new Promise((resolve) => setTimeout(resolve, 10));
  let shutdownSettled = false;
  const shutting = browser.shutdown().then((summary) => { shutdownSettled = true; return summary; });
  await new Promise((resolve) => setTimeout(resolve, 30));
  assert.equal(shutdownSettled, false, "shutdown returned clean while resume still in flight");
  assert.deepEqual(disposed, [], "context disposed under in-flight resume");
  releaseSession();
  await resumeRejected;
  assert.equal(navigations.length, 1, "resume navigated after shutdown began");
  const summary = await shutting;
  assert.equal(summary.failures.length, 0, JSON.stringify(summary));
  assert.deepEqual(disposed, ["ctx-resume"]);
});

test("wave51: login finish waits an in-flight resumeAuthorization before saving/disposing", async () => {
  const navigations = [], disposed = [];
  const browser = new LoginBrowser(async (method, params) => {
    if (method === "Target.createBrowserContext") return { browserContextId: "ctx-resume2" };
    if (method === "Target.createTarget") return { targetId: "tab-2" };
    if (method === "Page.navigate") { navigations.push(params.url); return { frameId: "frame-1" }; }
    if (method === "Storage.getCookies") return { cookies: [] };
    if (method === "Target.disposeBrowserContext") { disposed.push(params.browserContextId); return { frameId: "frame-1" }; }
    return { frameId: "frame-1" };
  }, { load: async () => [], save: async () => {} });
  const account = "b".repeat(24);
  await browser.open(account, "https://claude.com/cai/oauth/authorize?state=fixture",
    async () => "original", { private: false, account });
  let releaseSession;
  const gate = new Promise((resolve) => { releaseSession = resolve; });
  const resuming = browser.resumeAuthorization("tab-2", async () => { await gate; return "original"; });
  const resumeRejected = assert.rejects(resuming, /已关闭|正在退出/);
  await new Promise((resolve) => setTimeout(resolve, 10));
  let finishSettled = false;
  const finishing = browser.finish(account).then(() => { finishSettled = true; });
  await new Promise((resolve) => setTimeout(resolve, 30));
  assert.equal(finishSettled, false, "finish completed under in-flight resume");
  assert.deepEqual(disposed, [], "context disposed under in-flight resume");
  releaseSession();
  await resumeRejected;
  assert.equal(navigations.length, 1, "resume navigated after finish began");
  await finishing;
  assert.deepEqual(disposed, ["ctx-resume2"]);
});
