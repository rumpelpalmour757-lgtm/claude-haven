import net from "node:net";
import { join } from "node:path";
import { access, chmod, lstat, mkdir, open, rm } from "node:fs/promises";
import { constants as fsConstants } from "node:fs";
import { formatCDPDiagnostic, routeProxy } from "./browser-login.mjs";
import { OwnershipRegistry } from "./browser-ownership.mjs";

const idPattern = /^[a-f0-9]{24}$/;
const langPattern = /^[A-Za-z]{2,3}(?:-[A-Za-z0-9]{2,8})*$/;

function validProfileURL(raw) {
  if (typeof raw !== "string" || !raw) return "";
  try {
    const parsed = new URL(raw);
    if ((parsed.protocol !== "http:" && parsed.protocol !== "https:") || parsed.username || parsed.password) {
      return "";
    }
    return parsed.href;
  } catch {
    return "";
  }
}

// Local SOCKS5 bridge from Chromium's per-context proxyServer to the selected
// profile's isolated network namespace socket. Never falls back to direct egress.
const profileRouteProxy = routeProxy;

// Partitioned (CHIPS) cookies whose partition key is opaque cannot be
// re-created through Storage.setCookies, so they are dropped on save and
// counted; embedded third-party login state therefore does not survive a
// profile restart. The count is surfaced in list()/open() results instead
// of being silently discarded.
// Underscore hostnames (intranet) are accepted by Chromium, so their
// host-only and Domain cookies carry "_" labels; IPv6 literal sites report
// host-only cookies with a bracketed domain ("[::1]"). Both are legitimate
// getCookies output and must not fail the whole jar save (wave27).
const cookieDomainPattern = /^\.?[A-Za-z0-9_](?:[A-Za-z0-9_-]*[A-Za-z0-9_])?(?:\.[A-Za-z0-9_](?:[A-Za-z0-9_-]*[A-Za-z0-9_])?)*$/;
function validCookieDomain(domain) {
  if (cookieDomainPattern.test(domain)) return true;
  // Zone ids ([fe80::1%25eth0]) pass net.isIP but cannot be recreated
  // through Storage.setCookies; reject instead of poisoning the jar.
  return domain.startsWith("[") && domain.endsWith("]") && !domain.includes("%") && net.isIP(domain.slice(1, -1)) === 6;
}
// Name/value rules mirror the cookie manager (browser-cookies.mjs):
// internal spaces and ":" in names are manager-legal and Chromium
// reports them back; rejecting them froze the whole jar (wave29).
const cookieControlPattern = /[\u0000-\u001f\u007f;]/;
// topLevelSite is a serialized site (scheme://host[:port]), never a
// full URL with credentials/path/query.
function validPartitionSite(raw) {
  if (typeof raw !== "string" || !raw || raw.length > 2048) return false;
  try {
    const parsed = new URL(raw);
    // Canonical serialized site only: raw must equal protocol//host
    // exactly. "https://@example.com", trailing "/#", default port,
    // uppercase/punycode-unencoded hosts all parse fine but are not
    // what Chromium emits, and storing them verbatim poisons the jar
    // for the next whole-batch setCookies (wave31).
    return (parsed.protocol === "https:" || parsed.protocol === "http:") && Boolean(parsed.hostname) &&
      raw === `${parsed.protocol}//${parsed.host}`;
  } catch { return false; }
}
function serializeCookies(cookies) {
  for (const cookie of cookies) {
    if (!cookie || typeof cookie !== "object" || typeof cookie.name !== "string" || !cookie.name ||
        typeof cookie.value !== "string" || typeof cookie.domain !== "string" ||
        !validCookieDomain(cookie.domain)) {
      throw new Error("Storage.getCookies response malformed");
    }
    // Optional fields are validated too: a malformed expires/path/sameSite
    // written verbatim poisons the jar, and the next open's whole-batch
    // Storage.setCookies is rejected, bricking the profile until rotate
    // wipes the identity. Reject the save instead, keeping the last good
    // jar (same fail-closed rule as the domain check above).
    const bad =
      cookie.name.trim() !== cookie.name || cookieControlPattern.test(cookie.name) || cookie.name.includes("=") ||
      cookie.value.trim() !== cookie.value || cookieControlPattern.test(cookie.value) ||
      (cookie.path !== undefined && (typeof cookie.path !== "string" || (cookie.path !== "" && !cookie.path.startsWith("/")) || cookieControlPattern.test(cookie.path))) ||
      (cookie.sameSite === "None" && cookie.secure !== true) ||
      // Prefix rules are case-insensitive in Chromium and cover
      // __Secure-/__Http- too; exact-case __Host- only let poisoned
      // jars through to brick the next open (wave29).
      ((/^__secure-/i.test(cookie.name) || /^__http-/i.test(cookie.name)) && cookie.secure !== true) ||
      (/^__host-/i.test(cookie.name) && (cookie.secure !== true || cookie.path !== "/" || cookie.domain.startsWith("."))) ||
      ((/^__http-/i.test(cookie.name) || /^__host-http-/i.test(cookie.name)) && cookie.httpOnly !== true) ||
      (cookie.expires !== undefined && (typeof cookie.expires !== "number" || !Number.isFinite(cookie.expires))) ||
      ["httpOnly", "secure", "session", "sameParty", "partitionKeyOpaque"].some(
        (field) => cookie[field] !== undefined && typeof cookie[field] !== "boolean",
      ) ||
      (cookie.sameSite !== undefined && !["Strict", "Lax", "None"].includes(cookie.sameSite)) ||
      (cookie.priority !== undefined && !["Low", "Medium", "High"].includes(cookie.priority)) ||
      (cookie.sourceScheme !== undefined && !["Unset", "NonSecure", "Secure"].includes(cookie.sourceScheme)) ||
      (cookie.sourcePort !== undefined &&
        (!Number.isInteger(cookie.sourcePort) || cookie.sourcePort < -1 || cookie.sourcePort > 65535)) ||
      // Partitioned (CHIPS) cookies must be Secure and carry a real
      // site; an array/empty-site partitionKey passed the old check,
      // lost topLevelSite in JSON, and poisoned the jar so the next
      // open's whole-batch setCookies was rejected (wave30).
      (!cookie.partitionKeyOpaque && cookie.partitionKey !== undefined &&
        (!cookie.partitionKey || typeof cookie.partitionKey !== "object" || Array.isArray(cookie.partitionKey) ||
          cookie.secure !== true ||
          !validPartitionSite(cookie.partitionKey.topLevelSite) ||
          (cookie.partitionKey.hasCrossSiteAncestor !== undefined &&
            typeof cookie.partitionKey.hasCrossSiteAncestor !== "boolean")));
    if (bad) throw new Error("Storage.getCookies response malformed");
  }
  const droppedPartitioned = cookies.filter((cookie) => cookie.partitionKeyOpaque).length;
  const serialized = cookies
    .filter((cookie) => !cookie.partitionKeyOpaque)
    .map((cookie) => {
      // Whitelist CookieParam fields: unknown fields from a future or
      // malformed reply are stripped, never persisted verbatim.
      const params = { name: cookie.name, value: cookie.value };
      for (const field of ["path", "secure", "httpOnly", "sameSite", "priority", "sameParty", "sourceScheme", "sourcePort"]) {
        if (cookie[field] !== undefined) params[field] = cookie[field];
      }
      if (cookie.partitionKey !== undefined) {
        // Rebuild, never copy whole: nested unknown fields must not
        // reach disk verbatim (wave30).
        params.partitionKey = { topLevelSite: cookie.partitionKey.topLevelSite };
        if (cookie.partitionKey.hasCrossSiteAncestor !== undefined) {
          params.partitionKey.hasCrossSiteAncestor = cookie.partitionKey.hasCrossSiteAncestor;
        }
      }
      if (!cookie.session && cookie.expires !== undefined) params.expires = cookie.expires;
      if (cookie.domain.startsWith(".")) {
        params.domain = cookie.domain;
      } else {
        params.url = (cookie.secure ? "https://" : "http://") + cookie.domain + "/";
      }
      return params;
    });
  return { cookies: serialized, droppedPartitioned };
}

function validViewport(raw) {
  const width = Number(raw?.width);
  const height = Number(raw?.height);
  const scale = Number(raw?.scale);
  if (!Number.isInteger(width) || width < 200 || width > 7680) return null;
  if (!Number.isInteger(height) || height < 200 || height > 4320) return null;
  return { width, height, scale: scale >= 0.5 && scale <= 4 ? scale : 1 };
}

// Host locale arrives as a POSIX locale (en_US.UTF-8); CDP wants BCP 47.
function validLocale(raw) {
  if (typeof raw !== "string") return "";
  const candidate = raw.trim().replace(/\.UTF-8$/i, "").replace(/_/g, "-");
  return langPattern.test(candidate) ? candidate : "";
}

// A truncated/malformed CDP response must never be read as proof: a
// getTargets reply without targetInfos is not evidence the old window is
// gone, and a create reply without an id must not open a tab in the
// default (unisolated) context or register a phantom target. Callers
// treat these throws like any other CDP failure and fail closed.
function targetInfosOf(result) {
  if (!Array.isArray(result?.targetInfos)) throw new Error("Target.getTargets response malformed");
  // Element-level validation: [{}] must not read as "no matching window"
  // proof of closure, and a numeric targetId must not be registered as
  // a tracked tab while the real tab goes untracked.
  for (const target of result.targetInfos) {
    if (
      !target ||
      typeof target !== "object" ||
      typeof target.targetId !== "string" ||
      !target.targetId ||
      typeof target.type !== "string" || !target.type ||
      (target.browserContextId !== undefined && typeof target.browserContextId !== "string")
    ) {
      throw new Error("Target.getTargets response malformed");
    }
  }
  return result.targetInfos;
}

function requireId(value, what) {
  if (typeof value !== "string" || !value) throw new Error(`${what} response malformed`);
  return value;
}

async function removeAndVerify(path, options) {
  await rm(path, options);
  try {
    await access(path);
  } catch (error) {
    if (error?.code === "ENOENT") return;
    throw error;
  }
  throw new Error("浏览器档案数据删除失败，旧数据仍在");
}

// Manages AdsPower-style isolated Chromium BrowserContexts inside the VM.
// Each profile owns an isolated storage partition, encrypted cookie jar,
// optional per-node network namespace proxy bridge, and honest CDP region
// overrides without ever enabling DevTools runtime domain on user pages.
export class ProfileBrowser {
  constructor(cdp, cookies, { downloadBase = "", commandTimeout = 12000, navigateTimeout = 25000, navigateWait = 2500, ownership, persistThrottleMs = 1000 } = {}) {
    this.ownership = ownership || new OwnershipRegistry();
    this.persistThrottleMs = persistThrottleMs;
    this.cdp = cdp;
    this.cookies = cookies;
    this.downloadBase = downloadBase;
    this.commandTimeout = commandTimeout;
    this.navigateTimeout = navigateTimeout;
    this.navigateWait = navigateWait;
    this.profiles = new Map();
    this.contexts = new Map();
    this.targets = new Map();
    this.queues = new Map();
    this.applyChains = new Map();
    this.cookieSaveErrors = new Map();
    this.orphanContexts = new Set();
    this.cookieSaveErrorCodes = new Map();
    this.queuePending = new Map();
    // Tombstones for destroyed target ids: a late tab-state snapshot
    // replayed through tab() must not resurrect a dead tab into the
    // tracking tables (no second destroy notice will ever clean it).
    // CDP target ids are not reused, so this cannot false-positive.
    this.destroyedIds = new Map();
    this.shuttingDown = false;
  }

  // Serialize open/close/rotate/remove per profile so concurrent calls
  // cannot create duplicate contexts/proxies or race cookie persistence.
  enqueue(id, operation, { force = false, stale } = {}) {
    const pending = this.queuePending.get(id) || 0;
    if (!force && pending >= 16) {
      const error = new Error("浏览器档案操作进行中，请稍后重试");
      error.code = "profile_busy";
      return Promise.reject(error);
    }
    this.queuePending.set(id, pending + 1);
    const previous = this.queues.get(id) || Promise.resolve();
    // Stale is re-checked when the operation actually leaves the inner
    // queue, not only when the outer mutate lane released it: internal
    // work (targetClosed persist/dispose) can block this queue past the
    // host timeout, and a destructive rotate/remove/open landing after
    // the user was told it failed forks host/guest state.
    const guarded = () => {
      if (stale?.()) { const e = new Error("浏览器操作已过期，请重试"); e.code = "browser_stale"; throw e; }
      return operation();
    };
    const run = previous.then(guarded, guarded);
    const tail = run.then(
      () => {},
      () => {},
    );
    this.queues.set(id, tail);
    void tail.then(() => {
      const left = (this.queuePending.get(id) || 1) - 1;
      if (left <= 0) this.queuePending.delete(id); else this.queuePending.set(id, left);
      if (this.queues.get(id) === tail) this.queues.delete(id);
    });
    return run;
  }

  rememberDestroyed(targetId) {
    if (!targetId) return;
    this.destroyedIds.delete(targetId);
    this.destroyedIds.set(targetId, Date.now());
    while (this.destroyedIds.size > 512) {
      this.destroyedIds.delete(this.destroyedIds.keys().next().value);
    }
  }

  dropReplaySession(entry, targetId) {
    const sessionId = entry.replaySessions?.get(targetId);
    entry.replaySessions?.delete(targetId);
      entry.navTokens?.delete(targetId);
    if (sessionId) {
      // Detach before forgetting: dropping the cache alone leaks a live
      // DevTools session in Chromium on every failed replay, unbounded
      // across retries. Fire-and-forget; a dead session errors harmlessly.
      void (async () => {
        for (let attempt = 0; attempt < 2; attempt++) {
          try { await this.cdp("Target.detachFromTarget", { sessionId }, undefined, this.commandTimeout); return; }
          catch { /* retry once; a dead session errors harmlessly */ }
        }
      })();
    }
  }

  tab(raw, previous) {
    // Defense in depth: callers filter to pages, but tab() itself must
    // never adopt a service worker/iframe into a profile (its destroy
    // notice bypasses profile cleanup and inflates tab counts).
    if (raw.type !== undefined && raw.type !== "page") return raw;
    if (raw.targetId && this.destroyedIds.has(raw.targetId)) {
      this.rememberDestroyed(raw.targetId); // LRU refresh on hit
      return raw;
    }
    // Opener fallback must not adopt a tab physically in another
    // context: a foreign tab registered here could be closed by this
    // profile's residual cleanup and steal the other profile's mapping.
    const openerEntry = this.targets.get(raw.openerId);
    let entry =
      this.targets.get(raw.targetId) ||
      this.contexts.get(raw.browserContextId) ||
      (raw.browserContextId && openerEntry?.browserContextId === raw.browserContextId ? openerEntry : undefined);
    // Tracked id reported in a different context: do not mark/adopt.
    if (entry && raw.browserContextId && entry.browserContextId !== raw.browserContextId) entry = undefined;
    if (entry && raw.targetId && !this.ownership.adopt(raw.targetId, "profile:" + entry.id, { stealFrom: ["agent:normal"] })) entry = undefined;
    if (entry && raw.targetId && !this.ownership.adopt(raw.targetId, "profile:" + entry.id, { stealFrom: ["agent:normal"] })) entry = undefined;
    if (!entry) {
      if (previous?.profileId) {
        return {
          ...raw,
          profileId: previous.profileId,
          profileName: previous.profileName,
          profileNumber: previous.profileNumber,
          routeScoped: previous.routeScoped,
        };
      }
      return raw;
    }
    if (raw.targetId) {
      this.targets.set(raw.targetId, entry);
      entry.targets.add(raw.targetId);
    }
    return {
      ...raw,
      profileId: entry.id,
      profileName: entry.name,
      profileNumber: entry.number,
      routeScoped: Boolean(entry.route),
    };
  }

  sessionOverrideError(entry, liveTabIds) {
    if (entry.regionInputError) return entry.regionInputError;
    for (const [targetId, error] of entry.overrideErrors || []) {
      if (entry.targets.has(targetId) && (!liveTabIds || liveTabIds.has(targetId))) return error;
    }
    return "";
  }

  navigationError(entry, liveTabIds) {
    for (const [targetId, error] of entry.navigationErrors || []) {
      if (entry.targets.has(targetId) && (!liveTabIds || liveTabIds.has(targetId))) return error;
    }
    return "";
  }

  // Verify (or re-verify on reuse) download isolation for a context.
  // Both the base and the leaf must be real directories: a symlinked
  // base routes every profile's downloads into the link target while
  // reporting isolation, and a leaf swapped after open must be caught
  // on reuse instead of replaying the cached flag. Throws only when
  // even deny cannot be enforced.
  async ensureDownloadIsolation(id, browserContextId) {
    let isolated = false;
    let reason = this.downloadBase ? "" : "no_download_base";
    if (this.downloadBase) {
      const profileDownloads = join(this.downloadBase, "profile-" + id);
      try {
        await mkdir(this.downloadBase, { recursive: true, mode: 0o700 });
        const baseStat = await lstat(this.downloadBase);
        if (baseStat.isSymbolicLink() || !baseStat.isDirectory()) {
          throw new Error("profile download base is not a real directory");
        }
        await mkdir(profileDownloads, { recursive: true, mode: 0o700 });
        const stat = await lstat(profileDownloads);
        if (stat.isSymbolicLink() || !stat.isDirectory()) {
          throw new Error("profile download path is not a real directory");
        }
        await chmod(profileDownloads, 0o700);
        await this.cdp(
          "Browser.setDownloadBehavior",
          { behavior: "allowAndName", browserContextId, downloadPath: profileDownloads, eventsEnabled: true },
          undefined,
          this.commandTimeout,
        );
        isolated = true;
      } catch (error) {
        reason = String(error?.code || "isolation_failed").slice(0, 64);
        console.error(`Profile download isolation failed: ${formatCDPDiagnostic(error)}`);
      }
    }
    if (isolated) return { downloadsIsolated: true, downloadsDenied: false, downloadsReason: "" };
    await this.cdp(
      "Browser.setDownloadBehavior",
      { behavior: "deny", browserContextId, eventsEnabled: true },
      undefined,
      this.commandTimeout,
    );
    return { downloadsIsolated: false, downloadsDenied: true, downloadsReason: reason };
  }

  // Serialize region replays per tab: the agent applies overrides when it
  // attaches to a tab while profile reuse replays updated settings to the
  // same tab, and those calls are not ordered against each other. Without
  // serialization a stale replay that finishes last can physically land
  // old overrides after the newer replay, or record its failure over the
  // newer success (and vice versa, clear a real failure). A queued replay
  // reads the entry's settings when it runs, so it applies the latest.
  async applySession(targetId, sessionId) {
    // Coalesce to 1 running + 1 queued-latest: a queued replay reads the
    // latest settings when it runs, so intermediate replays are redundant
    // and must not pile up unbounded CDP work behind a slow tab.
    const generation = this.targets.get(targetId)?.regionGeneration || 0;
    let chain = this.applyChains.get(targetId);
    if (!chain) { chain = { running: false, queued: null }; this.applyChains.set(targetId, chain); }
    return new Promise((resolve, reject) => {
      const waiter = { sessionId, generation, resolve, reject };
      if (chain.running) {
        // Overflow waiters share the queued round (latest session wins
        // below) instead of rejecting: a redundant replay must not fail
        // the open that awaited it.
        if (chain.queued) { chain.queued.waiters.push(waiter); }
        else chain.queued = { waiters: [waiter] };
        // Latest session/generation wins for the queued round.
        chain.queued.sessionId = sessionId;
        chain.queued.generation = generation;
        return;
      }
      chain.running = true;
      chain.queued = { sessionId, generation, waiters: [waiter] };
      void (async () => {
        while (chain.queued) {
          const round = chain.queued;
          chain.queued = null;
          try {
            const value = await this.applySessionLocked(targetId, round.sessionId, round.generation);
            for (const w of round.waiters) w.resolve(value);
          } catch (error) {
            for (const w of round.waiters) w.reject(error);
          }
        }
        chain.running = false;
        if (this.applyChains.get(targetId) === chain) this.applyChains.delete(targetId);
      })();
    });
  }

  async applySessionLocked(targetId, sessionId, generation) {
    const entry = this.targets.get(targetId);
    if (!entry) return;
    // A rejected override (CDP timeout, detached session, invalid value)
    // means the tab keeps the host timezone/locale/viewport while list()
    // reports the configured ones. Record the failure per tab and surface
    // it instead of swallowing it; a later successful replay clears it.
    const failed = [];
    const attempt = async (label, method, params) => {
      try {
        await this.cdp(method, params, sessionId, this.commandTimeout);
      } catch (error) {
        failed.push(label);
        console.error(`Profile ${method} failed: ${formatCDPDiagnostic(error)}`);
      }
    };
    // An unset setting must actively clear any override a previous spec
    // applied to this tab (empty timezoneId/locale disables the CDP
    // override): reuse replays updated settings on a live tab, so merely
    // skipping empty values would leave the tab spoofed with the old
    // region while list() reports none configured. Clearing a tab that
    // never had an override is a no-op.
    const timezone = entry.timezone || "";
    const locale = entry.language || entry.locale;
    const viewport = entry.viewport;
    await attempt("时区", "Emulation.setTimezoneOverride", { timezoneId: timezone });
    await attempt("语言", "Emulation.setLocaleOverride", { locale: locale || "" });
    if (viewport) {
      await attempt("视口", "Emulation.setDeviceMetricsOverride", {
        width: viewport.width,
        height: viewport.height,
        deviceScaleFactor: viewport.scale,
        mobile: false,
      });
    } else {
      await attempt("视口", "Emulation.clearDeviceMetricsOverride", {});
    }
    // Only record against a tab the profile still tracks: a failure that
    // lands after the tab closed must not stick as a stale warning.
    // A replay queued before a settings change must not clear (or
    // overwrite) the warning that change recorded: it applied a mix of
    // old and new values, so its outcome says nothing about the new
    // region being in effect.
    if (entry.targets.has(targetId) && (entry.regionGeneration || 0) === generation) {
      if (failed.length) {
        entry.overrideErrors.set(
          targetId,
          `区域设置未生效（${failed.join("、")}），页面可能显示宿主机${failed.join("、")}，请重试打开档案`,
        );
      } else {
        entry.overrideErrors.delete(targetId);
      }
    }
    // WebRTC is not per-profile: Chromium is launched with the global
    // --force-webrtc-ip-handling-policy=disable_non_proxied_udp flag, so a
    // profile's webrtc_policy (including "disabled") is recorded and
    // reported but does not change behavior. Display size/scale, graphics
    // backend, WebGL, Canvas, audio model, hostname hint and extension
    // suffix likewise have no guest application path yet and are not
    // claimed as applied.
  }

  list(allTargets, activeId) {
    const items = [];
    for (const entry of this.profiles.values()) {
      const tabIds = [...entry.targets].filter((tid) => !allTargets || allTargets.has(tid));
      const activeTabId = tabIds.includes(activeId) ? activeId : tabIds[tabIds.length - 1] || "";
      const activeTarget = activeTabId && allTargets ? allTargets.get(activeTabId) : null;
      items.push({
        id: entry.id,
        running: tabIds.length > 0,
        tab_count: tabIds.length,
        tab_ids: tabIds,
        active_tab_id: activeTabId,
        active_url: (() => { const u = activeTarget?.url || ""; if (!(u.length <= 4096 && /^(?:https?:\/\/|about:)/.test(u))) return ""; try { const parsed = new URL(u); const sensitive=/^(code|state|token|access_token|id_token|refresh_token|auth_code|session_token|oauth_token)$/i; for (const k of [...parsed.searchParams.keys()]) if (sensitive.test(k)) parsed.searchParams.delete(k); if (parsed.hash.length>1){const frag=new URLSearchParams(parsed.hash.slice(1)); let touched=false; for(const k of [...frag.keys()]) if(sensitive.test(k)){frag.delete(k);touched=true;} if(touched) parsed.hash=frag.toString()?"#"+frag.toString():"";} if (parsed.username || parsed.password) { parsed.username=""; parsed.password=""; } return parsed.href; } catch { return u.startsWith("about:") ? u : ""; } })(),
        route_id: entry.route || "",
        timezone: entry.timezone || "",
        language: entry.language || "",
        locale: entry.language || entry.locale || "",
        cookie_count: entry.cookieCount || 0,
        cookie_save_error: entry.cookieSaveError || this.cookieSaveErrors.get(entry.id) || "",
        cookie_save_error_code: entry.cookieSaveErrorCode || this.cookieSaveErrorCodes.get(entry.id) || "",
        session_override_error: this.sessionOverrideError(entry, allTargets ? new Set(tabIds) : undefined),
        navigation_error: this.navigationError(entry, allTargets ? new Set(tabIds) : undefined),
        dropped_partitioned_cookies: entry.droppedPartitionedCookies || 0,
        downloads_isolated: entry.downloadsIsolated,
        downloads_denied: Boolean(entry.downloadsDenied),
        downloads_reason: entry.downloadsReason || "",
        webrtc_policy: entry.webrtcPolicy || "",
        opened_at: entry.openedAt,
      });
    }
    // A cookie save can fail while closing a profile's last tab, after the
    // entry has left this.profiles and with no caller left to report to
    // (the targetDestroyed handler discards the rejection). Surface those
    // failures as error-only records so lost login state is visible
    // without reopening the profile.
    for (const [id, error] of this.cookieSaveErrors) {
      if (this.profiles.has(id)) continue;
      items.push({
        id,
        running: false,
        tab_count: 0,
        tab_ids: [],
        active_tab_id: "",
        active_url: "",
        route_id: "",
        timezone: "",
        language: "",
        cookie_count: 0,
        cookie_save_error: error,
        session_override_error: "",
        navigation_error: "",
        dropped_partitioned_cookies: 0,
        downloads_isolated: false,
        downloads_denied: false,
        downloads_reason: "",
        cookie_save_error_code: this.cookieSaveErrorCodes.get(id) || "",
        webrtc_policy: "",
        opened_at: "",
      });
    }
    return items;
  }

  async open(spec, activateTab, { stale } = {}) {
    const id = typeof spec?.id === "string" ? spec.id : "";
    if (!idPattern.test(id)) throw new Error("浏览器档案无效");
    // Shutdown is terminal: a request queued elsewhere (e.g. an HTTP
    // mutation pending when SIGTERM arrived) must not resurrect a profile
    // after shutdown has snapshotted what to close and persist. Work
    // already enqueued before shutdown began is awaited and then closed.
    if (this.shuttingDown) throw new Error("浏览器正在退出，无法打开档案");
    return this.enqueue(id, () => this.openLocked(spec, activateTab, stale), { stale });
  }

  async openLocked(spec, activateTab, stale) {
    if (this.orphanContexts.size) await this.retryOrphanContexts();
    let rebuildSaveError = ""; let rebuildSaveErrorCode = "";
    const id = typeof spec?.id === "string" ? spec.id : "";
    if (!idPattern.test(id)) throw new Error("浏览器档案无效");
    if (spec?.route !== undefined && spec.route !== null && spec.route !== "" && typeof spec.route !== "string") {
      throw new Error("账号出口无效");
    }
    const route = typeof spec?.route === "string" && spec.route ? spec.route : "";
    if (route && route !== "prof-" + id) throw new Error("账号出口无效"); // bare id is the account namespace; profiles must use prof-
    if (spec?.startup_urls !== undefined && spec.startup_urls !== null && !Array.isArray(spec.startup_urls)) {
      throw new Error("启动页面无效");
    }

    const name = typeof spec?.name === "string" && spec.name.trim() ? spec.name.trim().slice(0, 64) : `环境 #${spec?.number || 1}`;
    const number = Number.isInteger(spec?.number) && spec.number > 0 ? spec.number : 0;
    const timezone = typeof spec?.timezone === "string" && spec.timezone.length <= 128 ? spec.timezone.trim() : "";
    const rawLanguage = typeof spec?.browser_language === "string" ? spec.browser_language.trim() : "";
    const language = langPattern.test(rawLanguage) ? rawLanguage : "";
    const locale = validLocale(spec?.locale);
    // Non-empty but invalid language/locale used to silently fall back
    // to the host language while list reported the config as applied.
    const regionInputError =
      (rawLanguage && !language) || (typeof spec?.locale === "string" && spec.locale.trim() && !locale)
        ? "区域设置未生效（语言）：配置的语言/区域格式无效，已回退宿主机语言"
        : "";
    const viewport = validViewport(spec?.viewport);
    const webrtcPolicy =
      spec?.webrtc_policy === "disabled" || spec?.webrtc_policy === "disable_non_proxied_udp"
        ? spec.webrtc_policy
        : "";
    const urls = Array.isArray(spec?.startup_urls)
      ? spec.startup_urls.map(validProfileURL).filter(Boolean).slice(0, 8)
      : [];
    if (!urls.length) urls.push("https://www.bing.com/");

    const existing = this.profiles.get(id);
    if (existing) {
      if (existing.route === route && existing.targets.size > 0) {
       // Remember the region the live tabs actually run: if activation
       // fails below, the entry already carries the new settings while
       // the tabs keep the old overrides, and that gap must be surfaced
       // instead of list() reporting the new region as applied.
       const previousRegion = JSON.stringify([
         existing.timezone || "",
         existing.language || "",
         existing.locale || "",
         existing.viewport || null,
       ]);
       const nextRegion = JSON.stringify([timezone, language, locale, viewport]);
       // Re-verify download isolation BEFORE activating/replaying: if the
       // leaf was swapped and even deny cannot be enforced, fail here
       // instead of handing the user a live window on the old path.
       existing.downloadsIsolated = false; existing.downloadsDenied = false;
       try {
        const downloads = await this.ensureDownloadIsolation(id, existing.browserContextId);
        existing.downloadsIsolated = downloads.downloadsIsolated;
        existing.downloadsDenied = downloads.downloadsDenied;
        existing.downloadsReason = downloads.downloadsReason || "";
       } catch (error) {
        existing.downloadsReason = "deny_failed";
        // Dead context: deny fails because there is nothing to deny.
        // Confirm gone and let the rebuild path below handle it instead
        // of bricking reuse forever.
        let gone = false;
        try {
          const infos = targetInfosOf(await this.cdp("Target.getTargets", {}, undefined, this.commandTimeout));
          gone = !infos.some((t) => t.type === "page" && t.browserContextId === existing.browserContextId);
        } catch {}
        if (!gone) {
          // Old allowAndName may still be in effect on the live window
          // and the swapped path resolves at download time: retaining
          // the window leaves it downloadable into the link target.
          // Close it (persisting cookies) before reporting failure.
          try { await this.closeLocked(id); }
          catch (closeError) {
            throw new Error("浏览器档案下载隔离失效且无法禁止下载，关闭窗口也失败，窗口可能仍可下载，请重试");
          }
          throw new Error("浏览器档案下载隔离失效且无法禁止下载，已关闭窗口，请重试");
        }
        existing.downloadsIsolated = false; existing.downloadsDenied = true;
       }
       try {
        // Stale can flip during the long download-isolation verify;
        // do not mutate settings/activate after host told user it failed.
        this.throwIfStale(stale);
        existing.name = name;
        existing.number = number;
        existing.timezone = timezone;
        existing.language = language;
        existing.locale = locale;
        existing.regionInputError = regionInputError;
        existing.viewport = viewport;
        existing.webrtcPolicy = webrtcPolicy;
        if (previousRegion !== nextRegion) existing.regionGeneration = (existing.regionGeneration || 0) + 1;
        let firstTab = [...existing.targets].at(-1);
        // The last tracked tab may have died without its destroy notice
        // reaching us while other tabs in the context are still alive.
        // Verify against live targets first: prune dead tracking records
        // and activate a live tab instead of failing every reuse attempt
        // on the dead one. Only ids tracked before the query are pruned,
        // so a popup registered while it is in flight is kept. If the
        // query itself fails, fall back to activating the last tracked tab.
        const trackedBefore = [...existing.targets];
        try {
          const targetInfos = targetInfosOf(await this.cdp("Target.getTargets", {}, undefined, this.commandTimeout));
          const liveIds = targetInfos
            .filter((target) => target.type === "page" && target.browserContextId === existing.browserContextId)
            .map((target) => target.targetId);
          if (!liveIds.length) throw new Error("profile window gone");
          for (const targetId of trackedBefore) {
            if (!liveIds.includes(targetId)) {
              existing.targets.delete(targetId);
              // Its destroy notice never arrived, so targetClosed() never
              // cleared this tab's override error; drop it with the tab or
              // the stale warning sticks even after a successful replay.
              existing.overrideErrors.delete(targetId);
              existing.navigationErrors.delete(targetId);
              existing.navigationUrls?.delete(targetId);
              this.dropReplaySession(existing, targetId);
              this.rememberDestroyed(targetId);
              existing.navTokens?.delete(targetId);
              this.ownership.releaseId(targetId, "profile:" + existing.id);
              if (this.targets.get(targetId) === existing) this.targets.delete(targetId);
            }
          }
          const adoptedIds = liveIds.filter((targetId) => {
            if (this.destroyedIds.has(targetId)) return false;
            const owner = this.targets.get(targetId);
            if (owner && owner !== existing) return false;
            return Boolean(this.ownership.adopt(targetId, "profile:" + existing.id, { stealFrom: ["agent:normal"] }));
          });
          if (!adoptedIds.length) throw new Error("profile window gone");
          for (const targetId of trackedBefore) {
            if (!adoptedIds.includes(targetId)) {
              existing.targets.delete(targetId);
              existing.overrideErrors.delete(targetId);
              existing.navigationErrors.delete(targetId);
              existing.navigationUrls?.delete(targetId);
              existing.navTokens?.delete(targetId);
              this.dropReplaySession(existing, targetId);
              this.ownership.releaseId(targetId, "profile:" + existing.id);
              if (this.targets.get(targetId) === existing) this.targets.delete(targetId);
            }
          }
          for (const targetId of adoptedIds) {
            existing.targets.add(targetId);
            this.targets.set(targetId, existing);
          }
          firstTab = trackedBefore.filter((targetId) => adoptedIds.includes(targetId)).at(-1) || adoptedIds.at(-1);
        } catch (verifyError) {
          if (verifyError?.message === "profile window gone") throw verifyError;
          console.error(`Profile reuse live-tab check failed: ${formatCDPDiagnostic(verifyError)}`);
        }
        // Stale can flip during getTargets; do not activate/replay/
        // navigate for a request the host already told the user failed
        // (wave31; wave28 covered only the fresh-open path).
        this.throwIfStale(stale);
        const sessionId = requireId(
          await activateTab({ targetId: firstTab, browserContextId: existing.browserContextId, type: "page", reuse: true }),
          "activateTab",
        );
        this.throwIfStale(stale);
        // Replay region/viewport overrides so updated settings take effect
        // on the already-running profile instead of only being recorded.
        // Every live tab needs the replay, not just the activated one:
        // background tabs would otherwise keep the old timezone/locale/
        // viewport while list() reports the new settings. Attach to each
        // background tab directly (no focus change) and cache the session
        // so repeated reuses do not pile up sessions; a tab that cannot
        // be reached keeps its stale region, so record that as an
        // override error instead of failing the whole reuse.
        await this.applySession(firstTab, sessionId);
        // The navigation warning tells the user to retry opening the
        // profile; make that retry real: re-navigate the startup page
        // once so a recovered network clears the warning instead of it
        // sticking forever (manual navigation never cleared it either).
        if (existing.navigationErrors.size && urls.length) {
          // Retry each failed tab on its own startup URL; navigating the
          // last tab to urls[0] hijacked a healthy page and left the
          // failed tab's warning stuck forever.
          for (const targetId of [...existing.navigationErrors.keys()]) {
            if (!existing.targets.has(targetId)) { existing.navigationErrors.delete(targetId); existing.navigationUrls?.delete(targetId); continue; }
            const url = existing.navigationUrls?.get(targetId) || urls[0];
            let tabSession = targetId === firstTab ? sessionId : existing.replaySessions?.get(targetId);
            if (!tabSession) {
              try {
                const attached = await this.cdp("Target.attachToTarget", { targetId, flatten: true }, undefined, this.commandTimeout);
                tabSession = requireId(attached?.sessionId, "Target.attachToTarget");
                existing.replaySessions?.set(targetId, tabSession);
              } catch { continue; }
            }
            this.throwIfStale(stale);
            existing.navigationErrors.delete(targetId);
            existing.navigationUrls?.delete(targetId);
            await this.navigate(url, tabSession, existing, targetId);
          }
        }
        for (const targetId of [...existing.targets]) {
          if (targetId === firstTab) continue;
          this.throwIfStale(stale);
          try {
            let replaySessionId = existing.replaySessions?.get(targetId);
            if (!replaySessionId) {
              const attached = await this.cdp(
                "Target.attachToTarget",
                { targetId, flatten: true },
                undefined,
                this.commandTimeout,
              );
              replaySessionId = requireId(attached?.sessionId, "Target.attachToTarget");
              existing.replaySessions?.set(targetId, replaySessionId);
            }
            await this.applySession(targetId, replaySessionId);
            // A failed replay may mean the cached session died; drop it
            // so the next reuse attaches fresh instead of retrying a
            // dead session forever.
            if (existing.overrideErrors.has(targetId)) this.dropReplaySession(existing, targetId);
          } catch (error) {
            console.error(`Profile settings replay failed: ${formatCDPDiagnostic(error)}`);
            this.dropReplaySession(existing, targetId);
            if (existing.targets.has(targetId)) {
              existing.overrideErrors.set(
                targetId,
                "区域设置未生效（后台标签页未能更新），页面可能显示旧的时区/语言/视口，请重试打开档案",
              );
            }
          }
        }
        this.throwIfStale(stale);
        return {
          id,
          running: true,
          tab_id: firstTab,
          tab_count: existing.targets.size,
          route_id: existing.route,
          cookie_save_error: existing.cookieSaveError || "",
          cookie_save_error_code: existing.cookieSaveErrorCode || "",
          session_override_error: this.sessionOverrideError(existing),
          navigation_error: this.navigationError(existing),
          dropped_partitioned_cookies: existing.droppedPartitionedCookies || 0,
          downloads_isolated: existing.downloadsIsolated,
          downloads_denied: Boolean(existing.downloadsDenied),
          reused: true,
        };
       } catch (error) {
        if (error?.code === "browser_stale") {
          // Settings were already rewritten above; if the region
          // changed but replay was cut short, surface the gap instead
          // of list() reporting the new region as applied (wave31).
          if (previousRegion !== nextRegion && this.profiles.get(id) === existing) {
            existing.regionGeneration = (existing.regionGeneration || 0) + 1;
            for (const targetId of existing.targets) {
              existing.overrideErrors.set(
                targetId,
                "区域设置未生效（档案激活失败，新设置尚未应用到打开的标签页），页面可能显示旧的时区/语言/视口，请重试打开档案",
              );
            }
          }
          throw error;
        }
        // Activation can fail transiently (timeout) while the window is
        // still alive with unsaved content. Only rebuild when the old
        // window is confirmed gone; otherwise keep the profile and fail
        // honestly so the caller can retry.
        let confirmedGone = false;
        try {
          const targetInfos = targetInfosOf(await this.cdp("Target.getTargets", {}, undefined, this.commandTimeout));
          // Page targets only, matching the live-tab check above: a
          // leftover service worker in the context is not a window, and
          // counting it vetoes every rebuild forever. The context itself
          // is disposed (or orphan-retried) by closeLocked below.
          confirmedGone = !targetInfos.some(
            (target) => target.type === "page" && (target.browserContextId === existing.browserContextId || existing.targets.has(target.targetId)),
          );
        } catch (verifyError) {
          console.error(`Profile reuse verification failed: ${formatCDPDiagnostic(verifyError)}`);
        }
        if (!confirmedGone) {
          if (previousRegion !== nextRegion) {
            existing.regionGeneration = (existing.regionGeneration || 0) + 1;
            for (const targetId of existing.targets) {
              existing.overrideErrors.set(
                targetId,
                "区域设置未生效（档案激活失败，新设置尚未应用到打开的标签页），页面可能显示旧的时区/语言/视口，请重试打开档案",
              );
            }
          }
          throw new Error("浏览器档案激活失败，旧窗口可能仍在运行，已保留档案，请重试");
        }
        console.error(`Profile reuse failed, window confirmed gone, rebuilding: ${formatCDPDiagnostic(error)}`);
        // The context may still be alive even though its pages are gone;
        // try to persist cookies before disposing instead of discarding
        // login state set since the last save.
        await this.persistCookies(existing).catch(() => { rebuildSaveError = existing.cookieSaveError; rebuildSaveErrorCode = existing.cookieSaveErrorCode || ""; });
        await this.closeLocked(id, { persistCookies: false });
       }
      } else {
        this.throwIfStale(stale);
        await this.closeLocked(id);
      }
    }

    let stage = "init";
    let proxy = null;
    let browserContextId = "";
    let contextToken = null;
    try {
      this.throwIfStale(stale);
      if (route) {
        stage = "route-proxy";
        proxy = await profileRouteProxy(route);
      }
      stage = "create-context";
      const created = await this.cdp(
        "Target.createBrowserContext",
        { disposeOnDetach: true, ...proxy?.options },
        undefined,
        this.commandTimeout,
      );
      browserContextId = requireId(created?.browserContextId, "Target.createBrowserContext");
      if (this.contexts.has(browserContextId) || this.orphanContexts.has(browserContextId)) throw new Error("Target.createBrowserContext returned duplicate id");
      // Synchronous reservation before any await: concurrent opens of
      // other profiles (or login/private/audit) handed the same id must
      // fail closed here, not share the context and cross-save cookies.
      contextToken = this.ownership.claim(browserContextId, "profile:" + id, { kind: "context" });
      // Stale check AFTER claim: flipping before claim leaked the live
      // context (catch only disposes claimed contexts) (wave29).
      this.throwIfStale(stale);

      stage = "deny-downloads";
      const { downloadsIsolated, downloadsDenied, downloadsReason } = await this.ensureDownloadIsolation(id, browserContextId);

      stage = "load-cookies";
      const restored = await this.cookies.load(id);
      if (!Array.isArray(restored)) throw new Error("cookie load malformed");
      if (restored.length) {
        await this.cdp("Storage.setCookies", { browserContextId, cookies: restored }, undefined, this.commandTimeout);
      }

      const entry = {
        id,
        name,
        number,
        route,
        timezone,
        language,
        locale,
        regionInputError,
        viewport,
        webrtcPolicy,
        browserContextId,
        proxy,
        cookieCount: restored.length,
        cookieSaveError: "",
        overrideErrors: new Map(),
        navigationErrors: new Map(),
        navigationUrls: new Map(),
        replaySessions: new Map(),
        droppedPartitionedCookies: 0,
        downloadsIsolated,
        downloadsDenied,
        downloadsReason: downloadsReason || "",
        regionGeneration: 0,
        openedAt: new Date().toISOString(),
        targets: new Set(),
      };
      entry.contextToken = contextToken;
      this.profiles.set(id, entry);
      this.contexts.set(browserContextId, entry);
      // A fresh window supersedes stale errors, except a save that failed
      // during this very open's rebuild: that loss must stay visible.
      if (rebuildSaveError) {
        entry.cookieSaveError = rebuildSaveError;
        entry.cookieSaveErrorCode = rebuildSaveErrorCode;
        this.cookieSaveErrors.set(id, entry.cookieSaveError);
        if (entry.cookieSaveErrorCode) this.cookieSaveErrorCodes.set(id, entry.cookieSaveErrorCode);
      }

      let firstTargetId = "";
      for (let i = 0; i < urls.length; i++) {
        this.throwIfStale(stale);
        stage = "create-target";
        // Snapshot tracked ids before the call: the targetCreated
        // discovery event can arrive before the createTarget reply, and
        // tab() then adopts the new tab into this entry first. That is
        // our own tab, not a duplicate; an id tracked before the call
        // (or owned by another entry) still fails closed.
        const knownBeforeCreate = new Set(this.targets.keys());
        const createdTarget = await this.cdp(
          "Target.createTarget",
          { browserContextId, url: "about:blank", newWindow: i === 0 },
          undefined,
          this.commandTimeout,
        );
        const targetId = requireId(createdTarget?.targetId, "Target.createTarget");
        const existingOwner = this.targets.get(targetId);
        if ((existingOwner && (existingOwner !== entry || knownBeforeCreate.has(targetId))) || this.destroyedIds.has(targetId)) throw new Error("Target.createTarget returned duplicate id");
        this.ownership.claim(targetId, "profile:" + id);
        this.ownership.claim(targetId, "profile:" + id);
        entry.targets.add(targetId);
        this.targets.set(targetId, entry);
        if (i === 0) firstTargetId = targetId;

        this.throwIfStale(stale);
        stage = "activate-target";
        const sessionId = requireId(
          await activateTab({
            targetId,
            browserContextId,
            type: "page",
            url: urls[i],
            focus: i === 0,
          }),
          "activateTab",
        );
        // Stale flipping during activate/apply must not land the
        // navigation or a success reply; catch rolls the window back.
        this.throwIfStale(stale);
        await this.applySession(targetId, sessionId);
        this.throwIfStale(stale);
        stage = "navigate";
        await this.navigate(urls[i], sessionId, entry, targetId);
      }
      this.throwIfStale(stale);

      // Only a successful open supersedes the prior save warning; a
      // failed reopen must not erase it.
      if (!rebuildSaveError) { this.cookieSaveErrors.delete(id); this.cookieSaveErrorCodes.delete(id); }
      return {
        id,
        running: true,
        tab_id: firstTargetId,
        tab_count: entry.targets.size,
        route_id: route,
        cookie_count: entry.cookieCount,
        cookie_save_error: entry.cookieSaveError || "",
        cookie_save_error_code: entry.cookieSaveErrorCode || "",
        session_override_error: this.sessionOverrideError(entry),
        navigation_error: this.navigationError(entry),
        downloads_isolated: downloadsIsolated,
        downloads_denied: downloadsDenied,
      };
    } catch (error) {
      console.error(`Profile browser open failed (stage=${stage}): ${formatCDPDiagnostic(error)}`);
      if (this.profiles.has(id)) {
        const cleaned = await this.closeLocked(id, { persistCookies: false }).then(() => true, () => false);
        if (!cleaned) throw new Error("浏览器档案未能打开，旧窗口可能仍在运行，已保留档案，请重试");
      } else {
        // Only dispose a context we claimed: a duplicate id belongs to
        // another owner and disposing it would kill the victim.
        if (contextToken && browserContextId && !this.contexts.has(browserContextId) && !this.orphanContexts.has(browserContextId)) {
          await this.cdp("Target.disposeBrowserContext", { browserContextId }).then(
            () => this.ownership.release(contextToken),
            () => { this.addOrphanContext(browserContextId); });
        }
        proxy?.close();
      }
      const failure = new Error(error?.code === "ENOSPC" || error?.code === "EDQUOT" ? "客机磁盘空间不足，浏览器档案未能打开" : "浏览器档案未能打开");
      if (error?.code) failure.code = error.code;
      throw failure;
    }
  }

  async navigate(url, sessionId, entry, targetId) {
    entry.navTokens = entry.navTokens || new Map();
    // Entry-monotonic token: per-target tokens are pruned on close, and
    // recounting from 1 would let a late callback from the previous
    // navigation match (and clear/write) the new navigation's warning.
    entry.navSeq = (entry.navSeq || 0) + 1;
    const navToken = entry.navSeq;
    entry.navTokens.set(targetId, navToken);
    const navigation = Promise.resolve(this.cdp("Page.navigate", { url }, sessionId, this.navigateTimeout));
    // Page.navigate resolves with errorText when the page itself fails to
    // load (dead route proxy, DNS failure): the tab sits on an error page
    // while open() would otherwise report a clean success. Record it per
    // tab and surface it in open()/list(), keeping the live window for the
    // user to retry from. Only record against a tab still tracked, so a
    // failure landing after the tab closed leaves no stale warning.
    const record = (detail) => {
      if (entry?.navTokens?.get(targetId) !== navToken) return;
      if (!entry?.targets.has(targetId) || this.profiles.get(entry.id) !== entry) return;
      entry.navigationErrors.set(
        targetId,
        `启动页面未能打开${detail ? `（${detail}）` : ""}，请检查网络或出口后重试`,
      );
      (entry.navigationUrls ||= new Map()).set(targetId, url);
    };
    let deferred = false;
    let waitTimer;
    let result;
    try {
      result = await Promise.race([
        navigation,
        new Promise((resolve) => {
          waitTimer = setTimeout(() => {
            deferred = true;
            resolve();
          }, this.navigateWait);
          waitTimer.unref?.();
        }),
      ]);
    } catch (error) {
      // Page.navigate can also reject outright (CDP timeout, session
      // hiccup) before the wait elapses. Treat it like errorText: keep
      // the live window and surface navigation_error instead of letting
      // the rejection tear the whole profile down in openLocked.
      console.error(`Profile navigation failed: ${formatCDPDiagnostic(error)}`);
      record("");
      return;
    } finally {
      clearTimeout(waitTimer);
    }
    if (deferred) {
      void navigation.then(
        (late) => {
          if (late?.errorText) record(String(late.errorText).slice(0, 120));
          else if (typeof late?.frameId !== "string" || !late.frameId) record("");
          else if (entry.navTokens?.get(targetId) === navToken) { entry.navigationErrors.delete(targetId); entry.navigationUrls?.delete(targetId); }
        },
        (error) => {
          console.error(`Profile navigation failed after handoff: ${formatCDPDiagnostic(error)}`);
          record("");
        },
      );
    } else if (result?.errorText) {
      record(String(result.errorText).slice(0, 120));
    } else if (typeof result?.frameId !== "string" || !result.frameId) {
      record("");
    } else if (entry.navTokens?.get(targetId) === navToken) {
      entry.navigationErrors.delete(targetId);
      entry.navigationUrls?.delete(targetId);
    }
  }

  async persistCookies(entry) {
    try {
      const result = await this.cdp(
        "Storage.getCookies",
        { browserContextId: entry.browserContextId },
        undefined,
        this.commandTimeout,
      );
      // A truncated reply without a cookies array is not evidence of an
      // empty jar: treating it as [] would overwrite saved login state.
      if (!Array.isArray(result?.cookies)) throw new Error("Storage.getCookies response malformed");
      const { cookies: serialized, droppedPartitioned } = serializeCookies(result.cookies);
      entry.droppedPartitionedCookies = droppedPartitioned;
      await this.cookies.save(entry.id, serialized);
      entry.cookieCount = serialized.length;
      entry.cookieSaveError = "";
      entry.cookieSaveErrorCode = "";
      this.cookieSaveErrors.delete(entry.id);
      this.cookieSaveErrorCodes.delete(entry.id);
    } catch (error) {
      entry.cookieSaveError = error?.code === "ENOSPC" || error?.code === "EDQUOT"
        ? "Cookie 保存失败（客机磁盘空间不足），登录状态可能未保留"
        : "Cookie 保存失败，登录状态可能未保留";
      entry.cookieSaveErrorCode = String(error?.code || "").slice(0, 64);
      if (entry.cookieSaveErrorCode) this.cookieSaveErrorCodes.set(entry.id, entry.cookieSaveErrorCode); else this.cookieSaveErrorCodes.delete(entry.id);
      this.cookieSaveErrors.delete(entry.id);
      this.cookieSaveErrors.set(entry.id, entry.cookieSaveError);
      // Bounded: error-only records for profiles never reopened would
      // otherwise grow list() without limit. Keep the most recent 128.
      while (this.cookieSaveErrors.size > 128) {
        const evicted = this.cookieSaveErrors.keys().next().value;
        this.cookieSaveErrors.delete(evicted);
        this.cookieSaveErrorCodes.delete(evicted);
      }
      console.error(`Profile cookie save failed: ${formatCDPDiagnostic(error)}`);
      throw error;
    }
  }

  schedulePersistRetry(entry, generation, delay, attempt = 0) {
    if (entry.persistTimer) return;
    // Bounded retries with backoff: a persistent failure (ENOSPC, malformed
    // getCookies) previously retried every throttle interval forever,
    // hammering a full disk and the profile queue. The save error stays
    // recorded after the cap; close/reopen still attempts a fresh persist.
    if (attempt >= 5) return;
    entry.persistTimer = setTimeout(() => {
      entry.persistTimer = null;
      void this.enqueue(entry.id, async () => {
        if (this.profiles.get(entry.id) !== entry || (entry.persistGeneration || 0) !== generation || !entry.targets.size) return;
        entry.lastPersistAt = Date.now();
        await this.persistCookies(entry).catch(() => {
          // Keep lastPersistAt at the failed attempt: clearing it let the
          // next tab close persist immediately, defeating throttle/backoff
          // and hammering a full disk on every close.
          const backoff = Math.min(30000, this.persistThrottleMs * 2 ** attempt);
          this.schedulePersistRetry(entry, generation, backoff, attempt + 1);
        });
      }, { force: true }).catch(() => {});
    }, delay);
    entry.persistTimer.unref?.();
  }

  async targetClosed(targetId) {
    const known = this.targets.get(targetId);
    if (!known) { this.rememberDestroyed(targetId); return; }
    // Serialize with open/close/rotate/remove for this profile: an
    // in-flight cookie persist must not land after a rotate/remove wipe
    // and resurrect the old identity, and a late close notice must not
    // kill a window opened after it.
    this.rememberDestroyed(targetId);
    return this.enqueue(known.id, async () => {
      const entry = this.targets.get(targetId);
      if (entry !== known) { this.rememberDestroyed(targetId); return; }
      if (!entry || this.profiles.get(entry.id) !== entry) return;
      this.rememberDestroyed(targetId);
      this.targets.delete(targetId);
      entry.targets.delete(targetId);
      entry.overrideErrors.delete(targetId);
      entry.navigationErrors.delete(targetId);
      entry.navigationUrls?.delete(targetId);
      entry.replaySessions?.delete(targetId);
      entry.navTokens?.delete(targetId);
      this.ownership.releaseId(targetId, "profile:" + entry.id);
      if (entry.targets.size === 0) {
        await this.closeLocked(entry.id, { persistCookies: true });
      } else {
        // Insurance snapshot, throttled: closing N tabs used to do N
        // full getCookies+encrypt+write of the same jar. Leading write
        // immediate, window closes coalesce into one trailing write.
        const now = Date.now();
        if (!entry.persistTimer && (!entry.lastPersistAt || now - entry.lastPersistAt >= this.persistThrottleMs)) {
          entry.lastPersistAt = now;
          await this.persistCookies(entry).catch(() => {
            // Insurance snapshot failed: retry after the window instead of
            // waiting for the next tab close. Keep lastPersistAt so later
            // closes inside the window stay throttled (coalesced into the
            // scheduled retry) instead of re-persisting on every close.
            this.schedulePersistRetry(entry, entry.persistGeneration || 0, this.persistThrottleMs);
          });
        } else {
          // Trailing coalesced write: on failure schedulePersistRetry
          // retries instead of silently dropping the snapshot.
          this.schedulePersistRetry(entry, entry.persistGeneration || 0, this.persistThrottleMs - (now - entry.lastPersistAt));
        }
      }
    }, { force: true });
  }

  async close(id, options = {}) {
    if (!idPattern.test(id)) throw new Error("浏览器档案无效");
    // Cleanup must not be dropped by the queue cap (internal force
    // notices can fill it): same rule as targetClosed/shutdown.
    return this.enqueue(id, () => this.closeLocked(id, options), { force: true });
  }

  async closeLocked(id, { persistCookies = true } = {}) {
    if (!idPattern.test(id)) throw new Error("浏览器档案无效");
    const entry = this.profiles.get(id);
    if (!entry) return;
    // Do NOT cancel pending persist retries yet: if close fails the
    // entry stays live and cancelling here silently kills the bounded
    // retry/trailing snapshot, freezing login state unpersisted until
    // the next manual action (wave31). Cancellation happens after
    // closure is confirmed below; a retry queued meanwhile is dropped
    // by its entry-identity guard once the entry is gone.
    let saveError = null;
    if (persistCookies) {
      // Dispose destroys the cookie source: one retry before giving up.
      await this.persistCookies(entry).catch(async () => {
        await this.persistCookies(entry).catch((error) => { saveError = error; });
      });
    }
    // The old window must be confirmed gone before tracking records are
    // dropped; otherwise rotate/remove could report success while the old
    // identity is still running. On failure the entry (and its proxy) stay
    // registered so the caller can retry.
    let confirmedClosed = false;
    let disposeFailed = false;
    const residualIds = new Set();
    // disposeBrowserContext closes every page in the context, so the
    // foreign-owned-page rule from the failure path below must also
    // gate the success path: check for a foreign blocker BEFORE
    // disposing, and fail closed (entry retained, nothing closed)
    // instead of killing another owner's page and reporting success.
    // A getTargets error is not evidence of a foreign page; log it and
    // fall through to dispose rather than bricking every close on a
    // verification outage.
    let foreignBlocker = false;
    try {
      const targetInfos = targetInfosOf(await this.cdp("Target.getTargets", {}, undefined, this.commandTimeout));
      foreignBlocker = targetInfos.some(
        (target) =>
          target.type === "page" &&
          (target.browserContextId === entry.browserContextId || entry.targets.has(target.targetId)) &&
          this.ownership.ownerOf(target.targetId) &&
          !this.ownership.isOwner(target.targetId, "profile:" + entry.id),
      );
    } catch (verifyError) {
      console.error(`Profile close pre-check failed: ${formatCDPDiagnostic(verifyError)}`);
    }
    if (foreignBlocker) {
      throw new Error(
        "浏览器档案关闭失败，旧窗口可能仍在运行，已保留追踪记录，请重试" +
          (saveError ? "；且 Cookie 保存失败，登录状态可能未保留" : ""),
      );
    }
    try {
      await this.cdp("Target.disposeBrowserContext", { browserContextId: entry.browserContextId }, undefined, this.commandTimeout);
      confirmedClosed = true;
    } catch (disposeError) {
      disposeFailed = true;
      console.error(`Profile context dispose failed: ${formatCDPDiagnostic(disposeError)}`);
      // Close tracked tabs plus any untracked tabs still in this context
      // (opened by the user, never tagged), then verify; a residual tab
      // must not make every retry fail forever.
      for (let round = 0; round < 3 && !confirmedClosed; round++) {
        let residual = [...entry.targets];
        try {
          const targetInfos = targetInfosOf(await this.cdp("Target.getTargets", {}, undefined, this.commandTimeout));
          // Blocker != closable: a foreign-owned page inside this
          // context shares its storage partition, so it blocks close
          // confirmation, but must never be closed by us.
          const blockers = targetInfos.filter((target) => target.type === "page" && (target.browserContextId === entry.browserContextId || entry.targets.has(target.targetId)));
          residual = blockers
            .filter((target) => !this.ownership.ownerOf(target.targetId) || this.ownership.isOwner(target.targetId, "profile:" + entry.id))
            .map((target) => target.targetId);
          if (!blockers.length) {
            confirmedClosed = true;
            break;
          }
        } catch (verifyError) {
          console.error(`Profile close verification failed: ${formatCDPDiagnostic(verifyError)}`);
          break;
        }
        for (const targetId of residual) residualIds.add(targetId);
        // A fulfilled closeTarget is not proof the tab died (success:false
        // or a beforeunload veto leaves it live): tombstoning it here would
        // make every later reuse skip the still-live tab and fail forever.
        // Tombstones are written below only after getTargets confirms the
        // residual tabs are actually gone.
        await Promise.allSettled(
          residual.map((targetId) => this.cdp("Target.closeTarget", { targetId }, undefined, this.commandTimeout)),
        );
      }
      if (!confirmedClosed) {
        try {
          const targetInfos = targetInfosOf(await this.cdp("Target.getTargets", {}, undefined, this.commandTimeout));
          confirmedClosed = !targetInfos.some(
            // Page targets only: a leftover service worker is not a
            // window; the orphan dispose retry below owns the context.
            (target) => target.type === "page" && (target.browserContextId === entry.browserContextId || entry.targets.has(target.targetId)),
          );
        } catch (verifyError) {
          console.error(`Profile close verification failed: ${formatCDPDiagnostic(verifyError)}`);
        }
      }
    }
    if (!confirmedClosed) {
      throw new Error(
        "浏览器档案关闭失败，旧窗口可能仍在运行，已保留追踪记录，请重试" +
          (saveError ? "；且 Cookie 保存失败，登录状态可能未保留" : ""),
      );
    }
    entry.persistGeneration = (entry.persistGeneration || 0) + 1;
    if (entry.persistTimer) { clearTimeout(entry.persistTimer); entry.persistTimer = null; }
    // Closure is confirmed: now tombstone residual tabs (including
    // untracked ones entry.targets never held) so a late tab-state
    // snapshot cannot resurrect them.
    for (const targetId of residualIds) this.rememberDestroyed(targetId);
    if (disposeFailed) {
      // Tabs are gone but the context storage partition may live on:
      // retry dispose once, else register orphan for shutdown/open retry.
      try { await this.cdp("Target.disposeBrowserContext", { browserContextId: entry.browserContextId }, undefined, this.commandTimeout); }
      catch { this.addOrphanContext(entry.browserContextId); }
    }
    this.profiles.delete(id);
    this.contexts.delete(entry.browserContextId);
    if (!this.orphanContexts.has(entry.browserContextId)) this.ownership.release(entry.contextToken);
    for (const targetId of entry.targets) this.ownership.releaseId(targetId, "profile:" + id);
    for (const targetId of entry.targets) {
      this.rememberDestroyed(targetId);
      if (this.targets.get(targetId) === entry) this.targets.delete(targetId);
    }
    // Clear per-entry tables so late callbacks cannot write into a dead
    // entry and pass their still-tracked guards.
    entry.targets.clear();
    entry.overrideErrors.clear();
    entry.navigationErrors.clear();
    entry.navigationUrls?.clear();
    entry.replaySessions?.clear();
    entry.navTokens?.clear();
    entry.proxy?.close();
    if (saveError) {
      throw new Error("浏览器档案已关闭，但 Cookie 保存失败，登录状态可能未保留");
    }
  }

  async wipeCookieFile(id) {
    if (!idPattern.test(id)) throw new Error("浏览器档案无效");
    const file = join(this.cookies.directory, id);
    await removeAndVerify(file, { force: true });
    // Crash-residual save temp files (<id>.<uuid>) and quarantined
    // corrupt jars (<id>.corrupt-<ts>, from load()) hold the same
    // encrypted identity; rotate/remove must not leave it on disk.
    const { readdir } = await import("node:fs/promises");
    const names = await readdir(this.cookies.directory).catch((e) => { if (e?.code === "ENOENT") return []; throw e; });
    for (const name of names) {
      if (name.startsWith(id + ".") && (/^[a-f0-9-]{36}$/.test(name.slice(id.length + 1)) || /^corrupt-\d+$/.test(name.slice(id.length + 1)))) {
        await removeAndVerify(join(this.cookies.directory, name), { force: true });
      }
    }
  }

  throwIfStale(stale) {
    if (stale?.()) { const e = new Error("浏览器操作已过期，请重试"); e.code = "browser_stale"; throw e; }
  }

  async rotate(id, { stale } = {}) {
    if (!idPattern.test(id)) throw new Error("浏览器档案无效");
    if (this.shuttingDown) throw new Error("浏览器正在退出，无法轮换档案");
    return this.enqueue(id, async () => {
      await this.closeLocked(id, { persistCookies: false });
      // Stale can flip during the long close; re-check before the
      // destructive wipe so a host-timed-out rotate does not delete
      // the jar after the user was told it failed.
      this.throwIfStale(stale);
      await this.wipeCookieFile(id);
      this.cookieSaveErrors.delete(id); this.cookieSaveErrorCodes.delete(id);
    }, { stale });
  }

  async remove(id, { stale } = {}) {
    if (!idPattern.test(id)) throw new Error("浏览器档案无效");
    if (this.shuttingDown) throw new Error("浏览器正在退出，无法删除档案");
    return this.enqueue(id, async () => {
      // Pin the download base by fd before destroying identity: a
      // rejected remove must leave cookies/profile intact for retry,
      // and deleting by path after the long close followed a base
      // swapped for a symlink in the window (TOCTOU). ENOENT pins
      // "nothing to delete" instead of re-resolving the path later.
      let baseHandle = null;
      if (this.downloadBase) {
        try {
          baseHandle = await open(this.downloadBase, fsConstants.O_RDONLY | fsConstants.O_DIRECTORY | (fsConstants.O_NOFOLLOW || 0));
        } catch (e) {
          if (e?.code === "ENOENT") baseHandle = null;
          else if (e?.code === "ELOOP" || e?.code === "ENOTDIR") throw new Error("下载目录不安全，已拒绝删除");
          else throw e;
        }
      }
      try {
        await this.closeLocked(id, { persistCookies: false });
        this.throwIfStale(stale);
        await this.wipeCookieFile(id);
        this.cookieSaveErrors.delete(id); this.cookieSaveErrorCodes.delete(id);
        if (baseHandle) {
          // /proc/self/fd pins the validated inode; leaf/nested symlinks
          // are unlinked, not followed, by rm. Fall back to a dev/ino
          // recheck where procfs is unavailable.
          const leaf = "profile-" + id;
          const procBase = `/proc/self/fd/${baseHandle.fd}`;
          const procUsable = await access(procBase).then(() => true, () => false);
          if (procUsable) {
            await removeAndVerify(`${procBase}/${leaf}`, { recursive: true, force: true });
          } else {
            const pinned = await baseHandle.stat();
            const now = await lstat(this.downloadBase).catch(() => null);
            if (!now || now.isSymbolicLink() || now.dev !== pinned.dev || now.ino !== pinned.ino) {
              throw new Error("下载目录在删除期间发生变化，已拒绝删除下载文件");
            }
            await removeAndVerify(join(this.downloadBase, leaf), { recursive: true, force: true });
          }
        }
      } finally {
        await baseHandle?.close().catch(() => {});
      }
    }, { stale });
  }

  addOrphanContext(ctx) {
    this.orphanContexts.delete(ctx);
    this.orphanContexts.add(ctx);
    while (this.orphanContexts.size > 64) {
      const evicted = this.orphanContexts.keys().next().value;
      this.orphanContexts.delete(evicted);
      // Evicted orphans are never retried; release the claim or claims
      // grow without bound under a persistent dispose failure.
      const owner = this.ownership.ownerOf(evicted);
      if (owner) this.ownership.releaseId(evicted, owner);
      this.droppedOrphans = (this.droppedOrphans || 0) + 1;
    }
  }

  async retryOrphanContexts() {
    const timeout = Math.min(this.commandTimeout || 12000, 2000);
    await Promise.allSettled([...this.orphanContexts].map(async (ctx) => {
      try { await this.cdp("Target.disposeBrowserContext", { browserContextId: ctx }, undefined, timeout); this.orphanContexts.delete(ctx); const o=this.ownership.ownerOf(ctx); if (o) this.ownership.releaseId(ctx, o); } catch {}
    }));
  }

  async shutdown() {
    this.shuttingDown = true;
    while (this.queues.size) await Promise.allSettled([...this.queues.values()]);
    const ids = [...this.profiles.keys()];
    const results = await Promise.allSettled(ids.map((id) => this.enqueue(id, () => this.closeLocked(id, { persistCookies: true }), { force: true })));
    // Work enqueued during the close batch (late destroy notices, late
    // close/cookie ops) must not run after shutdown returns and races
    // Browser.close/exit or persists after the summary is final.
    for (let round = 0; round < 10 && this.queues.size; round++) {
      await Promise.allSettled([...this.queues.values()]);
    }
    // Report a summary instead of swallowing failures into an
    // id-less log line: the caller (SIGTERM handler) can log which
    // profiles lost login state and exit non-zero. Still never throws,
    // so existing callers that ignore the result are unaffected.
    const failures = [];
    results.forEach((result, index) => {
      if (result.status === "rejected") {
        console.error(`Profile shutdown close failed (profile ${ids[index]}): ${formatCDPDiagnostic(result.reason)}`);
        failures.push({ id: ids[index], error: String(result.reason?.message || result.reason) });
      }
    });
    await this.retryOrphanContexts();
    for (const ctx of this.orphanContexts) failures.push({ id: ctx, error: "orphan browser context dispose failed" });
    if (this.droppedOrphans) failures.push({ id: "orphan-contexts", error: `${this.droppedOrphans} orphan browser contexts dropped (cap) without dispose` });
    return { closed: ids.filter((id) => !failures.some((failure) => failure.id === id)), failures };
  }
}
