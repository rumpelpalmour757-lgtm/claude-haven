import net from "node:net";

// This allowlist mirrors validTailnetAuthURL in the workbench.
export function isTailnetSignIn(address) {
  try {
    const url = new URL(address);
    return url.origin === "https://login.tailscale.com" && !url.username && !url.password &&
      !url.hash && /^\/(a|c)\/.+/.test(url.pathname);
  } catch { return false; }
}

// Match the native relay. Never send sign-in callbacks, query strings,
// credentials, local names or IP literals to another environment.
export function publicBrowserLink(address) {
  if (typeof address !== "string" || address.length > 2048 ||
      /[^!-~]|[\\?#%@]/.test(address) || !/^https:\/\//i.test(address)) return "";
  try {
    const url = new URL(address);
    if (url.port || url.href.length > 2048 || net.isIP(url.hostname) ||
        !/^(?:[a-z0-9-]+\.)+[a-z][a-z0-9-]*$/.test(url.hostname) ||
        /\.(local|localhost|internal|lan|home|arpa)$/.test(url.hostname) ||
        /auth|callback|login|signin|token|session|activate|verify|secret|password/i.test(url.pathname) ||
        isClaudeSignIn(address, true) || isTailnetSignIn(address)) return "";
    return url.href;
  } catch { return ""; }
}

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

// Both the authenticated host and the guest opener use this policy. Only
// Windows workload controllers set an owner. A delegated guest retains the
// editor and temporary sign-in surfaces, never an ordinary browsing session.
export function browserPolicy(owner) {
  const delegated = owner === "launcher";
  const single = delegated || owner === "main";
  return {
    delegated, single,
    allows(path, input) {
      if (!single) return true;
      if (path.startsWith("/profile-")) return false;
      if (path === "/new" && (delegated || input.route || input.account)) return isClaudeSignIn(input.url) || (input.incognito === true && isTailnetSignIn(input.url));
      return !delegated || !["/navigate", "/settings", "/internal-page", "/extensions", "/history", "/cookies"].includes(path);
    },
    visible(tab) {
      return !delegated || Boolean(tab?.login || tab?.url?.startsWith("http://127.0.0.1:18080/"));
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
    this.finishTails = new Map();
    this.navigationDrainMs = 600;
    this.shuttingDown = false;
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

  async open(login, address, activate, { private: privateLogin = true, route, account, external = false, tailnet = false } = {}) {
    if (this.shuttingDown) throw new Error("浏览器正在退出");
    if (typeof login !== "string" || !/^[a-f0-9-]{16,64}$/.test(login)) throw new Error("登录任务无效");
    const url = new URL(address);
    if (url.protocol !== "https:" || url.username || url.password || url.port ||
        !(external && route || official.has(url.hostname) || isClaudeSignIn(address, true) || tailnet && privateLogin && isTailnetSignIn(address))) throw new Error("仅可打开官方登录地址");
    // Reuse the regular browser for the default route. A bound account can
    // restore only the selected account's cookies.
    const key = account || route;
    if (key && !/^[a-f0-9]{24}$/.test(key)) throw new Error("授权账号无效");
    if (route && !/^[a-f0-9]{24}$/.test(route)) throw new Error("账号出口无效");
    let stage = "finish-previous";
    let profile, proxy, registered, createdProfile = false;
    const profileKey = key ? (route || "shared") + ":" + key : "";
    try {
      await this.finish(login);
      if (this.shuttingDown) throw new Error("浏览器正在退出");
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
        if (this.shuttingDown) throw new Error("浏览器正在退出");
        if (!privateLogin && profileKey) this.accountProfiles.set(profileKey, profile);
      }
      if (profile) profile.users++;
      const entry = { login, key, profileKey, external, private: privateLogin, profile,
        targets: new Set(), navigations: new Set(), canSave: false };
      registered = entry;
      this.logins.set(login, entry);
      if (privateLogin) this.contexts.set(profile.browserContextId, entry);
      if (!external) {
        entry.expiry = setTimeout(() => this.finish(login).catch(() => {}), 15 * 60_000);
        entry.expiry.unref();
      }
      const context = profile ? { browserContextId: profile.browserContextId } : {};
      stage = "create-target";
      const { targetId } = await this.cdp("Target.createTarget", { ...context, url: "about:blank", newWindow: true }, undefined, this.commandTimeout);
      if (entry.finishing || this.logins.get(login) !== entry || this.shuttingDown) {
        await this.cdp("Target.closeTarget", { targetId }).catch(() => {});
        throw new Error("授权页面已关闭");
      }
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
      this.assertLive(entry, targetId);
      const result = await this.navigate(url.href, sessionId, entry);
      this.assertLive(entry, targetId);
      if (result?.errorText || result?.isDownload) throw new Error("授权页面未能打开");
      return { id: targetId, incognito: privateLogin };
    } catch (error) {
      console.error(`Login browser open failed (stage=${stage}): ${formatCDPDiagnostic(error)}`);
      if (registered) {
        // Never roll back a replacement login or dispose an already retired context.
        if (this.logins.get(login) === registered) await this.finish(login).catch(() => {});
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

  assertLive(entry, id) {
    if (this.shuttingDown || entry.finishing || this.logins.get(entry.login) !== entry ||
        this.targets.get(id) !== entry || !entry.targets.has(id)) throw new Error("授权页面已关闭");
  }

  async navigate(url, sessionId, entry) {
    // Page.navigate waits for response headers/commit, which on a slow proxy
    // can exceed a short command timeout. Once the prepared tab is active and
    // navigation has been dispatched, wait briefly for immediate CDP errors
    // without destroying the tab if the remote server is still responding.
    const navigation = Promise.resolve(this.cdp("Page.navigate", { url }, sessionId, this.navigateTimeout));
    if (entry) {
      // Handoff stops waiting in the UI, but does not confirm a commit.
      entry.navigations.add(navigation);
      entry.latestNavigation = navigation;
      entry.canSave = false;
      const settled = ok => {
        entry.navigations.delete(navigation);
        if (entry.latestNavigation === navigation) {
          entry.canSave = ok;
          entry.latestNavigation = null;
        }
      };
      void navigation.then(result => settled(!result?.errorText && !result?.isDownload), () => settled(false));
    }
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
    const entry = this.targets.get(id);
    const request = entry?.authorization;
    if (!request || request.targetId !== id) throw new Error("授权页面已关闭");
    this.assertLive(entry, id);
    const sessionId = await session(id);
    this.assertLive(entry, id);
    const result = await this.navigate(request.url, sessionId, entry);
    this.assertLive(entry, id);
    if (result?.errorText || result?.isDownload) throw new Error("授权页面未能打开");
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
    if (!entry.finishing) {
      // Different windows (even different routes) may use the same on-disk
      // login. Never snapshot or dispose that shared context concurrently.
      const key = entry.private ? entry : entry.key || entry;
      const prior = this.finishTails.get(key) || Promise.resolve();
      const deadline = Date.now() + this.navigationDrainMs;
      entry.finishing = prior.then(() => this.finishEntry(entry, deadline)).finally(() => {
        if (this.logins.get(login) === entry) this.logins.delete(login);
        if (this.finishTails.get(key) === tail) this.finishTails.delete(key);
      });
      const tail = entry.finishing.catch(() => {});
      this.finishTails.set(key, tail);
    }
    return entry.finishing;
  }

  async finishEntry(entry, deadline) {
    clearTimeout(entry.expiry);
    // The agent has a two-second SIGTERM budget. Reserve time for context
    // disposal, and do not overwrite a good snapshot on a stalled request.
    let timedOut = false;
    if (entry.navigations.size && entry.profile && !entry.private) {
      let timer;
      try {
        timedOut = await Promise.race([
          Promise.allSettled(entry.navigations).then(() => false),
          new Promise(resolve => { timer = setTimeout(() => resolve(true), Math.max(0, deadline - Date.now())); }),
        ]);
      } finally {
        clearTimeout(timer);
      }
    }
    const profile = entry.profile;
    const dispose = profile && --profile.users === 0;
    if (dispose) {
      this.contexts.delete(profile.browserContextId);
      if (this.accountProfiles.get(entry.profileKey) === profile) this.accountProfiles.delete(entry.profileKey);
    }
    for (const id of entry.targets) this.targets.delete(id);
    try {
      if (timedOut) throw new Error("授权页面响应超时，已保留上次登录状态");
      if (profile && !entry.private && entry.canSave) {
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
    this.shuttingDown = true;
    const results = await Promise.allSettled([...this.logins.keys()].map(login => this.finish(login)));
    const failed = results.find(result => result.status === "rejected");
    if (failed) throw failed.reason;
  }
}
