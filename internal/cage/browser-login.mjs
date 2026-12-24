import net from "node:net";
import { OwnershipRegistry } from "./browser-ownership.mjs";
import { serializeCookies } from "./browser-cookies.mjs";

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

// No authentication, then a successful SOCKS5 CONNECT with an IPv4 bind address.
const relaySuccessHeader = Buffer.from([5, 0, 5, 0, 0, 1]);

// Chrome accepts TCP proxy URLs. The only upstream of this loopback listener
// is the selected account's Unix socket; the relay resolves every name there.
// Bounded: Chromium's socket pool is ~256; idle pre-greeting connections are
// reaped so local processes cannot exhaust agent FDs (2 per connection).
export async function routeProxy(route, { maxConnections = 256, firstByteTimeoutMs = 30000, idleTimeoutMs, socketPath } = {}) {
  if (!/^(prof-)?[a-f0-9]{24}$/.test(route)) throw new Error("账号出口无效");
  const sockets = new Set();
  const server = net.createServer(client => {
    const remote = net.connect({ path: socketPath || `/run/account-routes/${route}/browser.sock` });
    // account-relay.py returns a 2-byte SOCKS5 method selection, then
    // a 10-byte IPv4 CONNECT reply on success. Both can be fragmented.
    // Count only relay bytes: client traffic cannot complete the handshake.
    const reply = Buffer.alloc(2 + 10);
    let timer, received = 0;
    const arm = () => {
      clearTimeout(timer);
      timer = setTimeout(() => client.destroy(), idleTimeoutMs ?? firstByteTimeoutMs);
      timer.unref?.();
    };
    const onReply = chunk => {
      received += chunk.copy(reply, received);
      if (received < reply.length || !reply.subarray(0, relaySuccessHeader.length).equals(relaySuccessHeader)) return arm();
      clearTimeout(timer);
      client.off("data", arm);
      remote.off("data", onReply);
    };
    arm();
    client.on("data", arm);
    remote.on("data", onReply);
    for (const [socket, peer] of [[client, remote], [remote, client]]) {
      sockets.add(socket);
      socket.on("error", () => socket.destroy());
      socket.on("close", () => { clearTimeout(timer); sockets.delete(socket); peer.destroy(); });
    }
    client.pipe(remote).pipe(client);
  });
  server.maxConnections = maxConnections;
  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  return {
    options: { proxyServer: "socks5://127.0.0.1:" + server.address().port, proxyBypassList: "<-loopback>" },
    server,
    close() { server.close(); for (const socket of sockets) socket.destroy(); },
  };
}
const accountProxy = routeProxy;

const cdpMethodPattern = /\b(Target|Page|Browser|Storage|Runtime|Emulation|Input|Network|Extensions|Security|DOM)\.([A-Za-z][A-Za-z0-9]*)\b/g;

// Rewrite fixed CDP Domain.method tokens so diagnostic host redaction keeps
// the exact failing protocol method instead of collapsing it to "[host]".
// Void CDP methods resolve {} on success; a reply with no result
// (agent resolves undefined) or {success:false} is malformed, not
// proof the command landed. Profile side enforced this since wave40;
// login dispose/setCookies read it as success, dropping orphan +
// tombstone for a context that may still live with login cookies
// (wave46).
export function requireVoid(result, what) {
  if (!result || typeof result !== "object" || Array.isArray(result) || result.success === false) {
    throw new Error(`${what} response malformed`);
  }
  return result;
}

export function formatCDPDiagnostic(error) {
  const message = String(error?.message || error || "unknown error");
  return message.replace(cdpMethodPattern, "$1/$2");
}

// A login controls only its own targets. Even in a regular profile, redirects
// and popup URLs must never expose codes or state to the controller.
export class LoginBrowser {
  constructor(cdp, cookies, { commandTimeout = 12000, navigateTimeout = 30000, navigateWait = 3000, ownership, shutdownTimeoutMs = 45000 } = {}) {
    this.shutdownTimeoutMs = Number.isFinite(shutdownTimeoutMs) && shutdownTimeoutMs > 0 ? shutdownTimeoutMs : 45000;
    this.ownership = ownership || new OwnershipRegistry();
    this.cookieSaveErrors = new Map();
    this.cookieSaveErrorCodes = new Map();
    this.inflightFinishes = new Set();
    this.inflightOpens = new Set();
    this.inflightResumes = new Set();
    this.droppedOrphans = 0;
    this.cookies = cookies;
    this.cdp = cdp;
    this.commandTimeout = commandTimeout;
    this.navigateTimeout = navigateTimeout;
    this.navigateWait = navigateWait;
    this.logins = new Map();
    this.contexts = new Map();
    this.targets = new Map();
    this.accountProfiles = new Map();
    this.destroyedIds = new Map();
    this.finishingContexts = new Map(); // ctx -> {count, expires} refcounted tombstones
    this.orphanProfiles = new Map();
    this.pendingTabCloses = new Map(); // targetId -> { profile, retryAt }
    this.orphanAttemptedAt = new Map();
    this.shuttingDown = false;
  }

  // Hard cap on redaction tombstones, active entries included: a dispose
  // failure flood must not grow the map without bound. Evict expired idle
  // first, then idle by earliest expiry, then oldest active.
  capFinishingContexts(keep) {
    while (this.finishingContexts.size > 512) {
      let victim;
      for (const pass of [0, 1, 2]) {
        let bestExpiry = Infinity;
        for (const [id, t] of this.finishingContexts) {
          if (id === keep) continue;
          const idle = t.count <= 0;
          if (pass === 0 && !(idle && t.expires <= Date.now())) continue;
          if (pass === 1 && !idle) continue;
          if (pass === 1) { if (t.expires < bestExpiry) { bestExpiry = t.expires; victim = id; } continue; }
          victim = id; break;
        }
        if (victim) break;
      }
      if (!victim) break;
      this.finishingContexts.delete(victim);
    }
  }

  rememberDestroyed(id) {
    if (!id) return;
    this.destroyedIds.delete(id);
    this.destroyedIds.set(id, Date.now());
    while (this.destroyedIds.size > 512) this.destroyedIds.delete(this.destroyedIds.keys().next().value);
  }

  tab(raw, previous) {
    if (raw.targetId && this.destroyedIds.has(raw.targetId)) {
      this.rememberDestroyed(raw.targetId);
      // A destroyed login tab replayed with its previous record must stay
      // redacted: returning raw would expose the full callback URL.
      if (previous?.login) {
        let origin = "about:blank";
        try { const u = new URL(raw.url); if (["https:", "http:"].includes(u.protocol)) origin = u.origin; } catch {}
        return { ...raw, login: true, resumeAuthorization: false, incognito: previous.incognito, url: origin, title: "账号授权" };
      }
      return raw;
    }
    const openerEntry = this.targets.get(raw.openerId);
    const contextEntries = [...(this.contexts.get(raw.browserContextId) || [])].sort((x,y)=>(x.external?1:0)-(y.external?1:0));
    // An external opener must not claim a popup while a login shares the
    // context: the callback code would reach the host unredacted.
    const openerClaim = (!raw.browserContextId || !openerEntry?.profile || openerEntry?.profile?.browserContextId === raw.browserContextId) &&
      !(openerEntry?.external && contextEntries.some((x)=>!x.external)) ? openerEntry : undefined;
    const entry = this.targets.get(raw.targetId) || openerClaim || contextEntries[0];
    const finishing = raw.browserContextId && this.finishingContexts.has(raw.browserContextId);
    if (previous?.login && (!entry || entry.external)) {
      let origin = "about:blank";
      try { const u = new URL(raw.url); if (["https:", "http:"].includes(u.protocol)) origin = u.origin; } catch {}
      return { ...raw, login: true, resumeAuthorization: false, incognito: previous.incognito, url: origin, title: "账号授权" };
    }
    if (finishing && (!entry || (entry.external && !this.targets.has(raw.targetId) && raw.openerId !== [...entry.targets][0] && !entry.targets.has(raw.openerId)))) {
      let origin = "about:blank";
      try { const u = new URL(raw.url); if (["https:", "http:"].includes(u.protocol)) origin = u.origin; } catch {}
      return { ...raw, login: true, resumeAuthorization: false, url: origin, title: "账号授权" };
    }
    if (!entry && !previous?.login) return raw;
    if (entry && raw.targetId && !this.ownership.adopt(raw.targetId, "login:" + (entry.profileKey || entry.login), { stealFrom: ["agent:normal"] })) {
      // Foreign-owned tab: never claim; redact if it looks like a callback.
      { let origin="about:blank"; try { const u=new URL(raw.url); if (["https:","http:"].includes(u.protocol)) origin=u.origin; } catch {} return { ...raw, login:true, resumeAuthorization:false, url:origin, title:"账号授权" }; }
    }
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

  open(login, address, activate, options = {}) {
    // Register synchronously (wave48): shutdown only waited finishes
    // and registered logins, so an open still creating its context
    // raced Browser.close/exit and could return success after a
    // clean shutdown summary.
    const run = this.openInner(login, address, activate, options);
    this.inflightOpens.add(run);
    void run.then(() => this.inflightOpens.delete(run), () => this.inflightOpens.delete(run));
    return run;
  }

  async retryOrphans() {
    if (this.orphanRetryPromise) return this.orphanRetryPromise;
    if (!this.orphanProfiles.size && !this.pendingTabCloses.size) return;
    // Per-ctx cooldown like profiles (wave46/49): wave48 hung retry on
    // every login open, so one stuck orphan re-fired (and could stall
    // open by the dispose timeout) on every sequential login. Fresh
    // orphans have no stamp and are tried immediately; shutdown has
    // its own loop and is not cooled down.
    const now = Date.now();
    const pending = [...this.orphanProfiles].filter(([ctx]) => now - (this.orphanAttemptedAt.get(ctx) || 0) >= 30000);
    const tabs = [...this.pendingTabCloses].filter(([, close]) => close.retryAt <= now);
    if (!pending.length && !tabs.length) return;
    for (const [ctx] of pending) this.orphanAttemptedAt.set(ctx, now);
    const timeout = Math.min(this.commandTimeout || 12000, 2000);
    const flight = (async () => {
      const closeTabs = tabs.map(async ([targetId, close]) => {
        // Never let a stale close act on a newly claimed target.
        if (!close.profile.users || this.targets.has(targetId) || this.ownership.ownerOf(targetId)) {
          this.pendingTabCloses.delete(targetId);
          return;
        }
        close.retryAt = now + 30000;
        requireVoid(await this.cdp("Target.closeTarget", { targetId }, undefined, timeout), "Target.closeTarget");
        if (this.pendingTabCloses.get(targetId) === close) this.pendingTabCloses.delete(targetId);
      });
      const disposeContexts = pending.map(async ([ctx, profile]) => {
        try { requireVoid(await this.cdp("Target.disposeBrowserContext", { browserContextId: ctx }, undefined, timeout), "Target.disposeBrowserContext"); }
        catch (error) { if (error?.message !== `Failed to find context with id ${ctx}`) return; }
        if (this.orphanProfiles.get(ctx) === profile) {
          this.orphanProfiles.delete(ctx); this.orphanAttemptedAt.delete(ctx); this.finishingContexts.delete(ctx);
          this.ownership.release(profile.contextToken); profile.proxy?.close();
        }
      });
      await Promise.allSettled([...closeTabs, ...disposeContexts]);
    })();
    this.orphanRetryPromise = flight;
    try { await flight; } finally { if (this.orphanRetryPromise === flight) this.orphanRetryPromise = null; }
  }

  async openInner(login, address, activate, { private: privateLogin = true, route, account, external = false } = {}) {
    if (this.shuttingDown) throw new Error("浏览器正在退出");
    if (typeof login !== "string" || !/^[a-f0-9-]{16,64}$/.test(login)) throw new Error("登录任务无效");
    const url = new URL(address);
    if (url.protocol !== "https:" || url.username || url.password || url.port ||
        !(external && route || official.has(url.hostname) || isClaudeSignIn(address, true))) throw new Error("仅可打开官方登录地址");
    // Reuse the regular browser for the default route. A bound account can
    // restore only the selected account's cookies.
    const key = account || route;
    if (key && !/^[a-f0-9]{24}$/.test(key)) throw new Error("授权账号无效");
    if (route && !/^[a-f0-9]{24}$/.test(route)) throw new Error("账号出口无效");
    if (route && account && route !== account) throw new Error("账号出口无效");
    let stage = "finish-previous";
    let profile, proxy, createdProfile = false, entryRegistered = false;
    const assertNotShuttingDown = () => { if (this.shuttingDown) throw new Error("浏览器正在退出"); };
    const profileKey = key ? (route || "shared") + ":" + key : "";
    try {
      // Retained orphans had no wakeup outside shutdown (wave48): a
      // login context with cookies + proxy sat until process exit.
      await this.retryOrphans();
      await this.finish(login);
      assertNotShuttingDown();
      // A different login id sharing this profileKey may still be finishing
      // (saving cookies / disposing); opening now would load the stale jar
      // and the late save would overwrite the new context's state.
      // Loop, not a snapshot: a finish started (targetClosed/expiry,
      // outside the mutate lane) while we wait on the first chain must
      // also settle before we load the jar.
      if (profileKey) {
        let chain;
        while ((chain = this.finishChains?.get(profileKey))) {
          await chain;
          if (this.finishChains?.get(profileKey) === chain) break;
        }
      }
      profile = !privateLogin && profileKey ? this.accountProfiles.get(profileKey) : undefined;
      if (!profile && (privateLogin || profileKey)) {
        if (route) {
          stage = "account-proxy";
          proxy = await accountProxy(route);
        }
        stage = "create-context";
        const { browserContextId } = await this.cdp("Target.createBrowserContext", { disposeOnDetach: true, ...proxy?.options }, undefined, this.commandTimeout);
        if (!browserContextId || typeof browserContextId !== "string" || this.contexts.has(browserContextId) || this.finishingContexts.has(browserContextId) || this.orphanProfiles.has(browserContextId) || [...this.accountProfiles.values()].some((x)=>x.browserContextId===browserContextId)) throw new Error("duplicate browser context");
        const contextToken = this.ownership.claim(browserContextId, "login:" + (profileKey || login), { kind: "context" });
        profile = { browserContextId, proxy, users: 0, contextToken };
        createdProfile = true;
        if (!privateLogin && key) {
          stage = "load-cookies";
          const cookies = await this.cookies.load(key);
          if (cookies.length) requireVoid(await this.cdp("Storage.setCookies", { browserContextId, cookies }, undefined, this.commandTimeout), "Storage.setCookies");
        }
        if (!privateLogin && profileKey) this.accountProfiles.set(profileKey, profile);
      }
      assertNotShuttingDown();
      if (profile) profile.users++;
      const entry = { login, key, profileKey, external, private: privateLogin, profile, targets: new Set() };
      this.logins.set(login, entry);
      entryRegistered = true;
      if (profile) { if (!this.contexts.has(profile.browserContextId)) this.contexts.set(profile.browserContextId, new Set()); this.contexts.get(profile.browserContextId).add(entry); }
      if (!external) {
        entry.expiry = setTimeout(() => this.finish(login).catch(() => {}), 15 * 60_000);
        entry.expiry.unref();
      }
      const context = profile ? { browserContextId: profile.browserContextId } : {};
      stage = "create-target";
      const { targetId } = await this.cdp("Target.createTarget", { ...context, url: "about:blank", newWindow: true }, undefined, this.commandTimeout);
      if (!targetId || typeof targetId !== "string" || targetId === profile?.browserContextId || this.targets.has(targetId) || this.destroyedIds.has(targetId)) throw new Error("duplicate target");
      this.ownership.claim(targetId, "login:" + (profileKey || login));
      // Keep the original request only in this live browser session. The host
      // receives a button state and never receives the OAuth query string.
      if (!external && official.has(url.hostname) && /^\/(?:cai\/)?oauth\/authorize\/?$/.test(url.pathname) && url.search) {
        entry.authorization = { url: url.href, targetId };
      }
      entry.targets.add(targetId);
      this.targets.set(targetId, entry);
      assertNotShuttingDown();
      stage = "activate-target";
      const sessionId = await activate({ targetId, ...context, type: "page", url: url.href });
      stage = "navigate";
      const navigation = await this.navigate(url.href, sessionId);
      // errorText / tab closed during activate+navigate / shutdown
      // beginning mid-open must not return a dead or untracked id
      // as success (wave48; resumeAuthorization already checked).
      // Immediate reply must prove a page navigation: errorText,
      // isDownload (blank page + attachment), or malformed frameId
      // previously returned success on a blank tab (wave49).
      // Deferred (undefined) keeps the slow-proxy handoff.
      if (navigation !== undefined && (navigation?.errorText || navigation?.isDownload === true
        || typeof navigation?.frameId !== "string" || !navigation.frameId)) throw new Error("授权页面未能打开");
      assertNotShuttingDown();
      if (this.logins.get(login) !== entry || !entry.targets.has(targetId) || this.destroyedIds.has(targetId)) {
        throw new Error("授权页面已关闭");
      }
      return { id: targetId, incognito: privateLogin };
    } catch (error) {
      console.error(`Login browser open failed (stage=${stage}): ${formatCDPDiagnostic(error)}`);
      if (entryRegistered && !this.logins.has(login)) {
        // targetClosed/expiry already finished this entry (saved +
        // disposed); rolling back again could dispose a shared
        // context other logins still use.
      } else if (this.logins.has(login)) {
        await this.finish(login).catch(() => {});
      } else if (createdProfile && profile) {
        if (!privateLogin && profileKey && this.accountProfiles.get(profileKey) === profile) {
          this.accountProfiles.delete(profileKey);
        }
        try { requireVoid(await this.cdp("Target.disposeBrowserContext", { browserContextId: profile.browserContextId }, undefined, this.commandTimeout), "Target.disposeBrowserContext"); this.ownership.release(profile.contextToken); proxy?.close(); }
        catch (disposeError) {
          if (disposeError?.message === `Failed to find context with id ${profile.browserContextId}`) {
            // Already gone (wave45, same heal as finish/shutdown):
            // registering a dead context burned an orphan slot and
            // leaked the proxy until shutdown.
            this.ownership.release(profile.contextToken); proxy?.close();
          } else {
            // Context may live on with injected cookies: tombstone + orphan.
            this.finishingContexts.delete(profile.browserContextId);
            this.finishingContexts.set(profile.browserContextId, { count: 1, expires: Infinity });
            this.capFinishingContexts(profile.browserContextId);
            if (this.orphanProfiles.size < 64) this.orphanProfiles.set(profile.browserContextId, profile);
            else { this.ownership.release(profile.contextToken); proxy?.close(); this.droppedOrphans++; console.error("Login orphan context dropped (cap): redaction tombstone retained"); }
          }
        }
      } else {
        proxy?.close();
      }
      const failure = new Error("授权页面未能打开");
      if (["ENOSPC", "EDQUOT", "cookie_key_missing", "cookie_key_invalid"].includes(error?.code)) failure.code = error.code;
      throw failure;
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
          waitTimer.unref?.();
        }),
      ]);
    } finally {
      clearTimeout(waitTimer);
    }
    if (deferred) {
      void navigation.then((late) => {
        if (late?.errorText || late?.isDownload === true || typeof late?.frameId !== "string" || !late.frameId) {
          console.error("Login browser navigation failed after handoff (stage=navigate): download or malformed reply");
        }
      }, error => {
        console.error(`Login browser navigation failed after handoff (stage=navigate): ${formatCDPDiagnostic(error)}`);
      });
      return undefined;
    }
    return result;
  }

  resumeAuthorization(id, session) {
    // Register synchronously (wave51, like open wave48): resume was
    // the only untracked async entry, so finish/shutdown saved
    // cookies and disposed the context under it, then the resume
    // still dispatched the OAuth navigation and reported success
    // after a clean shutdown summary.
    const entry = this.targets.get(id);
    const run = this.resumeAuthorizationInner(id, session, entry);
    const record = { entry, run };
    this.inflightResumes.add(record);
    void run.then(() => this.inflightResumes.delete(record), () => this.inflightResumes.delete(record));
    return run;
  }

  async resumeAuthorizationInner(id, session, entry) {
    const request = entry?.authorization;
    if (!request || request.targetId !== id) throw new Error("授权页面已关闭");
    const assertLive = () => {
      if (this.shuttingDown) throw new Error("浏览器正在退出");
      if (entry.finishing || this.logins.get(entry.login) !== entry ||
          this.targets.get(id) !== entry || this.destroyedIds.has(id)) {
        throw new Error("授权页面已关闭");
      }
    };
    assertLive();
    const sessionId = await session(id);
    // Finish/shutdown may have begun while session() attached:
    // abandon the not-yet-dispatched navigation instead of sending
    // it into a context being saved/disposed.
    assertLive();
    const result = await this.navigate(request.url, sessionId);
    assertLive();
    if (result !== undefined && (result?.errorText || result?.isDownload === true
      || typeof result?.frameId !== "string" || !result.frameId)) throw new Error("授权页面未能打开");
  }

  async targetClosed(id) {
    this.pendingTabCloses.delete(id);
    const entry = this.targets.get(id);
    if (!entry) { this.rememberDestroyed(id); return; }
    this.rememberDestroyed(id);
    this.targets.delete(id);
    entry.targets.delete(id);
    this.ownership.releaseId(id, "login:" + (entry.profileKey || entry.login));
    if (!entry.targets.size) await this.finish(entry.login);
  }

  finish(login) {
    // Logins sharing one account profile must finish serially: parallel
    // finish races dispose against the other's getCookies.
    const entry = this.logins.get(login);
    if (entry) entry.finishing = true;
    const key = entry?.profileKey || login;
    this.finishChains ||= new Map();
    const prior = this.finishChains.get(key) || Promise.resolve();
    const run = prior.then(() => this.finishInner(login), () => this.finishInner(login));
    const chain = run.catch(() => {});
    this.finishChains.set(key, chain);
    void chain.then(() => { if (this.finishChains.get(key) === chain) this.finishChains.delete(key); });
    this.inflightFinishes.add(run);
    void run.then(() => this.inflightFinishes.delete(run), () => this.inflightFinishes.delete(run));
    return run;
  }

  async finishInner(login) {
    const entry = this.logins.get(login);
    if (!entry) return;
    // A resume already dispatched must settle before getCookies, or
    // the OAuth cookies it sets land after the save and are lost;
    // a resume still gated aborts on entry.finishing (wave51).
    // Resume never calls finish, so no deadlock.
    const resumes = [...this.inflightResumes].filter((r) => r.entry === entry).map((r) => r.run);
    if (resumes.length) await Promise.allSettled(resumes);
    this.logins.delete(login);
    clearTimeout(entry.expiry);
    const profile = entry.profile;
    const dispose = profile && --profile.users === 0;
    if (profile) { const set=this.contexts.get(profile.browserContextId); set?.delete(entry); if (set && !set.size) this.contexts.delete(profile.browserContextId); }
    let tombstone = false;
    if (profile && (dispose || !entry.external)) {
      tombstone = true;
      const cur = this.finishingContexts.get(profile.browserContextId) || { count: 0, expires: 0 };
      cur.count++;
      // Shared context stays alive for external browsing: keep redacting
      // late login popups for a bounded window after finish.
      cur.expires = dispose ? Infinity : Math.max(cur.expires, Date.now() + 10 * 60_000);
      // Re-insert so refreshed tombstones are newest, not first to evict.
      this.finishingContexts.delete(profile.browserContextId);
      this.finishingContexts.set(profile.browserContextId, cur);
      this.capFinishingContexts(profile.browserContextId);
    }
    if (dispose && this.accountProfiles.get(entry.profileKey) === profile) this.accountProfiles.delete(entry.profileKey);
    if (dispose) {
      // The last user takes responsibility for the entire context.
      for (const [id, close] of this.pendingTabCloses) {
        if (close.profile === profile) this.pendingTabCloses.delete(id);
      }
    }
    for (const id of entry.targets) {
      this.rememberDestroyed(id);
      this.targets.delete(id);
      // Register before awaiting the save so targetClosed can cancel a
      // pending retry even if the tab disappears during cleanup.
      if (profile && !dispose) this.pendingTabCloses.set(id, { profile, retryAt: Infinity });
    }
    let saveError = null;
    try {
      if (profile && !entry.private) {
        const {cookies} = await this.cdp("Storage.getCookies", {browserContextId:profile.browserContextId}, undefined, this.commandTimeout);
        if (!Array.isArray(cookies)) throw new Error("Storage.getCookies response malformed");
        // Same whitelist validation as profiles: malformed/future fields
        // persisted verbatim poisoned the account jar permanently, with
        // no rotate path to recover (wave32).
        await this.cookies.save(entry.key, serializeCookies(cookies).cookies);
      }
      if (profile && !entry.private) {
        const key = entry.key || login;
        this.cookieSaveErrors.delete(key); this.cookieSaveErrorCodes.delete(key);
      }
    } catch (error) {
      saveError = error;
      // Retain like profile side: targetClosed/expiry paths discard the
      // rejection, so without this the loss is invisible to the user.
      const key = entry.key || login;
      const text = error?.code === "ENOSPC" || error?.code === "EDQUOT"
        ? "登录 Cookie 保存失败（客机磁盘空间不足），登录状态可能未保留"
        : "登录 Cookie 保存失败，登录状态可能未保留";
      this.cookieSaveErrors.delete(key); this.cookieSaveErrors.set(key, text);
      if (error?.code) this.cookieSaveErrorCodes.set(key, String(error.code).slice(0, 64)); else this.cookieSaveErrorCodes.delete(key);
      while (this.cookieSaveErrors.size > 128) { const k = this.cookieSaveErrors.keys().next().value; this.cookieSaveErrors.delete(k); this.cookieSaveErrorCodes.delete(k); }
      console.error(`Login cookie save failed (login ${login}): ${formatCDPDiagnostic(error)}`);
    }
    let disposeError = null;
    if (dispose) {
      try { requireVoid(await this.cdp("Target.disposeBrowserContext", {browserContextId:profile.browserContextId}, undefined, this.commandTimeout), "Target.disposeBrowserContext"); }
      catch (error) { if (error?.message !== `Failed to find context with id ${profile.browserContextId}`) disposeError = error; }
      profile.proxy?.close();
    } else {
      // Shared/default context: closeTarget failure was swallowed and
      // finish reported success with the auth tab alive and untracked
      // (wave47). Verify void replies; failures surface like dispose.
      const results = await Promise.allSettled([...entry.targets].map(async targetId => {
        requireVoid(await this.cdp("Target.closeTarget", { targetId }, undefined, this.commandTimeout), "Target.closeTarget");
        this.pendingTabCloses.delete(targetId);
      }));
      const failed = results.find(r => r.status === "rejected");
      if (failed) disposeError = failed.reason;
    }
    const finishedTargetIds = [...entry.targets]; entry.targets.clear();
    if (profile && tombstone) {
      const cur = this.finishingContexts.get(profile.browserContextId);
      if (dispose && disposeError) {
        // Context may live on with login cookies: keep tombstone + profile
        // for retry instead of dropping every reference. Rebuild the
        // tombstone unconditionally: it may have been evicted mid-finish.
        if (this.orphanProfiles.size < 64 || this.orphanProfiles.has(profile.browserContextId)) this.orphanProfiles.set(profile.browserContextId, profile);
        else { this.ownership.release(profile.contextToken); this.droppedOrphans++; } // dropped orphan never retried; do not leak the claim, count it for the summary
        this.finishingContexts.delete(profile.browserContextId);
        this.finishingContexts.set(profile.browserContextId, { count: Math.max(1, cur?.count || 1), expires: Infinity });
        this.capFinishingContexts(profile.browserContextId);
      } else if (cur) {
        cur.count--;
        if (cur.count <= 0 && cur.expires !== Infinity) {
          const delay = Math.max(0, cur.expires - Date.now());
          const timer = setTimeout(() => { if (this.finishingContexts.get(profile.browserContextId) === cur && cur.count <= 0 && Date.now() >= cur.expires) this.finishingContexts.delete(profile.browserContextId); }, delay);
          timer.unref?.();
        } else if (cur.count <= 0) this.finishingContexts.delete(profile.browserContextId);
      }
    }
    for (const id of finishedTargetIds) {
      this.ownership.releaseId(id, "login:" + (entry.profileKey || login));
      // Only failed closes remain. Don't expose them to concurrent opens
      // until this finish has released ownership of the target.
      const close = this.pendingTabCloses.get(id);
      if (close) close.retryAt = 0;
    }
    if (dispose && !disposeError && profile) this.ownership.release(profile.contextToken);
    // Neither error masks the other: a dispose failure must not hide
    // that login cookies were not saved, and vice versa.
    if (saveError && disposeError) {
      const failure = new Error("登录 Cookie 保存失败，登录状态可能未保留；且登录环境清理失败");
      if (saveError?.code) failure.code = saveError.code;
      throw failure;
    }
    if (saveError) throw saveError;
    if (disposeError) throw disposeError;
  }

  listCookieSaveErrors() {
    return [...this.cookieSaveErrors].map(([id, error]) => ({ id, cookie_save_error: error, cookie_save_error_code: this.cookieSaveErrorCodes.get(id) || "" }));
  }

  shutdown() {
    // Idempotent like profiles (wave45/46): SIGTERM re-entry between
    // summary and exit recomputed from drained state and washed
    // recorded failures into a clean summary / exit 0, and concurrent
    // calls double-disposed orphans.
    if (!this.shutdownPromise) this.shutdownPromise = this.shutdownOnce();
    return this.shutdownPromise;
  }

  async shutdownOnce() {
    this.shuttingDown = true;
    // Overall deadline like profiles (wave44): serial finish with
    // per-call CDP timeouts (or a hung save) otherwise blew the host
    // 60s SIGTERM budget and the hard kill lost every summary.
    const deadlineAt = Date.now() + this.shutdownTimeoutMs;
    let timedOut = false;
    const waitBounded = async (promise) => {
      const remaining = deadlineAt - Date.now();
      if (remaining <= 0) { timedOut = true; return null; }
      let timer;
      const result = await Promise.race([promise, new Promise((resolve) => { timer = setTimeout(() => resolve(null), remaining); })]);
      clearTimeout(timer);
      if (result === null) timedOut = true;
      return result;
    };
    // In-flight finish (last tab closed) already removed its login
    // record; without waiting, SIGTERM exit truncates its cookie save.
    // Loop: a finish started by the destroyed chain during our await
    // was in neither snapshot and its save got truncated by exit.
    const inflightResults = [];
    const ids = [];
    const results = [];
    // Serial finish: parallel finish of logins sharing one account profile
    // races dispose against the other's getCookies. Loop until both the
    // inflight set and the login table are empty (destroyed-chain finishes
    // can start during any await).
    while (!timedOut && (this.inflightOpens.size || this.inflightResumes.size || this.inflightFinishes.size || this.logins.size)) {
      if (this.inflightOpens.size) {
        // Open re-checks shuttingDown at each stage and rolls back;
        // waiting here keeps its cleanup inside the summary.
        await waitBounded(Promise.allSettled([...this.inflightOpens]));
        continue;
      }
      if (this.inflightResumes.size) {
        // Gated resumes abort on shuttingDown; dispatched ones settle
        // before their login is finished/saved (wave51).
        await waitBounded(Promise.allSettled([...this.inflightResumes].map((r) => r.run)));
        continue;
      }
      if (this.inflightFinishes.size) {
        const settled = await waitBounded(Promise.allSettled([...this.inflightFinishes]));
        if (settled) inflightResults.push(...settled);
        continue;
      }
      const login = this.logins.keys().next().value;
      ids.push(login);
      const settled = await waitBounded(Promise.allSettled([this.finish(login)]));
      if (settled) results.push(settled[0]);
    }
    const failures = [];
    inflightResults.forEach((result) => {
      if (result.status === "rejected") failures.push({ id: "inflight-finish", error: String(result.reason?.message || result.reason) });
    });
    results.forEach((result, index) => {
      if (result.status === "rejected") {
        console.error(`Login shutdown finish failed (login ${ids[index]}): ${formatCDPDiagnostic(result.reason)}`);
        failures.push({ id: ids[index], error: String(result.reason?.message || result.reason) });
      }
    });
    if (timedOut) {
      for (const id of new Set([...ids, ...this.logins.keys()])) {
        if (!failures.some((f) => f.id === id)) failures.push({ id, error: "shutdown timed out before login finish completed" });
      }
      if (!ids.length && !this.logins.size) failures.push({ id: "login-shutdown", error: "shutdown timed out before login finish completed" });
      if (this.inflightOpens.size && !failures.some((f) => f.id === "login-shutdown")) failures.push({ id: "login-shutdown", error: "shutdown timed out before in-flight login open completed" });
      if (this.inflightResumes.size && !failures.some((f) => f.id === "login-shutdown")) failures.push({ id: "login-shutdown", error: "shutdown timed out before in-flight resumeAuthorization completed" });
    }
    for (const [ctx, profile] of [...this.orphanProfiles]) {
      // Deadline-bound like the finish loop (wave45): this loop only
      // read the timedOut flag waitBounded sets, so up to 64 serial
      // hung disposes blew the host SIGTERM budget and the summary
      // was hard-killed. A dispose that loses the race stays an
      // orphan failure; its late settle must not mutate the summary.
      if (timedOut) { failures.push({ id: ctx, error: "orphan login context dispose failed" }); continue; }
      const settled = await waitBounded(Promise.allSettled([
        (async () => requireVoid(await this.cdp("Target.disposeBrowserContext", { browserContextId: ctx }, undefined, this.commandTimeout), "Target.disposeBrowserContext"))(),
      ]));
      if (!settled) { failures.push({ id: ctx, error: "orphan login context dispose failed" }); continue; }
      const [result] = settled;
      if (result.status === "fulfilled" ||
          result.reason?.message === `Failed to find context with id ${ctx}`) {
        this.orphanProfiles.delete(ctx); this.finishingContexts.delete(ctx); this.ownership.release(profile.contextToken); profile.proxy?.close();
      } else failures.push({ id: ctx, error: String(result.reason?.message || result.reason) });
    }
    if (this.droppedOrphans) failures.push({ id: "dropped-orphans", error: `${this.droppedOrphans} orphan login context(s) dropped (cap) without dispose` });
    return { closed: ids.filter((id) => !failures.some((f) => f.id === id)), failures };
  }
}
