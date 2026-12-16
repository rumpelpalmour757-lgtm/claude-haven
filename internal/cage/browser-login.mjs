import net from "node:net";
import http from "node:http";
import { chmodSync, lstatSync, readdirSync, rmSync, watch } from "node:fs";
import { join } from "node:path";

const official = new Set(["claude.ai", "claude.com", "console.anthropic.com", "platform.claude.com", "platform.anthropic.com"]);
export function isClaudeSignIn(address, explicitLogin = false) {
  let url;
  try { url = new URL(address); } catch { return false; }
  if (url.protocol !== "https:" || url.username || url.password || url.port) return false;
  if (official.has(url.hostname)) return /^\/(?:cai\/)?(?:login|auth|oauth|sso|sso-callback|magic-link|desktop\/(?:authorize|callback)|api\/auth)(?:\/|$)/.test(url.pathname);
  const provider = (url.hostname === "api.workos.com" && url.pathname.startsWith("/sso/")) ||
    (url.hostname === "accounts.google.com" && /^\/o\/oauth2\//.test(url.pathname));
  if (!provider || explicitLogin) return provider;
  const redirects = url.searchParams.getAll("redirect_uri");
  if (redirects.length !== 1) return false;
  try {
    const callback = new URL(redirects[0]);
    return callback.protocol === "https:" && !callback.username && !callback.password &&
      !callback.port && official.has(callback.hostname);
  } catch { return false; }
}

// Classify a URL host as written by the WHATWG parser (IPv4 already in
// dotted form, IPv6 in brackets). "blocked" hosts are never opened for a
// desktop: link-local and the known cloud metadata addresses. "private" hosts
// are loopback, the unspecified address and private networks: the shared
// browser may still open them (a development server inside the guest), an
// account's exit may not.
function ipv4Class(text) {
  const parts = text.split(".");
  if (parts.length !== 4 || parts.some(p => !/^\d{1,3}$/.test(p) || Number(p) > 255)) return "";
  const [a, b, c, d] = parts.map(Number);
  // 0.0.0.0 reaches this guest's own listeners, like localhost. Other 0/8
  // addresses, link-local and the Alibaba Cloud metadata address are blocked.
  if (a === 0 && b === 0 && c === 0 && d === 0) return "private";
  if (a === 0 || (a === 169 && b === 254) || text === "100.100.100.200") return "blocked";
  if (a === 10 || a === 127 || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168) ||
      (a === 100 && b >= 64 && b <= 127)) return "private";
  return "public";
}

function ipv6Class(text) {
  let groups;
  if (text.includes("::")) {
    const [head, tail] = text.split("::");
    const left = head ? head.split(":") : [];
    const right = tail ? tail.split(":") : [];
    groups = [...left, ...Array(8 - left.length - right.length).fill("0"), ...right];
  } else {
    groups = text.split(":");
  }
  if (groups.length !== 8 || groups.some(g => !/^[0-9a-f]{1,4}$/.test(g))) return "blocked";
  const words = groups.map(g => parseInt(g, 16));
  const embedded = () => ipv4Class([words[6] >> 8, words[6] & 255, words[7] >> 8, words[7] & 255].join("."));
  if (words.every(w => w === 0)) return "private"; // [::] reaches local listeners
  if (words.slice(0, 7).every(w => w === 0) && words[7] === 1) return "private";
  if ((words[0] & 0xffc0) === 0xfe80) return "blocked";
  // AWS's IPv6 instance metadata address sits inside the private fc00::/7.
  if (words[0] === 0xfd00 && words[1] === 0xec2 && words.slice(2, 7).every(w => w === 0) && words[7] === 0x254) return "blocked";
  if ((words[0] & 0xfe00) === 0xfc00) return "private";
  // IPv4-mapped (::ffff:a.b.c.d), IPv4-compatible (::a.b.c.d) and NAT64
  // (64:ff9b::a.b.c.d) forms carry an IPv4 address the browser may still reach.
  if (words.slice(0, 5).every(w => w === 0) && (words[5] === 0xffff || words[5] === 0)) return embedded();
  if (words[0] === 0x64 && words[1] === 0xff9b && words.slice(2, 6).every(w => w === 0)) return embedded();
  return "public";
}

export function openerHostClass(hostname) {
  const host = String(hostname).toLowerCase().replace(/\.$/, "");
  if (!host) return "blocked";
  if (host.startsWith("[") && host.endsWith("]")) return ipv6Class(host.slice(1, -1));
  const v4 = ipv4Class(host);
  if (v4) return v4;
  if (host === "metadata" || host === "metadata.google.internal") return "blocked";
  if (host === "localhost" || host.endsWith(".localhost")) return "private";
  return "public";
}

// Decide the exit of a request on the desktop opener socket. Every desktop
// process runs as the same Linux user, so the socket cannot tell which
// account asked; the request still cannot load an account's sign-in cookies
// on any exit other than that account's own, and cannot open a link-local
// address. hasRoute(id) reports whether an account has a dedicated exit.
export function openerRequestRoute(path, input, hasRoute) {
  const address = typeof input.url === "string" ? input.url : "";
  let url;
  if (address && address !== "about:blank") {
    url = new URL(address);
    if (openerHostClass(url.hostname) === "blocked") throw new Error("opener host not allowed");
  }
  let { route, account } = input;
  if (route && account && route !== account) throw new Error("opener route does not match account");
  const accountHome = account && (address === "https://claude.ai" || address === "https://claude.ai/");
  const usesAccount = path === "/login-open" || (path === "/new" && (accountHome || isClaudeSignIn(address)));
  if (account && !route && usesAccount && hasRoute(account)) route = account;
  if (route && (path === "/new" || path === "/login-open")) {
    if (!url || url.protocol !== "https:" || openerHostClass(url.hostname) !== "public") {
      throw new Error("opener URL not allowed on an account exit");
    }
  }
  // The window that opens has to belong to the account the request names.
  // A route opens a window on that account's exit, so the exit must exist.
  // Without a route the link would open in the shared browser, which never
  // shows a link of an account that has an exit of its own.
  if (path === "/new" || path === "/login-open") {
    if (route && !hasRoute(route)) throw new Error("opener route has no account exit");
    if (account && !route && hasRoute(account)) throw new Error("opener account link outside its own exit");
  }
  return { route, account };
}

const ACCOUNT_ID = /^[a-f0-9]{24}$/;

// Decide a request on one of the opener sockets. Every account's processes
// run as the same Linux user, so a request cannot say which account sent it.
// The socket it arrives on does: accounts/<id>/open.sock is reachable only
// by processes carrying that account's own group (its confined terminals and
// its Desktop), and a route or account named in the request has to be that
// one. The shared socket serves programs outside every account and takes no
// account claim at all. An account with its own exit opens every page on
// that exit, never on the shared one; a blank tab carries nothing.
export function accountOpenerRequest(path, input, socketAccount, hasRoute) {
  const claims = ["route", "account"].filter(key => input[key] !== undefined);
  if (socketAccount === undefined) {
    if (claims.length) throw new Error("opener account claim on the shared socket");
    return openerRequestRoute(path, input, hasRoute);
  }
  if (typeof socketAccount !== "string" || !ACCOUNT_ID.test(socketAccount)) throw new Error("opener socket account invalid");
  if (claims.some(key => input[key] !== socketAccount)) throw new Error("opener request names another account");
  let { route } = input;
  const opens = path === "/new" || path === "/login-open";
  if (!route && opens && input.url !== "about:blank" && hasRoute(socketAccount)) route = socketAccount;
  return openerRequestRoute(path, { ...input, route }, hasRoute);
}

// Serve an opener socket in each account folder under `dir` that root made
// for an account (see account-confine.py and the Desktop launchers). The
// folder's group decides who may connect; the socket only has to allow the
// group. A folder that goes away closes its socket; one whose socket was
// removed gets a new one. handler(req, res, account) answers each request.
export function serveAccountOpeners(dir, handler, { interval = 2000, configure } = {}) {
  const servers = new Map();
  const close = id => {
    const entry = servers.get(id);
    servers.delete(id);
    entry?.server.close();
  };
  const scan = () => {
    let names;
    try { names = readdirSync(dir); } catch { names = []; }
    const wanted = new Set(names.filter(name => ACCOUNT_ID.test(name)));
    for (const id of [...servers.keys()]) {
      let present = false;
      try { present = wanted.has(id) && lstatSync(servers.get(id).path).isSocket(); } catch {}
      if (!present && servers.get(id).listening) close(id);
    }
    for (const id of wanted) {
      if (servers.has(id)) continue;
      const folder = join(dir, id);
      try { if (!lstatSync(folder).isDirectory()) continue; } catch { continue; }
      const path = join(folder, "open.sock");
      const server = http.createServer((req, res) => handler(req, res, id));
      configure?.(server);
      const entry = { server, path, listening: false };
      servers.set(id, entry);
      server.on("error", () => { if (servers.get(id) === entry) servers.delete(id); server.close(); });
      try { rmSync(path, { force: true }); } catch {}
      server.listen(path, () => {
        try {
          chmodSync(path, 0o660);
          entry.listening = true;
        } catch {
          close(id);
        }
      });
    }
  };
  let watcher;
  try {
    watcher = watch(dir, () => scan());
    watcher.on("error", () => {});
  } catch {}
  const timer = setInterval(scan, interval);
  timer.unref();
  scan();
  return {
    scan,
    accounts: () => [...servers].filter(([, entry]) => entry.listening).map(([id]) => id).sort(),
    close() {
      clearInterval(timer);
      watcher?.close();
      for (const id of [...servers.keys()]) close(id);
    },
  };
}

// Chrome accepts TCP proxy URLs. The only upstream of this loopback listener
// is the selected account's Unix socket; the relay resolves every name there.
async function accountProxy(route) {
  if (!/^[a-f0-9]{24}$/.test(route)) throw new Error("账号出口无效");
  const sockets = new Set();
  const server = net.createServer(client => {
    const remote = net.connect({ path: `/run/account-routes/${route}/browser.sock` });
    for (const [socket, peer] of [[client, remote], [remote, client]]) {
      sockets.add(socket);
      socket.on("error", () => socket.destroy());
      socket.on("close", () => { sockets.delete(socket); peer.destroy(); });
    }
    client.pipe(remote).pipe(client);
  });
  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  return {
    options: { proxyServer: "socks5://127.0.0.1:" + server.address().port, proxyBypassList: "<-loopback>" },
    close() { server.close(); for (const socket of sockets) socket.destroy(); },
  };
}

const cdpMethodPattern = /\b(Target|Page|Browser|Storage|Runtime|Emulation|Input|Network|Extensions|Security|DOM)\.([A-Za-z][A-Za-z0-9]*)\b/g;

// Rewrite fixed CDP Domain.method tokens so diagnostic host redaction keeps
// the exact failing protocol method instead of collapsing it to "[host]".
export function formatCDPDiagnostic(error) {
  const message = String(error?.message || error || "unknown error");
  return message.replace(cdpMethodPattern, "$1/$2");
}

// A login controls only its own targets. Even in a regular profile, redirects
// and popup URLs must never expose codes or state to the controller.
export class LoginBrowser {
  constructor(cdp, cookies, { commandTimeout = 12000, navigateTimeout = 30000, navigateWait = 3000 } = {}) {
    this.cookies = cookies;
    this.cdp = cdp;
    this.commandTimeout = commandTimeout;
    this.navigateTimeout = navigateTimeout;
    this.navigateWait = navigateWait;
    this.logins = new Map();
    this.contexts = new Map();
    this.targets = new Map();
    this.accountProfiles = new Map();
  }

  tab(raw, previous) {
    const entry = this.targets.get(raw.targetId) || this.targets.get(raw.openerId) || this.contexts.get(raw.browserContextId);
    if (!entry && !previous?.login) return raw;
    if (entry && raw.targetId) {
      this.targets.set(raw.targetId, entry);
      entry.targets.add(raw.targetId);
    }
    if (entry?.external) return { ...raw, routeScoped: true };
    let origin = "about:blank";
    let resumeAuthorization = false;
    try {
      const url = new URL(raw.url);
      if (["https:", "http:"].includes(url.protocol)) origin = url.origin;
      resumeAuthorization = Boolean(entry?.authorization && entry.authorization.targetId === raw.targetId &&
        ["https://claude.ai", "https://claude.com"].includes(origin) &&
        /^\/(?:cai\/)?(?:new\/?)?$/.test(url.pathname));
    } catch {}
    return { ...raw, login: true, resumeAuthorization, incognito: entry?.private ?? previous?.incognito, url: origin, title: "账号授权" };
  }

  async open(login, address, activate, { private: privateLogin = true, route, account, external = false } = {}) {
    if (typeof login !== "string" || !/^[a-f0-9-]{16,64}$/.test(login)) throw new Error("登录任务无效");
    const url = new URL(address);
    if (url.protocol !== "https:" || url.username || url.password || url.port ||
        !(external && route || official.has(url.hostname) || isClaudeSignIn(address, true))) throw new Error("仅可打开官方登录地址");
    // Reuse the regular browser for the default route. A bound account can
    // restore only the selected account's cookies.
    const key = account || route;
    if (key && !/^[a-f0-9]{24}$/.test(key)) throw new Error("授权账号无效");
    if (route && !/^[a-f0-9]{24}$/.test(route)) throw new Error("账号出口无效");
    let stage = "finish-previous";
    let profile, proxy, createdProfile = false;
    const profileKey = key ? (route || "shared") + ":" + key : "";
    try {
      await this.finish(login);
      profile = !privateLogin && profileKey ? this.accountProfiles.get(profileKey) : undefined;
      if (!profile && (privateLogin || profileKey)) {
        if (route) {
          stage = "account-proxy";
          proxy = await accountProxy(route);
        }
        stage = "create-context";
        const { browserContextId } = await this.cdp("Target.createBrowserContext", { disposeOnDetach: true, ...proxy?.options }, undefined, this.commandTimeout);
        profile = { browserContextId, proxy, users: 0 };
        createdProfile = true;
        if (!privateLogin && key) {
          stage = "load-cookies";
          const cookies = await this.cookies.load(key);
          if (cookies.length) await this.cdp("Storage.setCookies", { browserContextId, cookies }, undefined, this.commandTimeout);
        }
        if (!privateLogin && profileKey) this.accountProfiles.set(profileKey, profile);
      }
      if (profile) profile.users++;
      const entry = { login, key, profileKey, external, private: privateLogin, profile, targets: new Set() };
      this.logins.set(login, entry);
      if (privateLogin) this.contexts.set(profile.browserContextId, entry);
      if (!external) {
        entry.expiry = setTimeout(() => this.finish(login).catch(() => {}), 15 * 60_000);
        entry.expiry.unref();
      }
      const context = profile ? { browserContextId: profile.browserContextId } : {};
      stage = "create-target";
      const { targetId } = await this.cdp("Target.createTarget", { ...context, url: "about:blank", newWindow: true }, undefined, this.commandTimeout);
      // Keep the original request only in this live browser session. The host
      // receives a button state and never receives the OAuth query string.
      if (!external && official.has(url.hostname) && /^\/(?:cai\/)?oauth\/authorize\/?$/.test(url.pathname) && url.search) {
        entry.authorization = { url: url.href, targetId };
      }
      entry.targets.add(targetId);
      this.targets.set(targetId, entry);
      stage = "activate-target";
      const sessionId = await activate({ targetId, ...context, type: "page", url: url.href });
      stage = "navigate";
      await this.navigate(url.href, sessionId);
      return { id: targetId, incognito: privateLogin };
    } catch (error) {
      console.error(`Login browser open failed (stage=${stage}): ${formatCDPDiagnostic(error)}`);
      if (this.logins.has(login)) {
        await this.finish(login).catch(() => {});
      } else if (createdProfile && profile) {
        if (!privateLogin && profileKey && this.accountProfiles.get(profileKey) === profile) {
          this.accountProfiles.delete(profileKey);
        }
        await this.cdp("Target.disposeBrowserContext", { browserContextId: profile.browserContextId }).catch(() => {});
        proxy?.close();
      } else {
        proxy?.close();
      }
      throw new Error("授权页面未能打开");
    }
  }

  async navigate(url, sessionId) {
    // Page.navigate waits for response headers/commit, which on a slow proxy
    // can exceed a short command timeout. Once the prepared tab is active and
    // navigation has been dispatched, wait briefly for immediate CDP errors
    // without destroying the tab if the remote server is still responding.
    const navigation = Promise.resolve(this.cdp("Page.navigate", { url }, sessionId, this.navigateTimeout));
    let deferred = false;
    let waitTimer, result;
    try {
      result = await Promise.race([
        navigation,
        new Promise(resolve => {
          waitTimer = setTimeout(() => {
            deferred = true;
            resolve();
          }, this.navigateWait);
        }),
      ]);
    } finally {
      clearTimeout(waitTimer);
    }
    if (deferred) {
      void navigation.catch(error => {
        console.error(`Login browser navigation failed after handoff (stage=navigate): ${formatCDPDiagnostic(error)}`);
      });
    }
    return result;
  }

  async resumeAuthorization(id, session) {
    const request = this.targets.get(id)?.authorization;
    if (!request || request.targetId !== id) throw new Error("授权页面已关闭");
    const result = await this.navigate(request.url, await session(id));
    if (result?.errorText) throw new Error("授权页面未能打开");
  }

  async targetClosed(id) {
    const entry = this.targets.get(id);
    if (!entry) return;
    this.targets.delete(id);
    entry.targets.delete(id);
    if (!entry.targets.size) await this.finish(entry.login);
  }

  async finish(login) {
    const entry = this.logins.get(login);
    if (!entry) return;
    this.logins.delete(login);
    clearTimeout(entry.expiry);
    const profile = entry.profile;
    const dispose = profile && --profile.users === 0;
    if (dispose) {
      this.contexts.delete(profile.browserContextId);
      this.accountProfiles.delete(entry.profileKey);
    }
    for (const id of entry.targets) this.targets.delete(id);
    try {
      if (profile && !entry.private) {
        const {cookies} = await this.cdp("Storage.getCookies", {browserContextId:profile.browserContextId});
        await this.cookies.save(entry.key,cookies.filter(cookie=>!cookie.partitionKeyOpaque).map(cookie=>{
          const {size,session,partitionKeyOpaque,...params} = cookie;
          if (session) delete params.expires;
          if (!cookie.domain.startsWith(".")) {
            // Setting only a domain can widen a host-only cookie to subdomains.
            params.url = (cookie.secure ? "https://" : "http://") + cookie.domain + "/";
            delete params.domain;
          }
          return params;
        }));
      }
    } finally {
      if (dispose) {
        try { await this.cdp("Target.disposeBrowserContext", {browserContextId:profile.browserContextId}); }
        finally { profile.proxy?.close(); }
      } else await Promise.all([...entry.targets].map(targetId=>this.cdp("Target.closeTarget", {targetId}).catch(()=>{})));
    }
  }

  async shutdown() {
    for (const login of [...this.logins.keys()]) await this.finish(login);
  }
}
