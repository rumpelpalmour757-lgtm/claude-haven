import net from "node:net";
import { isAbsolute, join, parse, resolve, sep } from "node:path";
import { access, chmod, lstat, mkdir, open, realpath, rm } from "node:fs/promises";
import { constants as fsConstants } from "node:fs";
import { formatCDPDiagnostic, routeProxy } from "./browser-login.mjs";
import { OwnershipRegistry } from "./browser-ownership.mjs";
import { serializeCookies } from "./browser-cookies.mjs";

const idPattern = /^[a-f0-9]{24}$/;
const langPattern = /^[A-Za-z]{2,3}(?:-[A-Za-z0-9]{2,8})*$/;

function validProfileURL(raw) {
  if (typeof raw !== "string" || !raw || raw.length > 2048) return "";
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

function validViewport(raw) {
  // Strict types (wave45): Number() coercion accepted "1920" and an
  // out-of-range/non-numeric scale silently degraded to 1, so a
  // version-skewed host config opened at the wrong scale with no
  // error anywhere. Absent scale legitimately defaults to 1.
  if (!raw || typeof raw !== "object") return null;
  const { width, height, scale } = raw;
  if (!Number.isInteger(width) || width < 200 || width > 7680) return null;
  if (!Number.isInteger(height) || height < 200 || height > 4320) return null;
  if (scale !== undefined && scale !== null &&
      (typeof scale !== "number" || !Number.isFinite(scale) || scale < 0.5 || scale > 4)) return null;
  return { width, height, scale: scale ?? 1 };
}

// Host locale arrives as a POSIX locale (en_US.UTF-8); CDP wants BCP 47.
function validLocale(raw) {
  if (typeof raw !== "string") return "";
  const candidate = raw.trim().replace(/\.UTF-8$/i, "").replace(/_/g, "-");
  return candidate.length <= 35 && langPattern.test(candidate) ? candidate : "";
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

// Void CDP methods resolve {} on success; a reply with no result at all
// (agent resolves undefined) is malformed, not proof the command landed:
// reading it as success reported downloads isolated/denied, region
// applied, cookies restored and contexts disposed when none was proven.
function requireVoid(result, what) {
  // Arrays and {success:false} are not the {} a void method resolves:
  // reading them as proof reported contexts disposed / downloads
  // denied when nothing was proven (wave42).
  if (!result || typeof result !== "object" || Array.isArray(result) || result.success === false) {
    throw new Error(`${what} response malformed`);
  }
  return result;
}

// Chromium's terminal reply for dispose of an already-gone context:
// retrying can never succeed, so it is proof of disposal, not an
// orphan to retain forever (wave44). Anchored exact match only.
function isUnknownContext(error, ctx) {
  return error?.message === `Failed to find context with id ${ctx}`;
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
  constructor(cdp, cookies, { downloadBase = "", commandTimeout = 12000, navigateTimeout = 25000, navigateWait = 2500, ownership, persistThrottleMs = 1000, shutdownTimeoutMs = 45000, closeGraceMs = 250 } = {}) {
    this.ownership = ownership || new OwnershipRegistry();
    // Timer config is validated like spec fields (wave54): >2^31-1
    // overflowed setTimeout to 1ms and shutdown reported orphan
    // failure without waiting; NaN/negative command/navigate timeouts
    // expired every CDP call instantly.
    const timerMs = (value, fallback, max) =>
      Number.isFinite(value) && value >= 0 && value <= max ? value : fallback;
    this.persistThrottleMs = timerMs(persistThrottleMs, 1000, 60000);
    // Host SIGTERM deadline is 60s (browser-agent); summary must return
    // inside it even if a queued op hangs with no CDP timeout (wave43).
    this.shutdownTimeoutMs = Number.isFinite(shutdownTimeoutMs) && shutdownTimeoutMs > 0
      ? Math.min(shutdownTimeoutMs, 55000) : 45000;
    this.cdp = cdp;
    this.cookies = cookies;
    // Normalize once: trailing "/"/"/." made lstat/open follow a
    // symlinked base the leaf check meant to reject, ".." made the
    // checked directory differ from the join()ed download path, and a
    // relative base is resolved by Chromium against its own cwd, not
    // the agent's. Non-absolute fails closed to no base -> deny.
    // Filesystem root as base would chmod("/") in ensure (wave49):
    // fail closed like a relative base.
    this.downloadBase = typeof downloadBase === "string" && isAbsolute(downloadBase) && resolve(downloadBase) !== parse(resolve(downloadBase)).root ? resolve(downloadBase) : "";
    // Configured-but-invalid (relative/non-string) must not read as
    // "not configured": remove() would skip download deletion and
    // report success leaving data behind (wave44).
    this.downloadBaseInvalid = Boolean(downloadBase) && !this.downloadBase;
    this.commandTimeout = timerMs(commandTimeout, 12000, 120000) || 12000;
    this.navigateTimeout = timerMs(navigateTimeout, 25000, 300000) || 25000;
    this.navigateWait = timerMs(navigateWait, 2500, 60000);
    // Grace between residual closeTarget rounds (wave58), capped so a
    // stuck close still refuses promptly.
    this.closeGraceMs = timerMs(closeGraceMs, 250, 5000);
    this.profiles = new Map();
    this.contexts = new Map();
    this.targets = new Map();
    this.queues = new Map();
    this.applyChains = new Map();
    this.cookieSaveErrors = new Map();
    // Monotonic save-error sequence: shutdown baseline compared error
    // strings, but the message is fixed text, so a drain-time re-failure
    // with the same string read as the pre-existing record (wave43).
    this.cookieSaveErrorSeq = new Map();
    this.cookieSaveErrorCounter = 0;
    this.orphanContexts = new Set();
    // Route proxy of an orphaned context, kept alive until dispose is
    // confirmed (wave50, same model as login orphans): closing it
    // while the context lives frees the loopback port, another
    // profile's proxy can rebind it, and the orphan's residual
    // traffic egresses through the wrong route.
    this.orphanProxies = new Map();
    this.orphanAttemptedAt = new Map();
    this.cookieSaveErrorCodes = new Map();
    // Close-time download deny failures whose dispose then succeeded:
    // the entry is deleted, so without this record list() showed no
    // trace of the escape window deny-first was meant to close (wave55).
    this.downloadDenyErrors = new Set();
    this.queuePending = new Map();
    // Coalesced duplicate cleanup operations (wave60): force enqueue
    // bypasses the cap so cleanup is never dropped (wave31), but a
    // duplicate close/targetClosed behind a blocked queue was retained
    // unboundedly and each copy reran deny/persist/precheck on drain.
    // queueDeduped maps a dedupe key to the in-flight run; queueEpochs
    // counts non-cleanup operations per profile so a close requested
    // after an intervening open/rotate/remove cannot share an earlier
    // close that runs before it.
    this.queueDeduped = new Map();
    this.queueEpochs = new Map();
    // Pending destroy-notice batches per profile (wave70): distinct
    // targetClosed ids each retained a force queue entry behind a
    // blocked queue (wave60 coalesces only same-id duplicates), so
    // notices for many tabs piled up unboundedly and each reran the
    // removal/persist path on drain. One batch per queue epoch holds
    // every notice until it starts; a started batch refuses joins.
    this.targetClosedBatches = new Map();
    // Tombstones for destroyed target ids: a late tab-state snapshot
    // replayed through tab() must not resurrect a dead tab into the
    // tracking tables (no second destroy notice will ever clean it).
    // CDP target ids are not reused, so this cannot false-positive.
    this.destroyedIds = new Map();
    // Tabs adopted via an opener are user popups, never a startup
    // createTarget reply: a faulty reply naming one bypassed the
    // duplicate check and navigated the startup URL into the popup
    // (wave48). Bounded like destroyedIds.
    this.popupTargetIds = new Set();
    this.shuttingDown = false;
  }

  // Serialize open/close/rotate/remove per profile so concurrent calls
  // cannot create duplicate contexts/proxies or race cookie persistence.
  enqueue(id, operation, { force = false, stale, dedupeKey, dedupeAcrossOps = false, cleanup = false } = {}) {
    if (dedupeKey) {
      const existing = this.queueDeduped.get(dedupeKey);
      // epoch null = coalesce across intervening operations (a dead
      // target's duplicate destroy notice is handled by the first run
      // no matter what queued between the notices).
      if (existing && (existing.epoch === null || existing.epoch === (this.queueEpochs.get(id) || 0))) {
        return existing.run;
      }
    }
    const pending = this.queuePending.get(id) || 0;
    if (!force && pending >= 16) {
      const error = new Error("浏览器档案操作进行中，请稍后重试");
      error.code = "profile_busy";
      return Promise.reject(error);
    }
    if (!dedupeKey && !cleanup) {
      // Only an operation that actually queues counts as intervening
      // (wave63): bumping the epoch before the cap check let a
      // profile_busy rejection — which never runs — break close
      // coalescing, so repeating (rejected op + duplicate close)
      // piled force closes up behind a blocked queue unboundedly.
      this.queueEpochs.set(id, (this.queueEpochs.get(id) || 0) + 1);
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
      // After the shutdown deadline summary is final: queued-but-not-
      // started work must not persist/close after it (wave43). Work
      // already running cannot be cancelled; caller exits on summary.
      if (this.shutdownSummaryFinal) { const e = new Error("浏览器退出超时，操作已放弃"); e.code = "shutdown_deadline"; throw e; }
      return operation();
    };
    const run = previous.then(guarded, guarded);
    const tail = run.then(
      () => {},
      () => {},
    );
    this.queues.set(id, tail);
    if (dedupeKey) {
      const record = { run, epoch: dedupeAcrossOps ? null : (this.queueEpochs.get(id) || 0) };
      this.queueDeduped.set(dedupeKey, record);
      const forget = () => { if (this.queueDeduped.get(dedupeKey) === record) this.queueDeduped.delete(dedupeKey); };
      void run.then(forget, forget);
    }
    // Release the slot on run itself, registered before the caller can
    // await it: hanging it off tail freed the slot a microtask after the
    // waiter resumed, so a just-drained queue still rejected profile_busy.
    const releaseSlot = () => {
      const left = (this.queuePending.get(id) || 1) - 1;
      if (left <= 0) { this.queuePending.delete(id); this.queueEpochs.delete(id); }
      else this.queuePending.set(id, left);
      if (this.queues.get(id) === tail) this.queues.delete(id);
    };
    void run.then(releaseSlot, releaseSlot);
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
    if (!entry) {
      // Previous stamp must re-verify current state (wave35): same tab,
      // profile still live, context still matches, ownership not foreign.
      // Stamping blindly bypassed the foreign/context checks above and
      // left an untracked tab classifyTab waved through.
      const prevEntry = previous?.profileId ? this.profiles.get(previous.profileId) : undefined;
      const owner = raw.targetId ? this.ownership.ownerOf(raw.targetId) : undefined;
      if (previous?.profileId && previous.targetId === raw.targetId && prevEntry &&
          (!raw.browserContextId || raw.browserContextId === prevEntry.browserContextId) &&
          (!raw.targetId || !this.ownership.isTombstoned(raw.targetId)) &&
          (!owner || owner === "profile:" + previous.profileId || owner === "agent:normal")) {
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
      // User navigated the tab elsewhere (real http(s) url different
      // from the startup navigation): a deferred Page.navigate failure
      // landing afterwards must not record a warning that reuse then
      // "retries" by hijacking the user's page back to the startup
      // url (wave52). Same for an already-recorded warning.
      if (typeof raw.url === "string" && /^https?:\/\//.test(raw.url)) {
        const pending = entry.navPending?.get(raw.targetId);
        const recorded = entry.navigationUrls?.get(raw.targetId);
        if (pending && pending.url !== raw.url) {
          // A different URL mid-navigation is as often a redirect
          // (http->https, login bounce) as manual navigation: keep the
          // token and mark superseded. record() suppresses only the
          // ERR_ABORTED a superseding navigation produces; a real late
          // failure (timeout/refused after redirect commit) must still
          // warn instead of vanishing (wave53).
          (entry.navSuperseded ||= new Map()).set(raw.targetId, pending.token);
        }
        if (recorded && recorded.url !== raw.url) {
          if (!pending) entry.navTokens?.delete(raw.targetId);
          entry.navigationErrors?.delete(raw.targetId);
          entry.navigationUrls?.delete(raw.targetId);
        }
      }
      if (raw.openerId && !this.targets.has(raw.targetId)) {
        this.popupTargetIds.add(raw.targetId);
        while (this.popupTargetIds.size > 512) this.popupTargetIds.delete(this.popupTargetIds.keys().next().value);
      }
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
    // Combine instead of prioritising: the input warning used to mask
    // a tab's timezone/viewport failure until the language was fixed.
    const errors = [];
    if (entry.regionInputError) errors.push(entry.regionInputError);
    for (const [targetId, error] of entry.overrideErrors || []) {
      if (entry.targets.has(targetId) && (!liveTabIds || liveTabIds.has(targetId))) { errors.push(error); break; }
    }
    return errors.join("；");
  }

  navigationError(entry, liveTabIds) {
    for (const [targetId, error] of entry.navigationErrors || []) {
      if (entry.targets.has(targetId) && (!liveTabIds || liveTabIds.has(targetId))) return error;
    }
    return "";
  }

  // Every existing component of downloadBase must be a real directory:
  // checking only the last component let a symlinked ancestor route
  // downloads (and remove's recursive delete) into the link target
  // while reporting isolation (wave43). Missing components stop the
  // walk: nothing below them can exist yet, mkdir creates them 0700.
  // Ancestors above the base must also not be group/other-writable
  // (wave47): the base/leaf 0700 modes do not stop a writer of the
  // parent from renaming the whole base away and swapping in a
  // symlink after allow. Sticky ancestors (/tmp model) are exempt:
  // others cannot rename entries they do not own there. The base
  // itself is exempt because ensureDownloadIsolation chmods it 0700.
  // POSIX mode bits only; Windows reports synthetic modes.
  async assertDownloadBaseAncestors() {
    const parts = this.downloadBase.split(sep).filter(Boolean);
    let current = sep;
    for (const [index, part] of parts.entries()) {
      current = join(current, part);
      let stat;
      try { stat = await lstat(current); }
      catch (error) { if (error?.code === "ENOENT") return; throw error; }
      if (stat.isSymbolicLink() || !stat.isDirectory()) {
        throw new Error("profile download base ancestor is not a real directory");
      }
      if (index < parts.length - 1 && process.platform !== "win32"
        && (stat.mode & 0o022) !== 0 && (stat.mode & 0o1000) === 0) {
        throw new Error("profile download base ancestor is group/other-writable");
      }
      // Mode bits do not stop the ancestor OWNER: a 0755 ancestor owned
      // by another uid can rename the 0700 base away and swap in a
      // symlink after allow, sticky or not (wave49). Only root/self
      // ancestors keep the allow honest.
      if (index < parts.length - 1 && process.platform !== "win32"
        && typeof process.getuid === "function"
        && stat.uid !== 0 && stat.uid !== process.getuid()) {
        throw new Error("profile download base ancestor is owned by another user");
      }
    }
  }

  // closeLocked also throws after a confirmed close when cookie save
  // failed (entry already gone): reporting "close also failed, window
  // may still download" then is false and swallows the save loss.
  denyCloseError(id, closeError) {
    if (!this.profiles.has(id)) {
      const closed = new Error("浏览器档案下载隔离失效且无法禁止下载，已关闭窗口；且 Cookie 保存失败，登录状态可能未保留，请重试");
      if (closeError?.code) closed.code = closeError.code;
      return closed;
    }
    const retained = new Error("浏览器档案下载隔离失效且无法禁止下载，关闭窗口也失败，窗口可能仍可下载，请重试");
    retained.code = "downloads_deny_failed";
    return retained;
  }

  // Verify (or re-verify on reuse) download isolation for a context.
  // Both the base and the leaf must be real directories: a symlinked
  // base routes every profile's downloads into the link target while
  // reporting isolation, and a leaf swapped after open must be caught
  // on reuse instead of replaying the cached flag. Throws only when
  // even deny cannot be enforced.
  async ensureDownloadIsolation(id, browserContextId, { denyFirst = false } = {}) {
    // Reuse re-verify: the old allowAndName stays in effect during the
    // filesystem checks, and a leaf swapped for a symlink resolves at
    // download time, so a page download in that window escapes before
    // deny lands. Deny first, then verify, then re-allow. A deny that
    // cannot be enforced throws to the caller's gone/close handling.
    if (denyFirst) {
      requireVoid(await this.cdp(
        "Browser.setDownloadBehavior",
        { behavior: "deny", browserContextId, eventsEnabled: true },
        undefined,
        this.commandTimeout,
      ), "Browser.setDownloadBehavior");
    }
    let isolated = false;
    let reason = this.downloadBase ? "" : "no_download_base";
    if (this.downloadBase) {
      const profileDownloads = join(this.downloadBase, "profile-" + id);
      try {
        // Before mkdir: creating directories inside a link target is
        // already the escape, even if we deny afterwards.
        await this.assertDownloadBaseAncestors();
        await mkdir(this.downloadBase, { recursive: true, mode: 0o700 });
        const baseStat = await lstat(this.downloadBase);
        if (baseStat.isSymbolicLink() || !baseStat.isDirectory()) {
          throw new Error("profile download base is not a real directory");
        }
        // mkdir mode does not tighten a pre-existing base: a 0777 base
        // lets other local users rename a 0700 leaf away and swap in a
        // symlink, so the leaf mode alone is not isolation.
        await chmod(this.downloadBase, 0o700);
        await mkdir(profileDownloads, { recursive: true, mode: 0o700 });
        const stat = await lstat(profileDownloads);
        if (stat.isSymbolicLink() || !stat.isDirectory()) {
          throw new Error("profile download path is not a real directory");
        }
        await chmod(profileDownloads, 0o700);
        // Race backstop: a component swapped after the walk must not
        // resolve elsewhere at allow time.
        if (await realpath(this.downloadBase) !== this.downloadBase || await realpath(profileDownloads) !== profileDownloads) {
          throw new Error("profile download path resolves through a symlink");
        }
        requireVoid(await this.cdp(
          "Browser.setDownloadBehavior",
          { behavior: "allowAndName", browserContextId, downloadPath: profileDownloads, eventsEnabled: true },
          undefined,
          this.commandTimeout,
        ), "Browser.setDownloadBehavior");
        // Post-allow recheck (wave56): the checks above ran before the
        // allow round-trip, so a leaf/base swapped for a symlink (or a
        // loose-mode replacement directory) during that window still
        // returned isolated=true with the allow in effect pointing at
        // the swapped path. Re-verify ancestors, real-directory
        // identity, POSIX mode, and realpath after allow; a failure
        // throws into the catch below, which enforces deny. A swap
        // after this recheck (steady state) is still only caught at
        // the next reuse/handoff verify, not claimed solved here.
        await this.assertDownloadBaseAncestors();
        for (const path of [this.downloadBase, profileDownloads]) {
          const after = await lstat(path);
          if (after.isSymbolicLink() || !after.isDirectory()) {
            throw new Error("profile download path is not a real directory");
          }
          if (process.platform !== "win32" && (after.mode & 0o077) !== 0) {
            throw new Error("profile download path permissions are not private");
          }
        }
        if (await realpath(this.downloadBase) !== this.downloadBase || await realpath(profileDownloads) !== profileDownloads) {
          throw new Error("profile download path resolves through a symlink");
        }
        isolated = true;
      } catch (error) {
        reason = String(error?.code || "isolation_failed").slice(0, 64);
        console.error(`Profile download isolation failed: ${formatCDPDiagnostic(error)}`);
      }
    }
    if (isolated) return { downloadsIsolated: true, downloadsDenied: false, downloadsReason: "" };
    requireVoid(await this.cdp(
      "Browser.setDownloadBehavior",
      { behavior: "deny", browserContextId, eventsEnabled: true },
      undefined,
      this.commandTimeout,
    ), "Browser.setDownloadBehavior");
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
    // No region replay after shutdown began (wave54): applySession had
    // no gate and shutdown never drained applyChains, so Emulation CDP
    // landed after the summary claimed final state, racing exit.
    if (this.shuttingDown) return;
    // Coalesce to 1 running + 1 queued-latest sharing one promise: a
    // queued replay reads the latest settings when it runs, so overflow
    // callers await the same round instead of piling up waiter closures
    // behind a hung tab (wave32).
    const generation = this.targets.get(targetId)?.regionGeneration || 0;
    let chain = this.applyChains.get(targetId);
    if (!chain) { chain = { running: false, queued: null, profileId: this.targets.get(targetId)?.id || "" }; this.applyChains.set(targetId, chain); }
    if (chain.running && chain.queued) {
      chain.queued.sessionId = sessionId;
      chain.queued.generation = generation;
      chain.promise = chain.queued.promise;
      return chain.queued.promise;
    }
    let resolveRound, rejectRound;
    const promise = new Promise((resolve, reject) => { resolveRound = resolve; rejectRound = reject; });
    const round = { sessionId, generation, promise, resolve: resolveRound, reject: rejectRound };
    chain.promise = promise;
    if (chain.running) { chain.queued = round; return promise; }
    chain.running = true;
    chain.queued = round;
    void (async () => {
      while (chain.queued) {
        const current = chain.queued;
        chain.queued = null;
        try { current.resolve(await this.applySessionLocked(targetId, current.sessionId, current.generation)); }
        catch (error) { current.reject(error); }
      }
      chain.running = false;
      if (this.applyChains.get(targetId) === chain) this.applyChains.delete(targetId);
    })();
    return promise;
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
        requireVoid(await this.cdp(method, params, sessionId, this.commandTimeout), method);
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
    const errorOnlyIds = new Set([...this.cookieSaveErrors.keys(), ...this.downloadDenyErrors]);
    for (const id of errorOnlyIds) {
      const error = this.cookieSaveErrors.get(id) || "";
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
        downloads_reason: this.downloadDenyErrors.has(id) ? "deny_failed" : "",
        cookie_save_error_code: this.cookieSaveErrorCodes.get(id) || "",
        webrtc_policy: "",
        opened_at: "",
      });
    }
    return items;
  }

  async open(spec, activateTab, { stale } = {}) {
    const id = typeof spec?.id === "string" ? spec.id : "";
    if (typeof id !== "string" || !idPattern.test(id)) throw new Error("浏览器档案无效");
    // Shutdown is terminal: a request queued elsewhere (e.g. an HTTP
    // mutation pending when SIGTERM arrived) must not resurrect a profile
    // after shutdown has snapshotted what to close and persist. Work
    // already enqueued before shutdown began is awaited and then closed.
    if (this.shuttingDown) throw new Error("浏览器正在退出，无法打开档案");
    // Snapshot live tracked tabs at request time: if the user closes
    // them all while this open queues/verifies, that is a deliberate
    // close to honour, not a dead window to rebuild (wave53; wave41
    // only covered the final re-verify window).
    const entryAtRequest = this.profiles.get(id);
    const tabsAtRequest = entryAtRequest
      ? [...entryAtRequest.targets].filter((targetId) => !this.destroyedIds.has(targetId))
      : [];
    return this.enqueue(id, () => this.openLocked(spec, activateTab, stale, tabsAtRequest), { stale });
  }

  async openLocked(spec, activateTab, stale, tabsAtRequest = []) {
    if (this.orphanContexts.size) await this.retryOrphanContexts();
    let rebuildSaveError = ""; let rebuildSaveErrorCode = "";
    const id = typeof spec?.id === "string" ? spec.id : "";
    if (typeof id !== "string" || !idPattern.test(id)) throw new Error("浏览器档案无效");
    if (spec?.route !== undefined && spec.route !== null && spec.route !== "" && typeof spec.route !== "string") {
      throw new Error("账号出口无效");
    }
    const route = typeof spec?.route === "string" && spec.route ? spec.route : "";
    if (route && route !== "prof-" + id) throw new Error("账号出口无效"); // bare id is the account namespace; profiles must use prof-
    if (spec?.startup_urls !== undefined && spec.startup_urls !== null && !Array.isArray(spec.startup_urls)) {
      throw new Error("启动页面无效");
    }

    // name/number were the last spec fields silently falling back
    // (wave44 rule): a string number reported name "环境 #7" with
    // number 0, and an unvalidated number interpolated into the
    // fallback name bypassed the 64-char cap unbounded (wave53).
    if (spec?.name != null && typeof spec.name !== "string") throw new Error("浏览器档案名称无效");
    if (spec?.number != null && spec.number !== 0 &&
        (!Number.isInteger(spec.number) || spec.number < 0 || spec.number > 999999)) {
      throw new Error("浏览器档案编号无效");
    }
    const number = Number.isInteger(spec?.number) && spec.number > 0 ? spec.number : 0;
    const name = typeof spec?.name === "string" && spec.name.trim() ? spec.name.trim().slice(0, 64) : `环境 #${number || 1}`;
    // Non-empty malformed spec fields must throw, not silently fall
    // back (host/guest version skew would degrade region/viewport/
    // webrtc with no trace; wave44). Empty/null = legitimately unset.
    if (spec?.timezone != null && (typeof spec.timezone !== "string" || spec.timezone.length > 128)) throw new Error("区域设置无效（时区）");
    if (spec?.browser_language != null && (typeof spec.browser_language !== "string" || spec.browser_language.length > 35)) throw new Error("区域设置无效（语言）");
    if (spec?.locale != null && typeof spec.locale !== "string") throw new Error("区域设置无效（语言）");
    if (spec?.viewport != null && !validViewport(spec.viewport)) throw new Error("视口无效");
    if (spec?.webrtc_policy != null && spec.webrtc_policy !== "" && spec.webrtc_policy !== "disabled" && spec.webrtc_policy !== "disable_non_proxied_udp") throw new Error("WebRTC 策略无效");
    const timezone = typeof spec?.timezone === "string" ? spec.timezone.trim() : "";
    const rawLanguage = typeof spec?.browser_language === "string" ? spec.browser_language.trim() : "";
    const language = langPattern.test(rawLanguage) ? rawLanguage : "";
    const locale = validLocale(spec?.locale);
    // Non-empty but invalid language/locale used to silently fall back
    // to the host language while list reported the config as applied.
    // Only claim host fallback when neither source produced a usable
    // language: an invalid browser_language beside a valid locale
    // still applies the locale, and the old warning contradicted the
    // reported locale (wave48).
    const localeInvalid = typeof spec?.locale === "string" && spec.locale.trim() && !locale;
    const regionInputError =
      rawLanguage && !language && !locale ? "区域设置未生效（语言）：配置的语言格式无效，已回退宿主机语言"
      : localeInvalid && !language ? "区域设置未生效（语言）：配置的区域格式无效，已回退宿主机语言"
      : rawLanguage && !language ? "区域设置部分未生效（语言）：配置的语言格式无效，已使用区域语言"
      : localeInvalid ? "区域设置部分未生效（语言）：配置的区域格式无效，已使用配置语言"
      : "";
    const viewport = validViewport(spec?.viewport);
    const webrtcPolicy =
      spec?.webrtc_policy === "disabled" || spec?.webrtc_policy === "disable_non_proxied_udp"
        ? spec.webrtc_policy
        : "";
    // A configured startup page the guest cannot parse (bad port the
    // host let through, javascript:, non-string) or >8 entries used
    // to be silently dropped/truncated and Bing opened instead with
    // no error field (wave44).
    if (Array.isArray(spec?.startup_urls) && (spec.startup_urls.length > 8 || spec.startup_urls.some((u) => !validProfileURL(u)))) {
      throw new Error("启动页面无效");
    }
    const urls = Array.isArray(spec?.startup_urls) ? spec.startup_urls.map(validProfileURL) : [];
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
        const downloads = await this.ensureDownloadIsolation(id, existing.browserContextId, { denyFirst: true });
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
          gone = !infos.some((t) => t.type === "page" && (t.browserContextId === existing.browserContextId || (!t.browserContextId && existing.targets.has(t.targetId))));
        } catch {}
        if (!gone) {
          // Old allowAndName may still be in effect on the live window
          // and the swapped path resolves at download time: retaining
          // the window leaves it downloadable into the link target.
          // Close it (persisting cookies) before reporting failure.
          try { await this.closeLocked(id); }
          catch (closeError) { throw this.denyCloseError(id, closeError); }
          { const closed = new Error("浏览器档案下载隔离失效且无法禁止下载，已关闭窗口，请重试"); closed.code = "downloads_deny_failed"; throw closed; }
        }
        existing.downloadsIsolated = false; existing.downloadsDenied = true;
       }
       let settingsRewritten = false;
       const regionReplayed = new Set();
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
        settingsRewritten = true;
        // Destroyed-but-not-yet-pruned last tab must not be the fallback
        // activation target when the live check itself fails (wave54).
        let firstTab = [...existing.targets].filter((t) => !this.destroyedIds.has(t)).at(-1);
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
          // browserContextId is optional in CDP targetInfo: a tracked tab
          // reported without it is still this profile's live window, not
          // proof it is gone (same fallback close/confirm-gone use).
          const liveIds = targetInfos
            .filter((target) => target.type === "page" && (target.browserContextId === existing.browserContextId || (!target.browserContextId && existing.targets.has(target.targetId))))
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
        // Every tracked tab destroyed and the live check itself failed:
        // firstTab is undefined and activateTab(undefined) only produced
        // a misleading activation error (wave55). Route through the
        // window-gone handling below instead.
        if (!firstTab) throw new Error("profile window gone");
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
        regionReplayed.add(firstTab);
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
            regionReplayed.add(targetId);
            // A failed replay may mean the cached session died; drop it
            // so the next reuse attaches fresh instead of retrying a
            // dead session forever.
            if (existing.overrideErrors.has(targetId)) this.dropReplaySession(existing, targetId);
          } catch (error) {
            regionReplayed.add(targetId);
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
        // After every tab's region replay (wave51: background retry
        // before replay loaded under the old timezone/locale).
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
            // Retry the CURRENT spec's url for this tab's startup slot:
            // the recorded url is stale the moment the user edits the
            // startup pages (the natural remedy for a dead page), and
            // resurrecting it looped the warning forever / navigated
            // back to a removed site with the profile's cookies
            // (wave51). Slot deleted from the list: clear, don't nav.
            const recorded = existing.navigationUrls?.get(targetId);
            const index = recorded && typeof recorded === "object" ? recorded.index : undefined;
            if (Number.isInteger(index) && index >= urls.length) {
              existing.navigationErrors.delete(targetId);
              existing.navigationUrls?.delete(targetId);
              continue;
            }
            const url = Number.isInteger(index) ? urls[index] : urls[0];
            // Download-type startup URL fails deterministically: retrying
            // the unchanged url re-downloads on every reuse (unbounded
            // GUID files / one-time links re-consumed). Keep the warning,
            // skip the navigation; a changed slot url retries normally
            // (wave52).
            if (recorded?.kind === "download" && recorded.url === url) continue;
            // Region replay just failed for this tab (session dropped):
            // retrying would attach a fresh session with no timezone/
            // language/viewport overrides and load under the host
            // region, then clear the warning (wave53). Keep the
            // warning; next reuse replays first, then retries.
            if (existing.overrideErrors.has(targetId)) continue;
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
            await this.navigate(url, tabSession, existing, targetId, index);
          }
        }
        this.throwIfStale(stale);
        // Leaf/base can be swapped during the long activate/replay/
        // navigate window after the first verify; re-verify so the
        // returned isolation state is true at handoff, not at check time.
        // Deny-first like the first re-verify: FS checks with the old
        // allowAndName live let a download escape through a swapped
        // leaf before deny lands; pre-clear so concurrent list() does
        // not claim isolation during the verify either (wave43).
        existing.downloadsIsolated = false; existing.downloadsDenied = false; existing.downloadsReason = "";
        try {
          const downloads = await this.ensureDownloadIsolation(id, existing.browserContextId, { denyFirst: true });
          existing.downloadsIsolated = downloads.downloadsIsolated;
          existing.downloadsDenied = downloads.downloadsDenied;
          existing.downloadsReason = downloads.downloadsReason || "";
        } catch (error) { error.code = "downloads_deny_failed"; throw error; }
        // Handoff re-checks after the final verify await (wave41): stale
        // flipping or the user closing the tab during that window must
        // not land a success reply (dead tab_id / host-guest fork).
        this.throwIfStale(stale);
        const liveTracked = [...existing.targets].filter((targetId) => !this.destroyedIds.has(targetId));
        if (!liveTracked.includes(firstTab)) {
          const closed = new Error("浏览器档案窗口已关闭，请重试");
          closed.code = "window_closed_during_open";
          throw closed;
        }
        return {
          id,
          running: true,
          tab_id: firstTab,
          tab_count: liveTracked.length,
          route_id: existing.route,
          cookie_count: existing.cookieCount || 0,
          cookie_save_error: existing.cookieSaveError || "",
          cookie_save_error_code: existing.cookieSaveErrorCode || "",
          session_override_error: this.sessionOverrideError(existing, new Set(liveTracked)),
          navigation_error: this.navigationError(existing, new Set(liveTracked)),
          dropped_partitioned_cookies: existing.droppedPartitionedCookies || 0,
          downloads_isolated: existing.downloadsIsolated,
          downloads_denied: Boolean(existing.downloadsDenied),
          downloads_reason: existing.downloadsReason || "",
          reused: true,
        };
       } catch (error) {
        if (error?.code === "window_closed_during_open") {
          // User closed the tab: do not rebuild (resurrect) it and do not
          // closeLocked here; the queued targetClosed persists cookies
          // and closes the profile (wave41).
          throw error;
        }
        if (error?.code === "downloads_deny_failed") {
          // Final re-verify found isolation broken and deny unenforceable
          // on a live window: close it instead of retaining a window that
          // can still download through the swapped path.
          existing.downloadsIsolated = false; existing.downloadsDenied = false; existing.downloadsReason = "deny_failed";
          try { await this.closeLocked(id); }
          catch (closeError) { throw this.denyCloseError(id, closeError); }
          { const closed = new Error("浏览器档案下载隔离失效且无法禁止下载，已关闭窗口，请重试"); closed.code = "downloads_deny_failed"; throw closed; }
        }
        if (error?.code === "browser_stale") {
          existing.downloadsIsolated = false;
          if (!existing.downloadsDenied) existing.downloadsReason = "verify_stale";
          // Settings were already rewritten above; if the region
          // changed but replay was cut short, surface the gap instead
          // of list() reporting the new region as applied (wave31).
          // Only tabs replay did not reach: stale flipping after a
          // completed replay false-warned tabs already on the new
          // region, and the generation bump blocked agent replays
          // from clearing it (wave44).
          const unreplayed = [...existing.targets].filter((targetId) => !regionReplayed.has(targetId));
          if (settingsRewritten && previousRegion !== nextRegion && unreplayed.length && this.profiles.get(id) === existing) {
            existing.regionGeneration = (existing.regionGeneration || 0) + 1;
            for (const targetId of unreplayed) {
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
          existing.downloadsIsolated = false;
          if (!existing.downloadsDenied) existing.downloadsReason = "verify_stale";
          const unreplayed = [...existing.targets].filter((targetId) => !regionReplayed.has(targetId));
          if (previousRegion !== nextRegion && unreplayed.length) {
            existing.regionGeneration = (existing.regionGeneration || 0) + 1;
            for (const targetId of unreplayed) {
              existing.overrideErrors.set(
                targetId,
                "区域设置未生效（档案激活失败，新设置尚未应用到打开的标签页），页面可能显示旧的时区/语言/视口，请重试打开档案",
              );
            }
          }
          throw new Error("浏览器档案激活失败，旧窗口可能仍在运行，已保留档案，请重试");
        }
        if (tabsAtRequest.length && tabsAtRequest.every((targetId) => this.destroyedIds.has(targetId))) {
          // Every tab live at request time was closed during this
          // open: honour the close instead of rebuilding a window the
          // user just shut (wave53). Persist first; the queued
          // targetClosed may no-op once mappings are pruned, so clean
          // up here rather than leaving a zombie entry.
          let earlySaveFailed = false;
          await this.persistCookies(existing).catch(() => {
            earlySaveFailed = true;
            this.schedulePersistRetry(existing, existing.persistGeneration || 0, this.persistThrottleMs, 0, { reset: true });
          });
          await this.closeLocked(id, { persistCookies: false });
          // Persist failure here was swallowed (wave54): closeLocked
          // clears the just-armed retry on confirmed close, so the
          // reply must carry the save loss like wave48's branch.
          const closed = new Error("浏览器档案窗口已关闭，请重试" +
            (earlySaveFailed ? "；且 Cookie 保存失败，登录状态可能未保留" : ""));
          closed.code = "window_closed_during_open";
          throw closed;
        }
        console.error(`Profile reuse failed, window confirmed gone, rebuilding: ${formatCDPDiagnostic(error)}`);
        // The context may still be alive even though its pages are gone;
        // try to persist cookies before disposing instead of discarding
        // login state set since the last save.
        await this.persistCookies(existing).catch(() => {
          rebuildSaveError = existing.cookieSaveError; rebuildSaveErrorCode = existing.cookieSaveErrorCode || "";
          // If closeLocked below retains the entry, a retry must already
          // be armed or login state freezes unpersisted; a successful
          // close clears the timer via persistGeneration (wave40).
          this.schedulePersistRetry(existing, existing.persistGeneration || 0, this.persistThrottleMs, 0, { reset: true });
        });
        await this.closeLocked(id, { persistCookies: false });
       }
      } else {
        this.throwIfStale(stale);
        await this.closeLocked(id);
      }
    }

    let stage = "init";
    let proxy = null;
    const freshCreated = new Set();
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
        requireVoid(await this.cdp("Storage.setCookies", { browserContextId, cookies: restored }, undefined, this.commandTimeout), "Storage.setCookies");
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
        this.cookieSaveErrorSeq.set(id, ++this.cookieSaveErrorCounter);
        if (entry.cookieSaveErrorCode) this.cookieSaveErrorCodes.set(id, entry.cookieSaveErrorCode);
      }

      let firstTargetId = "";
      for (let i = 0; i < urls.length; i++) {
        this.throwIfStale(stale);
        // User closed the first startup tab during activate/navigate:
        // creating later startup tabs resurrects a window they just
        // closed (wave46). Single-tab path already converged (wave41).
        if (i > 0 && firstTargetId && this.destroyedIds.has(firstTargetId)) {
          const closed = new Error("浏览器档案窗口已关闭，请重试");
          closed.code = "window_closed_during_open";
          throw closed;
        }
        stage = "create-target";
        // Snapshot tracked ids before the call: the targetCreated
        // discovery event can arrive before the createTarget reply, and
        // tab() then adopts the new tab into this entry first. That is
        // our own tab, not a duplicate; an id tracked before the call
        // (or owned by another entry) still fails closed.
        const knownBeforeCreate = new Set(this.targets.keys());
        const createdTarget = await this.cdp(
          "Target.createTarget",
          // CDP defaults to foreground: extra startup tabs must open in
          // background or they steal focus from the first tab, while the
          // returned tab_id / activate focus stay on the first (wave38).
          { browserContextId, url: "about:blank", newWindow: i === 0, background: i > 0 },
          undefined,
          this.commandTimeout,
        );
        const targetId = requireId(createdTarget?.targetId, "Target.createTarget");
        const existingOwner = this.targets.get(targetId);
        if ((existingOwner && (existingOwner !== entry || knownBeforeCreate.has(targetId))) || this.destroyedIds.has(targetId) || this.popupTargetIds.has(targetId)) throw new Error("Target.createTarget returned duplicate id");
        this.ownership.claim(targetId, "profile:" + id);
        this.ownership.claim(targetId, "profile:" + id);
        entry.targets.add(targetId);
        this.targets.set(targetId, entry);
        freshCreated.add(targetId);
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
        await this.navigate(urls[i], sessionId, entry, targetId, i);
      }
      this.throwIfStale(stale);
      // Same handoff re-verify as reuse: swap during create/activate/
      // navigate must not return downloads_isolated=true. A deny failure
      // throws into the rollback below, which closes the window.
      {
        // Deny-first + pre-clear like reuse: if deny and the rollback
        // close both fail, the retained entry must not claim isolation
        // while its allowAndName points at a swapped leaf (wave43).
        entry.downloadsIsolated = false; entry.downloadsDenied = false; entry.downloadsReason = "";
        try {
          const downloads = await this.ensureDownloadIsolation(id, browserContextId, { denyFirst: true });
          entry.downloadsIsolated = downloads.downloadsIsolated;
          entry.downloadsDenied = downloads.downloadsDenied;
          entry.downloadsReason = downloads.downloadsReason || "";
        } catch (error) {
          entry.downloadsReason = "deny_failed";
          if (!error.code) error.code = "downloads_deny_failed";
          throw error;
        }
      }
      // Same handoff re-checks as reuse (wave41): stale flip or tab
      // close during the final verify must not land success / clear the
      // prior save warning.
      this.throwIfStale(stale);
      const liveTracked = [...entry.targets].filter((targetId) => !this.destroyedIds.has(targetId));
      if (!liveTracked.includes(firstTargetId)) {
        const closed = new Error("浏览器档案窗口已关闭，请重试");
        closed.code = "window_closed_during_open";
        throw closed;
      }

      // Only a successful open supersedes the prior save warning; a
      // failed reopen must not erase it.
      if (!rebuildSaveError) { this.cookieSaveErrors.delete(id); this.cookieSaveErrorCodes.delete(id); this.cookieSaveErrorSeq.delete(id); }
      return {
        id,
        running: true,
        tab_id: firstTargetId,
        tab_count: liveTracked.length,
        route_id: route,
        cookie_count: entry.cookieCount,
        cookie_save_error: entry.cookieSaveError || "",
        cookie_save_error_code: entry.cookieSaveErrorCode || "",
        session_override_error: this.sessionOverrideError(entry, new Set(liveTracked)),
        navigation_error: this.navigationError(entry, new Set(liveTracked)),
        dropped_partitioned_cookies: entry.droppedPartitionedCookies || 0,
        downloads_isolated: entry.downloadsIsolated,
        downloads_denied: entry.downloadsDenied,
        downloads_reason: entry.downloadsReason || "",
      };
    } catch (error) {
      if (error?.code === "window_closed_during_open") {
        // Queued targetClosed persists cookies and closes the entry
        // when every tracked tab is gone; rollback
        // closeLocked({persistCookies:false}) would discard login
        // state and race that cleanup (wave41). But multi-startup
        // residual tabs created by this open survive that notice
        // (entry.targets non-empty), leaving a partial startup set
        //frozen as the window (wave46): close it inline with persist,
        // unless a user popup was adopted into the entry.
        const entry = this.profiles.get(id);
        const residual = entry ? [...entry.targets].filter((t) => !this.destroyedIds.has(t)) : [];
        if (entry && residual.length && residual.every((t) => freshCreated.has(t))) {
          const closeError = await this.closeLocked(id, { persistCookies: true }).then(() => null, (e) => e);
          if (closeError && !this.profiles.has(id)) {
            // Closed but the cookie save failed: reporting only
            // "window closed" swallowed the lost login state (wave48,
            // same rule as denyCloseError).
            const failure = new Error("浏览器档案窗口已关闭，但 Cookie 保存失败，登录状态可能未保留，请重试");
            failure.code = "window_closed_during_open";
            if (closeError?.code) failure.cause = closeError;
            throw failure;
          }
          if (closeError && this.profiles.has(id)) {
            const retained = this.profiles.get(id);
            retained.downloadsIsolated = false;
            if (!retained.downloadsDenied && retained.downloadsReason !== "deny_failed") retained.downloadsReason = "verify_stale";
            const failure = new Error("浏览器档案窗口已关闭，但残留窗口清理失败，已保留档案，请重试");
            failure.code = "window_closed_during_open";
            throw failure;
          }
        }
        throw error;
      }
      // All tracked tabs already tombstoned (user closed during final
      // verify, deny also failed): queued targetClosed persists
      // cookies; persist:false rollback would discard login state.
      const freshEntry = this.profiles.get(id);
      if (freshEntry && freshEntry.targets.size && [...freshEntry.targets].every((t) => this.destroyedIds.has(t))) {
        const closed = new Error("浏览器档案窗口已关闭，请重试");
        closed.code = "window_closed_during_open";
        throw closed;
      }
      console.error(`Profile browser open failed (stage=${stage}): ${formatCDPDiagnostic(error)}`);
      if (this.profiles.has(id)) {
        // Pre-final failure retained window: initial verify's isolated
        // flag is stale by rollback time (leaf may have been swapped
        // during activate/navigate); do not claim it (wave44).
        const retainedEntry = this.profiles.get(id);
        retainedEntry.downloadsIsolated = false;
        if (!retainedEntry.downloadsDenied && retainedEntry.downloadsReason !== "deny_failed") retainedEntry.downloadsReason = "verify_stale";
        const cleaned = await this.closeLocked(id, { persistCookies: false }).then(() => true, () => false);
        if (!cleaned) {
          const retained = new Error("浏览器档案未能打开，旧窗口可能仍在运行，已保留档案，请重试");
          if (error?.code) retained.code = error.code;
          throw retained;
        }
      } else {
        // Only dispose a context we claimed: a duplicate id belongs to
        // another owner and disposing it would kill the victim.
        let proxyTransferred = false;
        try {
          if (contextToken && browserContextId && !this.contexts.has(browserContextId) && !this.orphanContexts.has(browserContextId)) {
            try {
              requireVoid(await this.cdp("Target.disposeBrowserContext", { browserContextId }, undefined, this.commandTimeout), "Target.disposeBrowserContext");
              this.ownership.release(contextToken);
            } catch (disposeError) {
              // Malformed void reply included (wave45): the two-arg
              // .then(onF, onR) form never routed requireVoid's throw
              // to onR, so the orphan went unregistered, the proxy
              // leaked and the original open error was replaced.
              // Orphan keeps the proxy until dispose confirms (wave50).
              if (isUnknownContext(disposeError, browserContextId)) this.ownership.release(contextToken);
              else { this.addOrphanContext(browserContextId, proxy); proxyTransferred = Boolean(proxy); }
            }
          }
        } finally { if (!proxyTransferred) proxy?.close(); }
      }
      const failure = new Error(error?.code === "ENOSPC" || error?.code === "EDQUOT" ? "客机磁盘空间不足，浏览器档案未能打开" : "浏览器档案未能打开");
      // Fresh-open deny failure carried only the raw CDP code (usually
      // none), losing the host audit classification (wave52).
      if (error?.code) failure.code = error.code;
      else if (stage === "deny-downloads") failure.code = "downloads_deny_failed";
      throw failure;
    }
  }

  async navigate(url, sessionId, entry, targetId, index) {
    entry.navTokens = entry.navTokens || new Map();
    // Entry-monotonic token: per-target tokens are pruned on close, and
    // recounting from 1 would let a late callback from the previous
    // navigation match (and clear/write) the new navigation's warning.
    entry.navSeq = (entry.navSeq || 0) + 1;
    const navToken = entry.navSeq;
    entry.navTokens.set(targetId, navToken);
    (entry.navPending ||= new Map()).set(targetId, { token: navToken, url });
    const navigation = Promise.resolve(this.cdp("Page.navigate", { url }, sessionId, this.navigateTimeout));
    // Page.navigate resolves with errorText when the page itself fails to
    // load (dead route proxy, DNS failure): the tab sits on an error page
    // while open() would otherwise report a clean success. Record it per
    // tab and surface it in open()/list(), keeping the live window for the
    // user to retry from. Only record against a tab still tracked, so a
    // failure landing after the tab closed leaves no stale warning.
    const record = (detail, kind = "") => {
      if (entry?.navTokens?.get(targetId) !== navToken) return;
      // Superseded by a different URL (manual nav or redirect): only
      // ERR_ABORTED is the superseding navigation's own artefact.
      // Real failures still record (wave53).
      if (entry.navSuperseded?.get(targetId) === navToken && /ERR_ABORTED/.test(detail)) return;
      if (!entry?.targets.has(targetId) || this.profiles.get(entry.id) !== entry) return;
      entry.navigationErrors.set(
        targetId,
        `启动页面未能打开${detail ? `（${detail}）` : ""}，请检查网络或出口后重试`,
      );
      (entry.navigationUrls ||= new Map()).set(targetId, { url, index, kind });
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
      if (!deferred && entry.navPending?.get(targetId)?.token === navToken) entry.navPending.delete(targetId);
    }
    if (deferred) {
      void navigation.then(
        (late) => {
          const clearSuperseded = () => { if (entry.navSuperseded?.get(targetId) === navToken) entry.navSuperseded.delete(targetId); };
          if (entry.navPending?.get(targetId)?.token === navToken) entry.navPending.delete(targetId);
          if (late?.errorText) record(String(late.errorText).slice(0, 120));
          else if (late?.isDownload === true) record("启动地址返回了下载内容", "download");
          else if (typeof late?.frameId !== "string" || !late.frameId) record("");
          else if (entry.navTokens?.get(targetId) === navToken) { entry.navigationErrors.delete(targetId); entry.navigationUrls?.delete(targetId); }
          clearSuperseded();
        },
        (error) => {
          if (entry.navPending?.get(targetId)?.token === navToken) entry.navPending.delete(targetId);
          console.error(`Profile navigation failed after handoff: ${formatCDPDiagnostic(error)}`);
          record("");
          if (entry.navSuperseded?.get(targetId) === navToken) entry.navSuperseded.delete(targetId);
        },
      );
    } else if (result?.errorText) {
      record(String(result.errorText).slice(0, 120));
    } else if (result?.isDownload === true) {
      // Download-type startup URL: page stays on about:blank, no errorText.
      // Clean success here also starved reuse nav-retry (wave49).
      record("启动地址返回了下载内容", "download");
    } else if (typeof result?.frameId !== "string" || !result.frameId) {
      record("");
    } else if (entry.navTokens?.get(targetId) === navToken) {
      entry.navigationErrors.delete(targetId);
      entry.navigationUrls?.delete(targetId);
    }
  }

  // Caller must already hold the per-profile queue (agent /cookies path):
  // explicit cookie delete/clear/set must land in the jar before success
  // is reported, else a crash before tab close resurrects deleted
  // cookies on reopen (wave35).
  async persistCookiesLocked(id) {
    if (typeof id !== "string" || !idPattern.test(id)) throw new Error("浏览器档案无效");
    const entry = this.profiles.get(id);
    if (!entry) throw new Error("浏览器档案无效");
    entry.lastPersistAt = Date.now();
    try {
      await this.persistCookies(entry);
    } catch (firstError) {
      // One immediate retry: a transient save failure (malformed
      // getCookies reply, momentary ENOSPC) used to be rescued by the
      // agent handler's catch-path second persist, which then still
      // threw the stale first error -- a landed, persisted mutation
      // reported as failed, and the user's retry collided with the
      // already-changed cookie (wave53).
      try {
        await this.persistCookies(entry);
      } catch (error) {
        // Explicit mutation already landed in the live context; without
        // a retry the jar stays frozen (deleted cookies resurrect /
        // new logins lost on crash) until some unrelated tab close
        // (wave40).
        this.schedulePersistRetry(entry, entry.persistGeneration || 0, this.persistThrottleMs, 0, { reset: true });
        throw error;
      }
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
      // Success ends the episode: a pending timer kept as insurance
      // must not carry the old attempt budget into the next failure.
      entry.persistRetryAttempt = 0;
      this.cookieSaveErrors.delete(entry.id);
      this.cookieSaveErrorCodes.delete(entry.id);
      this.cookieSaveErrorSeq.delete(entry.id);
    } catch (error) {
      entry.cookieSaveError = error?.code === "ENOSPC" || error?.code === "EDQUOT"
        ? "Cookie 保存失败（客机磁盘空间不足），登录状态可能未保留"
        : "Cookie 保存失败，登录状态可能未保留";
      entry.cookieSaveErrorCode = String(error?.code || "").slice(0, 64);
      if (entry.cookieSaveErrorCode) this.cookieSaveErrorCodes.set(entry.id, entry.cookieSaveErrorCode); else this.cookieSaveErrorCodes.delete(entry.id);
      this.cookieSaveErrors.delete(entry.id);
      this.cookieSaveErrors.set(entry.id, entry.cookieSaveError);
      this.cookieSaveErrorSeq.set(entry.id, ++this.cookieSaveErrorCounter);
      // Bounded: error-only records for profiles never reopened would
      // otherwise grow list() without limit. Keep the most recent 128.
      while (this.cookieSaveErrors.size > 128) {
        const evicted = this.cookieSaveErrors.keys().next().value;
        this.cookieSaveErrors.delete(evicted);
        this.cookieSaveErrorCodes.delete(evicted);
        this.cookieSaveErrorSeq.delete(evicted);
      }
      console.error(`Profile cookie save failed: ${formatCDPDiagnostic(error)}`);
      throw error;
    }
  }

  schedulePersistRetry(entry, generation, delay, attempt = 0, { reset = false } = {}) {
    // Shutdown is terminal: a retry armed by a failed shutdown close
    // would fire after shutdown returns and race Browser.close/exit,
    // persisting after the summary is final (wave39).
    if (this.shuttingDown) return;
    // A new failure event (explicit mutation / close / rebuild) must
    // not inherit the old chain's remaining budget: attempt lived only
    // in the timer closure, so a mutation landing in the last pending
    // window got one retry then capped forever (wave43). Reset the
    // counter on the entry, keep the pending fire time (backoff and
    // trailing-throttle semantics unchanged).
    if (entry.persistTimer) { if (reset) entry.persistRetryAttempt = 0; return; }
    entry.persistRetryAttempt = attempt;
    // Bounded retries with backoff: a persistent failure (ENOSPC, malformed
    // getCookies) previously retried every throttle interval forever,
    // hammering a full disk and the profile queue. The save error stays
    // recorded after the cap; close/reopen still attempts a fresh persist.
    if (attempt >= 5) return;
    entry.persistTimer = setTimeout(() => {
      entry.persistTimer = null;
      if (this.shuttingDown) return;
      void this.enqueue(entry.id, async () => {
        // Zero tracked targets is not proof the context is gone: last-tab
        // close failure retains the entry, and persist reads cookies by
        // browserContextId. Identity+generation guards suffice (wave34).
        if (this.profiles.get(entry.id) !== entry || (entry.persistGeneration || 0) !== generation) return;
        entry.lastPersistAt = Date.now();
        await this.persistCookies(entry).catch(() => {
          // Keep lastPersistAt at the failed attempt: clearing it let the
          // next tab close persist immediately, defeating throttle/backoff
          // and hammering a full disk on every close.
          const effective = entry.persistRetryAttempt ?? attempt;
          const backoff = Math.min(30000, this.persistThrottleMs * 2 ** effective);
          this.schedulePersistRetry(entry, generation, backoff, effective + 1);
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
    // Batch distinct notices into one queue entry per epoch (wave70):
    // a notice joins the pending batch only when no non-cleanup
    // operation queued since the batch was created, so it never runs
    // ahead of an intervening open/rotate/remove. A started batch is
    // removed from the map and refuses joins; later notices form the
    // next batch behind it.
    const epoch = this.queueEpochs.get(known.id) || 0;
    const existing = this.targetClosedBatches.get(known.id);
    if (existing && !existing.started && existing.epoch === epoch) {
      existing.ids.set(targetId, known);
      return existing.run;
    }
    const batch = { ids: new Map([[targetId, known]]), epoch, started: false, run: null };
    this.targetClosedBatches.set(known.id, batch);
    batch.run = this.enqueue(known.id, async () => {
      batch.started = true;
      if (this.targetClosedBatches.get(known.id) === batch) {
        this.targetClosedBatches.delete(known.id);
      }
      await this.targetClosedBatch(batch);
    }, { force: true, cleanup: true });
    // Guard-thrown runs (shutdown deadline) never mark started; do
    // not leave a dead batch absorbing later notices.
    const forget = () => {
      if (this.targetClosedBatches.get(known.id) === batch) {
        this.targetClosedBatches.delete(known.id);
      }
    };
    void batch.run.then(forget, forget);
    return batch.run;
  }

  async targetClosedBatch(batch) {
    const acted = new Set();
    for (const [targetId, known] of batch.ids) {
      const entry = this.targets.get(targetId);
      if (entry !== known) { this.rememberDestroyed(targetId); continue; }
      if (!entry || this.profiles.get(entry.id) !== entry) continue;
      this.rememberDestroyed(targetId);
      this.targets.delete(targetId);
      entry.targets.delete(targetId);
      entry.overrideErrors.delete(targetId);
      entry.navigationErrors.delete(targetId);
      entry.navigationUrls?.delete(targetId);
      entry.replaySessions?.delete(targetId);
      entry.navTokens?.delete(targetId);
      entry.navPending?.delete(targetId);
      entry.navSuperseded?.delete(targetId);
      this.ownership.releaseId(targetId, "profile:" + entry.id);
      acted.add(entry);
    }
    for (const entry of acted) {
      if (this.profiles.get(entry.id) !== entry) continue;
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
    }
  }

  async close(id, options = {}) {
    if (typeof id !== "string" || !idPattern.test(id)) throw new Error("浏览器档案无效");
    // Cleanup must not be dropped by the queue cap (internal force
    // notices can fill it): same rule as targetClosed/shutdown.
    // Duplicate closes coalesce (wave60); the persistCookies choice
    // is part of the key, and an intervening non-cleanup operation
    // breaks coalescing via the queue epoch.
    const persist = options?.persistCookies !== false;
    return this.enqueue(id, () => this.closeLocked(id, options),
      { force: true, dedupeKey: `close:${id}:${persist ? "persist" : "nopersist"}` });
  }

  async closeLocked(id, { persistCookies = true } = {}) {
    if (typeof id !== "string" || !idPattern.test(id)) throw new Error("浏览器档案无效");
    const entry = this.profiles.get(id);
    if (!entry) {
      // Already closed but its cookie save failed: repeat close
      // reported clean success ("已加密保存") while the error record
      // stayed (wave46). Rotate/remove pass persistCookies:false and
      // clear the record themselves.
      if (persistCookies && this.cookieSaveErrors.has(id)) {
        const failure = new Error("浏览器档案已关闭，但 Cookie 保存失败，登录状态可能未保留");
        const code = this.cookieSaveErrorCodes.get(id);
        if (code) failure.code = code;
        throw failure;
      }
      // Same rule for the deny_failed ghost (wave55 record, wave65):
      // repeat close reported clean success while downloads may have
      // escaped isolation during the close window. Rotate/remove
      // pass persistCookies:false and clear the record themselves.
      if (persistCookies && this.downloadDenyErrors.has(id)) {
        const failure = new Error("浏览器档案已关闭，但关闭时未能禁止下载，下载可能已逃逸隔离");
        failure.code = "downloads_deny_failed";
        throw failure;
      }
      return;
    }
    // Do NOT cancel pending persist retries yet: if close fails the
    // entry stays live and cancelling here silently kills the bounded
    // retry/trailing snapshot, freezing login state unpersisted until
    // the next manual action (wave31). Cancellation happens after
    // closure is confirmed below; a retry queued meanwhile is dropped
    // by its entry-identity guard once the entry is gone.
    // Deny downloads FIRST (wave54): pre-check + persist retries +
    // dispose can span minutes, and a page download in that window
    // escaped isolation (swapped leaf / deny_failed state) or landed
    // while remove() deleted the directory under it. Deny failure
    // does not block close, but the retained entry must report it.
    try {
      requireVoid(await this.cdp(
        "Browser.setDownloadBehavior",
        { behavior: "deny", browserContextId: entry.browserContextId, eventsEnabled: true },
        undefined, this.commandTimeout,
      ), "Browser.setDownloadBehavior");
      entry.downloadsIsolated = false; entry.downloadsDenied = true;
      this.downloadDenyErrors.delete(id);
      if (!entry.downloadsReason) entry.downloadsReason = "closing";
    } catch (denyError) {
      console.error(`Profile close download deny failed: ${formatCDPDiagnostic(denyError)}`);
      entry.downloadsIsolated = false; entry.downloadsDenied = false; entry.downloadsReason = "deny_failed";
      // Record beyond the entry (wave55): dispose success deletes the
      // entry, and the failed deny was the only sign downloads could
      // escape during the close window. list() surfaces it until a
      // later close/open denies cleanly.
      this.downloadDenyErrors.add(id);
      while (this.downloadDenyErrors.size > 128) this.downloadDenyErrors.delete(this.downloadDenyErrors.values().next().value);
    }
    let saveError = null;
    const persistForClose = async () => {
      if (!persistCookies) return;
      // Dispose destroys the cookie source: one retry before giving up.
      // A later successful persist (residual-close re-persist, wave50)
      // must clear an earlier failure: the jar landed, reporting save
      // failure then misleads the user and fails shutdown (wave52).
      saveError = null;
      await this.persistCookies(entry).catch(async () => {
        await this.persistCookies(entry).catch((error) => { saveError = error; });
      });
    };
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
    // A getTargets error is not evidence of NO foreign page either
    // (wave45): falling through to dispose killed the foreign page
    // and reported success. Fail closed like every other verify in
    // this file; the entry is retained and close is retryable,
    // killing another owner's page is not.
    const foreignBlockerPresent = async () => {
      try {
        const targetInfos = targetInfosOf(await this.cdp("Target.getTargets", {}, undefined, this.commandTimeout));
        return targetInfos.some(
          (target) =>
            target.type === "page" &&
            (target.browserContextId === entry.browserContextId || entry.targets.has(target.targetId)) &&
            this.ownership.ownerOf(target.targetId) &&
            !this.ownership.isOwner(target.targetId, "profile:" + entry.id),
        );
      } catch (verifyError) {
        console.error(`Profile close pre-check failed: ${formatCDPDiagnostic(verifyError)}`);
        return true;
      }
    };
    let foreignBlocker = await foreignBlockerPresent();
    if (foreignBlocker) {
      // Insurance snapshot before retaining (entry stays live, retryable).
      await persistForClose();
      // Entry retained with a save error and no pending timer: schedule
      // the bounded retry instead of freezing login state (wave35).
      if (saveError) this.schedulePersistRetry(entry, entry.persistGeneration || 0, this.persistThrottleMs, 0, { reset: true });
      throw new Error(
        "浏览器档案关闭失败，旧窗口可能仍在运行，已保留追踪记录，请重试" +
          (saveError ? "；且 Cookie 保存失败，登录状态可能未保留" : ""),
      );
    }
    // Persist AFTER the pre-check, tight against dispose: snapshotting
    // before the (up to commandTimeout) pre-check silently lost cookies
    // the page set/rotated in that window and still reported success
    // (wave49). The dispose flight itself remains a residual window.
    await persistForClose();
    // Persist can span multiple CDP timeouts: a foreign page arriving
    // (popup claimed by login/audit) in that window was dispose-killed
    // on the strength of the stale pre-check (wave55). Re-check tight
    // against dispose; the snapshot above is the insurance copy.
    if (await foreignBlockerPresent()) {
      if (saveError) this.schedulePersistRetry(entry, entry.persistGeneration || 0, this.persistThrottleMs, 0, { reset: true });
      throw new Error(
        "浏览器档案关闭失败，旧窗口可能仍在运行，已保留追踪记录，请重试" +
          (saveError ? "；且 Cookie 保存失败，登录状态可能未保留" : ""),
      );
    }
    try {
      requireVoid(await this.cdp("Target.disposeBrowserContext", { browserContextId: entry.browserContextId }, undefined, this.commandTimeout), "Target.disposeBrowserContext");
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
        // closeTarget can return before the tab is actually gone
        // (wave58): three immediate re-checks all saw the still-
        // closing tab and refused the close, retaining the entry for
        // a window that died moments later. Wait a bounded grace
        // before the next verify (and the final one below); a
        // foreign-only blocker issued no close and does not wait.
        if (residual.length && this.closeGraceMs) {
          await new Promise((resolve) => setTimeout(resolve, this.closeGraceMs));
        }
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
      if (saveError) this.schedulePersistRetry(entry, entry.persistGeneration || 0, this.persistThrottleMs, 0, { reset: true });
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
      // The residual-close loop kept pages alive for up to rounds of
      // commandTimeout after the pre-dispose snapshot; cookies set or
      // rotated in that window were silently lost on clean success
      // (wave50, wave49's window on the dispose-failure branch).
      // Context is still alive here, so snapshot again before the
      // second dispose destroys the source.
      await persistForClose();
      // Tabs are gone but the context storage partition may live on:
      // retry dispose once, else register orphan for shutdown/open retry.
      try { requireVoid(await this.cdp("Target.disposeBrowserContext", { browserContextId: entry.browserContextId }, undefined, this.commandTimeout), "Target.disposeBrowserContext"); }
      catch (disposeError) { if (!isUnknownContext(disposeError, entry.browserContextId)) this.addOrphanContext(entry.browserContextId, entry.proxy); }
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
    entry.navPending?.clear();
    entry.navSuperseded?.clear();
    // Orphaned context keeps its proxy (transferred above, wave50);
    // closing here freed the port for another profile to rebind.
    if (!this.orphanContexts.has(entry.browserContextId)) entry.proxy?.close();
    if (saveError) {
      const failure = new Error("浏览器档案已关闭，但 Cookie 保存失败，登录状态可能未保留");
      if (saveError?.code) failure.code = saveError.code;
      throw failure;
    }
  }

  async wipeCookieFile(id) {
    if (typeof id !== "string" || !idPattern.test(id)) throw new Error("浏览器档案无效");
    // Queued jar delete (wave50): wiping by path bypassed the
    // per-account save queue, so a save queued before rotate/remove
    // landed after the wipe and resurrected the old identity.
    if (typeof this.cookies.delete === "function") {
      await this.cookies.delete(id);
      const stillThere = await access(join(this.cookies.directory, id)).then(() => true, () => false);
      if (stillThere) throw new Error("浏览器档案数据删除失败，旧数据仍在");
      return;
    }
    const file = join(this.cookies.directory, id);
    await removeAndVerify(file, { force: true });
    // Crash-residual save temp files (<id>.<uuid>) and quarantined
    // corrupt jars (<id>.corrupt-<ts>, from load()) hold the same
    // encrypted identity; rotate/remove must not leave it on disk.
    const { readdir } = await import("node:fs/promises");
    const names = await readdir(this.cookies.directory).catch((e) => { if (e?.code === "ENOENT") return []; throw e; });
    for (const name of names) {
      if (name.startsWith(id + ".") && (/^[a-f0-9-]{36}$/.test(name.slice(id.length + 1)) || /^corrupt-(\d+|[a-f0-9-]{36})$/.test(name.slice(id.length + 1)))) {
        await removeAndVerify(join(this.cookies.directory, name), { force: true });
      }
    }
  }

  throwIfStale(stale) {
    if (stale?.()) { const e = new Error("浏览器操作已过期，请重试"); e.code = "browser_stale"; throw e; }
  }

  // Rotate/remove destroy the identity: an orphaned context of this
  // profile is a live copy of that identity (storage partition, route
  // proxy, ownership claim) that closeLocked no longer sees once the
  // entry is gone, and the 30s-cooldown open retry may skip it while a
  // second context is built beside it. Force-dispose own orphans here
  // (wave52); a survivor stays tracked for open/shutdown retry and
  // shutdown failure reporting (established orphan model, wave6) --
  // blocking rotate/remove forever on a persistently failing dispose
  // would trap the identity instead of destroying it.
  async disposeOwnOrphans(id) {
    const own = [...this.orphanContexts].filter(
      (ctx) => this.ownership.ownerOf(ctx) === "profile:" + id);
    if (!own.length) return;
    const timeout = Math.min(this.commandTimeout || 12000, 2000);
    await Promise.allSettled(own.map(async (ctx) => {
      const done = () => { this.orphanContexts.delete(ctx); this.orphanAttemptedAt.delete(ctx); this.orphanProxies.get(ctx)?.close(); this.orphanProxies.delete(ctx); const o = this.ownership.ownerOf(ctx); if (o) this.ownership.releaseId(ctx, o); };
      try { requireVoid(await this.cdp("Target.disposeBrowserContext", { browserContextId: ctx }, undefined, timeout), "Target.disposeBrowserContext"); done(); }
      catch (error) { if (isUnknownContext(error, ctx)) done(); }
    }));
  }

  async rotate(id, { stale } = {}) {
    if (typeof id !== "string" || !idPattern.test(id)) throw new Error("浏览器档案无效");
    if (this.shuttingDown) throw new Error("浏览器正在退出，无法轮换档案");
    return this.enqueue(id, async () => {
      await this.closeLocked(id, { persistCookies: false });
      await this.disposeOwnOrphans(id);
      // Stale can flip during the long close; re-check before the
      // destructive wipe so a host-timed-out rotate does not delete
      // the jar after the user was told it failed.
      this.throwIfStale(stale);
      await this.wipeCookieFile(id);
      // Stale flipping during the wipe must not land success (wave41
      // handoff rule); retry is idempotent.
      this.throwIfStale(stale);
      this.cookieSaveErrors.delete(id); this.cookieSaveErrorCodes.delete(id); this.cookieSaveErrorSeq.delete(id);
      // The deny_failed ghost (wave55) is about the destroyed
      // identity's close window; rotate must clear it like the
      // cookie-save records or list() reports it forever (wave59).
      this.downloadDenyErrors.delete(id);
    }, { stale });
  }

  async remove(id, { stale } = {}) {
    if (typeof id !== "string" || !idPattern.test(id)) throw new Error("浏览器档案无效");
    if (this.shuttingDown) throw new Error("浏览器正在退出，无法删除档案");
    return this.enqueue(id, async () => {
      if (this.downloadBaseInvalid) throw new Error("下载目录配置无效，已拒绝删除");
      // Pin the download base by fd before destroying identity: a
      // rejected remove must leave cookies/profile intact for retry,
      // and deleting by path after the long close followed a base
      // swapped for a symlink in the window (TOCTOU). ENOENT pins
      // "nothing to delete" instead of re-resolving the path later.
      let baseHandle = null;
      if (this.downloadBase) {
        // Ancestor symlink: fd pin would pin the victim inode and the
        // recursive delete would follow it. Reject before any wipe.
        try { await this.assertDownloadBaseAncestors(); }
        catch { throw new Error("下载目录不安全，已拒绝删除"); }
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
        await this.disposeOwnOrphans(id);
        this.throwIfStale(stale);
        await this.wipeCookieFile(id);
        // Second destructive segment (downloads) gets its own gate:
        // stale flipping during the wipe must not start it (wave43).
        this.throwIfStale(stale);
        this.cookieSaveErrors.delete(id); this.cookieSaveErrorCodes.delete(id); this.cookieSaveErrorSeq.delete(id);
        if (this.downloadBase) {
          // Re-pin the base at the delete segment (wave69): the pin
          // above predates the long close/wipe window. ENOENT then
          // (baseHandle null) does not mean nothing to delete now —
          // an in-flight download landing during close recreates
          // base/profile-<id>/file, and skipping the segment reported
          // success with that file left on disk. Symmetrically, a
          // pinned base renamed away and recreated as a real directory
          // leaves residue in the new inode that deleting only the
          // pinned inode misses. Re-validate ancestors and re-open
          // O_NOFOLLOW; a symlink/file rebuild is never followed.
          // With a pinned inode already verified for deletion, an
          // unsafe rebuild keeps wave21 semantics (delete pinned,
          // touch nothing through the link, succeed); with no pin,
          // residue behind the link is unverifiable, so fail closed.
          const leaf = "profile-" + id;
          let currentHandle = null;
          let rebuildUnsafe = false;
          try { await this.assertDownloadBaseAncestors(); }
          catch { rebuildUnsafe = true; }
          if (!rebuildUnsafe) {
            try {
              currentHandle = await open(this.downloadBase, fsConstants.O_RDONLY | fsConstants.O_DIRECTORY | (fsConstants.O_NOFOLLOW || 0));
            } catch (e) {
              if (e?.code === "ENOENT") currentHandle = null;
              else if (e?.code === "ELOOP" || e?.code === "ENOTDIR") rebuildUnsafe = true;
              else throw e;
            }
          }
          try {
            const handles = [];
            if (baseHandle) handles.push(baseHandle);
            if (currentHandle) {
              const [current, pinned] = await Promise.all([
                currentHandle.stat(),
                baseHandle ? baseHandle.stat() : null,
              ]);
              if (!pinned || current.dev !== pinned.dev || current.ino !== pinned.ino) {
                handles.push(currentHandle);
              }
            }
            for (const handle of handles) {
              // /proc/self/fd pins the validated inode; leaf/nested
              // symlinks are unlinked, not followed, by rm. Fall back
              // to a dev/ino recheck where procfs is unavailable: only
              // the inode still at the path can be addressed there.
              const procBase = `/proc/self/fd/${handle.fd}`;
              const procUsable = await access(procBase).then(() => true, () => false);
              if (procUsable) {
                await removeAndVerify(`${procBase}/${leaf}`, { recursive: true, force: true });
              } else {
                const pinned = await handle.stat();
                const now = await lstat(this.downloadBase).catch(() => null);
                if (!now || now.isSymbolicLink() || now.dev !== pinned.dev || now.ino !== pinned.ino) {
                  throw new Error("下载目录在删除期间发生变化，已拒绝删除下载文件");
                }
                await removeAndVerify(join(this.downloadBase, leaf), { recursive: true, force: true });
              }
            }
            if (rebuildUnsafe && !baseHandle) {
              throw new Error("下载目录不安全，已拒绝删除下载文件");
            }
          } finally {
            await currentHandle?.close().catch(() => {});
          }
        }
        this.throwIfStale(stale);
        // Clear the deny_failed ghost (wave55) only once the whole
        // remove landed: clearing with the cookie records above
        // would drop it even when the download delete then failed
        // and the identity record must stay visible for retry.
        this.downloadDenyErrors.delete(id);
      } finally {
        await baseHandle?.close().catch(() => {});
      }
    }, { stale });
  }

  addOrphanContext(ctx, proxy = null) {
    this.orphanContexts.delete(ctx);
    this.orphanContexts.add(ctx);
    if (proxy) this.orphanProxies.set(ctx, proxy);
    while (this.orphanContexts.size > 64) {
      const evicted = this.orphanContexts.keys().next().value;
      this.orphanContexts.delete(evicted);
      this.orphanAttemptedAt.delete(evicted);
      // Cap eviction abandons the context; its proxy cannot be kept
      // unbounded either (counted in droppedOrphans below).
      this.orphanProxies.get(evicted)?.close();
      this.orphanProxies.delete(evicted);
      // Evicted orphans are never retried; release the claim or claims
      // grow without bound under a persistent dispose failure.
      const owner = this.ownership.ownerOf(evicted);
      if (owner) this.ownership.releaseId(evicted, owner);
      this.droppedOrphans = (this.droppedOrphans || 0) + 1;
    }
  }

  async retryOrphanContexts({ force = false } = {}) {
    // Coalesce concurrent retries (parallel opens of other profiles each
    // retry at openLocked): without an in-flight gate N opens fan out N
    // disposes per orphan and each open waits on the duplicate timeout.
    // A force (shutdown) retry must not be swallowed by an in-flight
    // non-force flight whose snapshot/cooldown excludes orphans the
    // force call exists to attempt (wave48): wait it out, then run.
    while (this.orphanRetryPromise) {
      const flight = this.orphanRetryPromise;
      if (!force) return flight;
      await flight.catch(() => {});
      if (this.orphanRetryPromise === flight) this.orphanRetryPromise = null;
    }
    const timeout = Math.min(this.commandTimeout || 12000, 2000);
    // Snapshot + per-ctx cooldown (wave46): the old flight kept
    // absorbing late orphans (unbounded rounds) and left no failure
    // memory, so every sequential open re-fired up to 64 disposes and
    // waited the full timeout before starting. New orphans still try
    // immediately; shutdown forces past the cooldown.
    const now = Date.now();
    const pending = [...this.orphanContexts].filter(
      (ctx) => force || now - (this.orphanAttemptedAt.get(ctx) || 0) >= 30000);
    if (!pending.length) return;
    for (const ctx of pending) this.orphanAttemptedAt.set(ctx, now);
    const flight = (async () => {
      await Promise.allSettled(pending.map(async (ctx) => {
        const done = () => { this.orphanContexts.delete(ctx); this.orphanAttemptedAt.delete(ctx); this.orphanProxies.get(ctx)?.close(); this.orphanProxies.delete(ctx); const o=this.ownership.ownerOf(ctx); if (o) this.ownership.releaseId(ctx, o); };
        try { requireVoid(await this.cdp("Target.disposeBrowserContext", { browserContextId: ctx }, undefined, timeout), "Target.disposeBrowserContext"); done(); }
        catch (error) { if (isUnknownContext(error, ctx)) done(); }
      }));
    })();
    this.orphanRetryPromise = flight;
    try { await flight; } finally { if (this.orphanRetryPromise === flight) this.orphanRetryPromise = null; }
  }

  shutdown() {
    // Idempotent (wave45): a second call (SIGTERM re-entry between
    // summary and exit) recomputed from drained state and washed
    // recorded save failures into a clean summary / exit 0.
    if (!this.shutdownPromise) this.shutdownPromise = this.shutdownOnce();
    return this.shutdownPromise;
  }

  async shutdownOnce() {
    this.shuttingDown = true;
    // Close every known profile first, each on its own queue: draining
    // all queues before snapshotting let one hung queued op (a
    // cookies.save / activateTab wait with no CDP timeout) block the
    // persist+close of every idle profile until the host killed the
    // process (wave39). Work queued before shutdown for a profile not
    // yet in the snapshot (a pending open) is drained below and the
    // profile it creates is closed in the next round; open/rotate/
    // remove arriving after shutdown began are already rejected.
    const attempted = new Set();
    const resultsById = new Map();
    // Baseline for save errors recorded during the drain by profiles
    // that never entered the snapshot (created and closed by queued
    // work): without it their lost login state summary as clean and
    // the caller exits zero (wave42).
    const saveErrorBaseline = new Map(this.cookieSaveErrorSeq);
    // Same baseline for deny_failed ghosts (wave65): a ghost recorded
    // before shutdown for an idle profile is not shutdown's failure,
    // but one created (or re-confirmed on an attempted profile) during
    // the drain means downloads may have escaped isolation while
    // closing and must not summary as clean.
    const denyErrorBaseline = new Set(this.downloadDenyErrors);
    // Overall deadline (wave43): batch close, queue drain and orphan
    // retry each waited unbounded, so one hung op (save/load/activate
    // with no timeout, or late work arriving forever) meant summary
    // never returned and the host kill lost every profile's report.
    // On expiry, queued-not-started work is abandoned via the enqueue
    // guard; running work cannot be cancelled, caller exits on summary.
    const deadlineAt = Date.now() + this.shutdownTimeoutMs;
    let timedOut = false;
    const waitBounded = async (promise) => {
      const remaining = deadlineAt - Date.now();
      if (remaining <= 0) { timedOut = true; return null; }
      let timer;
      const result = await Promise.race([
        promise,
        new Promise((resolve) => { timer = setTimeout(() => resolve(null), remaining); }),
      ]);
      clearTimeout(timer);
      if (result === null) timedOut = true;
      return result;
    };
    for (;;) {
      const ids = [...this.profiles.keys()].filter((id) => !attempted.has(id));
      if (ids.length) {
        for (const id of ids) attempted.add(id);
        const results = await waitBounded(Promise.allSettled(
          ids.map((id) => this.enqueue(id, () => this.closeLocked(id, { persistCookies: true }), { force: true })),
        ));
        if (timedOut) break;
        ids.forEach((id, index) => resultsById.set(id, results[index]));
        continue;
      }
      if (this.queues.size) {
        await waitBounded(Promise.allSettled([...this.queues.values()]));
        if (timedOut) break;
        continue;
      }
      if (this.applyChains.size) {
        // In-flight region replay (wave54): summary must not go final
        // while Emulation CDP is still landing.
        await waitBounded(Promise.allSettled(
          [...this.applyChains.values()].map((chain) => chain.promise).filter(Boolean)));
        if (timedOut) break;
        continue;
      }
      break;
    }
    // Work enqueued during the close batch / orphan retry (late destroy
    // notices, late close/cookie ops) must not run after shutdown
    // returns and race Browser.close/exit or persist after the summary
    // is final. No fixed round cap: the old 10-round limit returned
    // with queues still pending under staggered late arrivals (wave39).
    // Self-perpetuating sources are already cut off (persist retries
    // do not arm during shutdown), so this drains external work only.
    if (!timedOut) {
      // Orphans added during a force flight (late close whose queue
      // already drained) were lost: the break only checked queues,
      // so they got zero shutdown dispose attempts (wave48). Loop
      // until a flight ends with no orphan that was not in it.
      let attemptedOrphans = new Set();
      for (;;) {
        const flightOrphans = new Set(this.orphanContexts);
        await waitBounded(this.retryOrphanContexts({ force: true }));
        if (timedOut) break;
        const freshOrphans = [...this.orphanContexts].some((ctx) => !flightOrphans.has(ctx) && !attemptedOrphans.has(ctx));
        attemptedOrphans = flightOrphans;
        if (!this.queues.size && !freshOrphans) break;
        while (this.queues.size && !timedOut) await waitBounded(Promise.allSettled([...this.queues.values()]));
        if (timedOut) break;
        if (!this.orphanContexts.size && !this.queues.size) break;
      }
    }
    this.shutdownSummaryFinal = true;
    // Report a summary instead of swallowing failures into an
    // id-less log line: the caller (SIGTERM handler) can log which
    // profiles lost login state and exit non-zero. Still never throws,
    // so existing callers that ignore the result are unaffected.
    // A profile whose batch close failed but which a late destroy
    // notice then closed (and persisted) during the drain is closed,
    // not failed: judge by the final state, not the batch result
    // alone. Closed-but-save-failed keeps its cookieSaveErrors record
    // and stays a failure: the login state really was lost.
    const failures = [];
    for (const [id, result] of resultsById) {
      // Closed-but-save-failed rejection is itself proof of loss even
      // when its cookieSaveErrors record was evicted past the 128 cap;
      // judging only by map presence fake-closed it (wave49).
      if (result.status === "rejected" && (this.profiles.has(id) || this.cookieSaveErrors.has(id)
        || String(result.reason?.message || "").startsWith("浏览器档案已关闭，但 Cookie 保存失败"))) {
        console.error(`Profile shutdown close failed (profile ${id}): ${formatCDPDiagnostic(result.reason)}`);
        failures.push({ id, error: String(result.reason?.message || result.reason) });
      } else if (this.cookieSaveErrors.has(id)) {
        // Batch close was a fulfilled no-op because a queued destroy
        // notice closed the profile first and its persist failed: the
        // rejection belonged to that discarded caller, but login state
        // was still lost and must not summary as clean closed (wave40).
        failures.push({ id, error: this.cookieSaveErrors.get(id) });
      }
    }
    for (const [id, error] of this.cookieSaveErrors) {
      if (!resultsById.has(id) && saveErrorBaseline.get(id) !== this.cookieSaveErrorSeq.get(id)) {
        failures.push({ id, error });
      }
    }
    for (const id of this.downloadDenyErrors) {
      // Attempted profiles count even when the ghost pre-dates
      // shutdown: a successful deny during their close deletes the
      // record, so presence at summary time means this shutdown's
      // close (or a queued destroy notice that beat it) failed to
      // deny. Non-attempted ids count only when newly recorded.
      if ((attempted.has(id) || !denyErrorBaseline.has(id))
        && !failures.some((f) => f.id === id)) {
        failures.push({ id, error: "浏览器档案关闭时未能禁止下载，下载可能已逃逸隔离 (downloads_deny_failed)" });
      }
    }
    if (timedOut) {
      const stuck = new Set([...this.profiles.keys(), ...this.queues.keys(), ...attempted]);
      for (const id of stuck) {
        if (this.profiles.has(id) || this.queues.has(id)) {
          if (!failures.some((f) => f.id === id)) {
            failures.push({ id, error: "shutdown timed out before profile close/persist completed" });
          }
        }
      }
    }
    // A region replay still in flight at summary time (shutdown
    // deadline expired while draining applyChains, wave54) means
    // Emulation CDP lands after the summary is final and its outcome
    // is unknown at exit: the profile may be closed and persisted,
    // but the shutdown was not clean and must not exit zero (wave73).
    for (const [targetId, chain] of this.applyChains) {
      const id = chain.profileId || targetId;
      if (!failures.some((f) => f.id === id)) {
        failures.push({ id, error: "shutdown timed out before region replay (applySession) completed" });
      }
    }
    for (const ctx of this.orphanContexts) failures.push({ id: ctx, error: "orphan browser context dispose failed" });
    if (this.droppedOrphans) failures.push({ id: "orphan-contexts", error: `${this.droppedOrphans} orphan browser contexts dropped (cap) without dispose` });
    return { closed: [...attempted].filter((id) => !this.profiles.has(id) && !failures.some((f) => f.id === id)), failures };
  }
}
