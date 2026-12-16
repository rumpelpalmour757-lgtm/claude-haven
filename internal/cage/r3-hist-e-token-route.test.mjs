// Round-3 historical reproduction, group E: reviewer lead "the token
// service on port 18500 does not go through the account exit check".
//
// The guest browser agent serves two entrances that open the account login
// browser: the token-protected control service on 127.0.0.1:18500 and the
// desktop opener socket. Only the opener socket passes the request through
// openerRequestRoute, which keeps an account's sign-in cookies on that
// account's own exit. The fixed behaviour asserted here: the 18500 entrance
// applies the same rule, so an account's cookies never load on the shared
// exit or on another account's exit.
//
// Both request handlers are taken verbatim from browser-agent.mjs and run in
// a VM context with the real LoginBrowser and openerRequestRoute. Chromium
// (CDP) and the cookie store are stand-ins that record which context got
// which account's cookies and through which exit. Accounts and cookies are
// fictitious; nothing leaves the process.
import assert from "node:assert/strict";
import test from "node:test";
import vm from "node:vm";
import { readFileSync } from "node:fs";
import { timingSafeEqual } from "node:crypto";
import { LoginBrowser, isClaudeSignIn, openerRequestRoute } from "./browser-login.mjs";

const ROUTED = "a".repeat(24); // has its own exit: /run/netns/net-<ROUTED> exists
const OTHER = "b".repeat(24); // another account
const TOKEN = "fixture-token";
const source = readFileSync(new URL("./browser-agent.mjs", import.meta.url), "utf8");

function slice(start, end) {
  const i = source.indexOf(start);
  const j = source.indexOf(end, i);
  assert.ok(i >= 0 && j > i, `browser-agent.mjs no longer contains ${start}`);
  return source.slice(i, j);
}

const entrances = {
  control: { code: slice("const server = http.createServer(", "server.keepAliveTimeout") + "\nserver;", headers: { authorization: "Bearer " + TOKEN } },
  opener: { code: slice("const openServer = http.createServer(", "openServer.requestTimeout") + "\nopenServer;", headers: {} },
};

const name = id => (id === ROUTED ? "<routed>" : id === OTHER ? "<other>" : id);

async function call(entrance, body) {
  const record = { contexts: [] };
  const cdp = async (method, params) => {
    if (method === "Target.createBrowserContext") {
      record.contexts.push({ proxy: params.proxyServer ? "account-exit" : "shared-exit", cookies: [] });
      return { browserContextId: String(record.contexts.length) };
    }
    if (method === "Storage.setCookies") {
      record.contexts[Number(params.browserContextId) - 1].cookies.push(...params.cookies.map(c => c.value));
      return {};
    }
    if (method === "Target.createTarget") return { targetId: "tab-" + params.browserContextId };
    return {};
  };
  const cookies = {
    load: async key => [{ name: "sessionKey", value: "cookie-of-" + name(key), domain: ".claude.ai", path: "/", secure: true }],
    save: async () => {},
  };
  const loginBrowser = new LoginBrowser(cdp, cookies, { commandTimeout: 1000, navigateTimeout: 200, navigateWait: 5 });
  const context = vm.createContext({
    http: { createServer: handler => handler },
    config: { token: TOKEN }, timingSafeEqual, Buffer, URL, JSON, Error, Map, Set, Promise, console,
    ready: true, shuttingDown: false, openingTargets: 0,
    mutate: fn => fn(), loginBrowser, targets: new Map(),
    activate: async () => {}, session: async () => "fixture-session", randomUUID: () => "01234567-89ab-cdef-0123-456789abcdef",
    existsSync: path => path === `/run/netns/net-${ROUTED}`,
    isClaudeSignIn, openerRequestRoute,
    classifyAuditFailure: () => ({}), events: new Set(), broadcastState: () => {}, newTab: async () => ({ id: "shared-tab" }),
  });
  const handler = vm.runInContext(entrances[entrance].code, context);
  const text = JSON.stringify(body);
  const req = {
    method: "POST", url: "/new", headers: { ...entrances[entrance].headers },
    setEncoding() {},
    async *[Symbol.asyncIterator]() { yield text; },
  };
  const reply = await new Promise(resolve => {
    const res = {
      status: 200,
      setHeader() {}, flushHeaders() {},
      writeHead(code) { this.status = code; },
      end(data) { resolve({ status: this.status, body: String(data ?? "") }); },
    };
    handler(req, res);
  });
  const profiles = [...loginBrowser.accountProfiles.keys()].map(k => k.split(":").map(name).join(":"));
  for (const profile of loginBrowser.accountProfiles.values()) profile.proxy?.close();
  return { status: reply.status, body: reply.body, profiles, contexts: record.contexts };
}

const leaks = (result, account) => result.contexts.filter(c => c.cookies.includes("cookie-of-" + name(account)));

// T1: a request names an account that has its own exit but no route.
// T2: a request names one account's exit and another account.
const cases = {
  "account with an exit, no route": { url: "https://claude.ai/", account: ROUTED },
  "route of one account, cookies of another": { url: "https://claude.ai/", route: ROUTED, account: OTHER },
};

for (const [label, body] of Object.entries(cases)) {
  test(`control (opener socket): ${label}`, async () => {
    const result = await call("opener", body);
    console.log(`opener  ${label}: http=${result.status} body=${result.body} profiles=${JSON.stringify(result.profiles)} contexts=${JSON.stringify(result.contexts)}`);
    const account = body.account;
    // The opener either refuses or keeps the cookies on the account's own exit.
    for (const c of leaks(result, account)) {
      assert.equal(c.proxy, "account-exit");
    }
    assert.ok(result.profiles.every(p => p === `${name(account)}:${name(account)}`), "opener mixed an exit and an account");
  });

  test(`18500 token service: ${label}`, async () => {
    const result = await call("control", body);
    console.log(`18500   ${label}: http=${result.status} body=${result.body} profiles=${JSON.stringify(result.profiles)} contexts=${JSON.stringify(result.contexts)}`);
    const account = body.account;
    const wrong = leaks(result, account).filter(c => c.proxy !== "account-exit");
    const mixed = result.profiles.filter(p => p !== `${name(account)}:${name(account)}`);
    assert.ok(wrong.length === 0 && mixed.length === 0,
      `REPRODUCED 18500: ${name(account)}'s cookies loaded on ${wrong.length ? "the shared exit" : "another account's exit"} (profiles ${JSON.stringify(result.profiles)})`);
  });
}

test("18500 handler applies the account exit rule (code check)", () => {
  const usesRule = entrances.control.code.includes("openerRequestRoute(");
  console.log(`18500 handler calls openerRequestRoute: ${usesRule}; opener handler calls it: ${entrances.opener.code.includes("openerRequestRoute(")}`);
  assert.ok(entrances.opener.code.includes("openerRequestRoute("), "control: opener handler changed");
  assert.ok(usesRule, "REPRODUCED 18500: the token service path does not call openerRequestRoute");
});
