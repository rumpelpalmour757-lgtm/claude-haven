// Chromium is controlled through inherited pipes, never an exposed CDP port.
import { spawn, execFile } from "node:child_process";
import { promisify } from "node:util";
const runFile = promisify(execFile);
import { readFileSync, writeFileSync, mkdirSync, existsSync, rmSync, chmodSync, constants } from "node:fs";
import { open } from "node:fs/promises";
import http from "node:http";
import { auditBrowser, classifyAuditFailure, waitUntilTabOpenSettles } from "./browser-audit.mjs";
import { saveHomepage } from "./browser-homepage.mjs";
import { BrowserVault } from "./browser-vault.mjs";
import { LoginBrowser, formatCDPDiagnostic, isClaudeSignIn } from "./browser-login.mjs";
import { ProfileBrowser } from "./browser-profiles.mjs";
import { OpeningGate } from "./browser-opening-gate.mjs";
import { PrivateBrowser } from "./browser-private.mjs";
import { OwnershipRegistry } from "./browser-ownership.mjs";
import { browserCookies, AccountLoginCookies } from "./browser-cookies.mjs";
import { BrowserExtensions, extensionUploadLimit } from "./browser-extensions.mjs";
import { BrowserHistory } from "./browser-history.mjs";
import { BrowserClipboard } from "./browser-clipboard.mjs";
import { BrowserVisibility, rememberOpener, targetAfterClose } from "./browser-visibility.mjs";
import { BrowserWheel, createActivitySignal, createPointerProbe } from "./browser-wheel.mjs";
import { nativeInput } from "./native-input.mjs";
import { createDisplaySettings, displayDensity } from "./display-density.mjs";
import { DownloadManager } from "./browser-downloads.mjs";
import { UploadManager, uploadLimit } from "./browser-uploads.mjs";
import { createHash, randomUUID, timingSafeEqual } from "node:crypto";

const config = JSON.parse(
  readFileSync("/etc/workbench/browser-control.json", "utf8"),
);
const displayScale = config.display_scale === 1.5 ? 1.5 : 2;
const themeFile = "/home/cage-browser/theme.json";
let browserTheme = "";
try {
  const saved = JSON.parse(readFileSync(themeFile, "utf8")).variant;
  if (saved === "light" || saved === "dark") browserTheme = saved;
} catch {}
// Started before Chromium, which then opens at this density.
const displaySettings = createDisplaySettings({ file: "/home/cage-browser/.cache/display/xsettings.conf", initial: displayScale, initialTheme: browserTheme });
process.on("exit", () => displaySettings.close());
const selectionFile = "/home/cage-browser/workbench-state.json";
const homepageFile = "/home/cage-browser/homepage.json";
let homeURL = "https://www.bing.com/";
try {
  homeURL = checkedURL(JSON.parse(readFileSync(homepageFile, "utf8")).url);
} catch {}
let restoreURL = "";
try {
  restoreURL = JSON.parse(readFileSync(selectionFile, "utf8")).url || "";
} catch {}
function rememberSelection() {
  const tab = targets.get(activeId);
  if (tab && !tab.login && !tab.incognito && !tab.routeScoped && !tab.profileId)
    try {
      writeFileSync(selectionFile, JSON.stringify({ url: tab.url }), {
        mode: 0o600,
      });
    } catch {}
}
const downloadPath = "/home/cage-browser/Downloads";
mkdirSync(downloadPath, { recursive: true });
const browserBinary = "/usr/bin/chromium";
const splitDirectory = "/usr/local/lib/cage-split";
const extensionId = createHash("sha256").update(splitDirectory).digest("hex").slice(0, 32)
  .replace(/./g, c => String.fromCharCode(97 + parseInt(c, 16)));
const splitURL = `chrome-extension://${extensionId}/control.html`;
const settingsURL = `chrome-extension://${extensionId}/settings.html`;
const extensionRepairURL = "chrome://extensions/?cage-browser-controller";
const isSettingsTab = tab => tab.url === settingsURL || tab.url.startsWith(settingsURL + "#");
const publicURL = tab => isSettingsTab(tab) ? "cage://settings" + new URL(tab.url).hash : tab.url;
let splitView = null, splitSession, splitTarget, splitOpening, resizeTimer;
const favicons = new Map(), faviconRequests = new Map(), documents = new Map();

function isBrowserTab(target) {
  return target.type === "page" && target.url !== splitURL &&
    target.url !== extensionRepairURL &&
    !target.url.startsWith("devtools://") && !auditExclusions.has(target.browserContextId) &&
    !auditExclusions.has(target.targetId) && !auditExclusions.has(target.url) &&
    !ownership.isHidden(target.browserContextId) && !ownership.isHidden(target.targetId);
}

const flags = [
  `--load-extension=${splitDirectory}`,
  "--user-data-dir=/home/cage-browser/profile",
  "--remote-debugging-pipe",
  // The pipe carries user interaction. Set this before any document is created
  // so normal pages, login popups and private contexts share the native getter.
  "--disable-blink-features=AutomationControlled",
  // Kiosk mode blocks Chromium's DevTools UI, including F12. Ordinary
  // fullscreen keeps the guest browser chrome hidden while allowing inspection.
  "--start-fullscreen",
  "--no-first-run",
  "--restore-last-session",
  "--no-default-browser-check",
  "--disable-quic",
  "--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
  "--disable-session-crashed-bubble",
  "--window-size=1440,900",
  ...(displaySettings.available ? [] : [`--force-device-scale-factor=${displayScale}`]),
  // The languages offered to websites come from the profile preferences
  // written before this service starts.
  `--lang=${process.env.BROWSER_LANG || "en-US"}`,
];
const freshProfile = !existsSync("/home/cage-browser/profile/Default/Sessions");
if (freshProfile) flags.push("about:blank");
const chrome = spawn(browserBinary, flags, {
  stdio: ["ignore", "ignore", "inherit", "pipe", "pipe"],
});
let sequence = 0,
  buffer = Buffer.alloc(0),
  activeId = "",
  ready = false;
let shuttingDown = false;
const events = new Set();
let navigation = { id: "", back: false, forward: false }, navigationSequence = 0;
// Context IDs and unique blank-page URLs are registered before target creation.
const auditExclusions = new Set();
const auditCreations = new Set(), deferredTargetInfo = new Map();
const openingGate = new OpeningGate();
// Drain tabs deferred during opens: attach (applying profile region)
// and re-sync visibility once the last open finishes (wave29).
function endOpening() {
  for (const id of openingGate.end()) {
    if (targets.has(id) && !sessions.has(id)) {
      // One retry: a transient attach failure otherwise left the tab
      // on host region forever with no error anywhere (wave31).
      void session(id).catch(() => session(id)).catch((error) => {
        console.error(`Opening-gate drain attach failed for ${id}: ${error?.message || error}`);
      });
    }
  }
  if (!openingGate.active) void visibility.sync().catch(() => {});
}
const ownership = new OwnershipRegistry();
const loginBrowser = new LoginBrowser(cdp, new AccountLoginCookies("/home/cage-browser/LoginProfiles"), { ownership });
const profileBrowser = new ProfileBrowser(cdp, new AccountLoginCookies("/home/cage-browser/BrowserProfiles"), { downloadBase: downloadPath, ownership });
const privateBrowser = new PrivateBrowser(cdp, downloadPath, { ownership });
const browserExtensions = new BrowserExtensions({ directory: "/home/cage-browser", cdp, control: splitController, protectedID: extensionId });
const browserHistory = new BrowserHistory({ cdp, control: splitController });
const pending = new Map(),
  targets = new Map(),
  sessions = new Map();
const closingTargets = new Map();
const agentDestroyedIds = new Map();
const knownNonPageIds = new Map();
const pendingDestroyed = new Set();
function notifyDestroyed(targetId) {
  if (typeof targetId !== "string" || !targetId || targetId.length > 256) return;
  // Destroy notices must not be dropped by the mutate cap (closing >32
  // tabs leaked contexts/proxies and lost cookie saves). Dispatch
  // immediately without awaiting completion: profile targetClosed
  // enqueues synchronously on its per-profile lane and login deletes
  // its tables synchronously, so per-owner order is preserved while a
  // slow cookie save in one profile cannot head-of-line block another
  // profile's last-tab close (context/proxy release + persist).
  if (pendingDestroyed.has(targetId)) return;
  if (pendingDestroyed.size > 4096) {
    // Overflow: dispatch anyway for ids an owner tracks (dropping a
    // last-tab notice leaks the entry until reopen/shutdown); unknown
    // ids are cheap no-ops but unbounded floods are shed.
    if (!profileBrowser.targets.has(targetId) && !loginBrowser.targets.has(targetId)) return;
  }
  pendingDestroyed.add(targetId);
  void Promise.allSettled([loginBrowser.targetClosed(targetId), profileBrowser.targetClosed(targetId)])
    .finally(() => pendingDestroyed.delete(targetId));
}
function rememberAgentDestroyed(id) {
  if (!id) return;
  agentDestroyedIds.delete(id);
  agentDestroyedIds.set(id, Date.now());
  while (agentDestroyedIds.size > 512) agentDestroyedIds.delete(agentDestroyedIds.keys().next().value);
}
function forgetTarget(targetId, { notify = true } = {}) {
  ownership.releaseId(targetId, "agent:normal");
  rememberAgentDestroyed(targetId);
  auditExclusions.delete(targetId);
  deferredTargetInfo.delete(targetId);
  openingGate.forget(targetId);
  inspectors.delete(targetId);
  closingTargets.get(targetId)?.();
  if (notify) {
notifyDestroyed(targetId);
  }
  if (!targets.has(targetId)) return;
  const closed = targets.get(targetId);
  const wasPrivate = closed.incognito;
  vault.remove(targetId);
  targets.delete(targetId);
  browserClipboard.detachTab(targetId);
  favicons.delete(targetId);
  documents.delete(targetId);
  faviconRequests.delete(targetId);
  if (splitView && [splitView.left, splitView.right].includes(targetId)) splitView = null;
  uploads.cancelTab(targetId);
  for (const [sid, tab] of uploadSessions) if (tab === targetId) uploadSessions.delete(sid);
  sessions.get(targetId)?.then(sid => browserWheel.forget(sid), () => {});
  sessions.delete(targetId);
  if (wasPrivate) void internalCoalesce('prune', () => privateBrowser.prune()).catch(() => {});
  if (activeId === targetId) {
    activeId = targetAfterClose(targets, closed);
    if (activeId) void activate(activeId).catch(() => {});
  }
}
const homepageRedirects = new Map();
const isNativeNewTab = url => /^chrome:\/\/(newtab|new-tab-page|new-tab-page-third-party)\/?(?:[?#].*)?$/.test(url);
// Developer tools share the window with the page they inspect, or cover it.
const inspectors = new Set();
const pointerProbe = createPointerProbe();
const displayActivity = createActivitySignal({ path: "/home/cage-browser/.cache/display/activity.sock" });
process.on("exit", () => { pointerProbe.close(); displayActivity.close(); });
// A scrolled distance goes to the one page that fills the window. Two panes,
// developer tools and a hidden window keep the wheel steps of the display.
const browserWheel = new BrowserWheel({
  cdp,
  pointer: pointerProbe,
  activity: displayActivity,
  target: async () => {
    if (!ready || !targets.has(activeId) || splitView || inspectors.size || !visibility.visible) return null;
    return session(activeId).catch(() => null);
  },
});
let browserVNCViewers = false;
function canHideBrowser() {
  // Legacy viewers connect directly to the loopback VNC server. Keep their
  // window visible after the last managed workbench viewer disconnects.
  for (const file of ["/proc/net/tcp", "/proc/net/tcp6"]) {
    const entries = readFileSync(file, "utf8").trim().split("\n").slice(1);
    if (entries.some(line => {
      const fields = line.trim().split(/\s+/);
      return fields[3] === "01" && fields[1].endsWith(":3E1C");
    })) { browserVNCViewers = true; return false; }
  }
  browserVNCViewers = false;
  return true;
}
const visibility = new BrowserVisibility(cdp, () => [...targets.keys()], canHideBrowser, () => activeId);
let checkingBrowserViewers = false;
setInterval(() => {
  if (!ready || visibility.visible || checkingBrowserViewers) return;
  const previous = browserVNCViewers;
  try { canHideBrowser(); } catch { return; }
  if (previous === browserVNCViewers) return;
  checkingBrowserViewers = true;
  void visibility.sync().catch(() => {}).finally(() => { checkingBrowserViewers = false; });
}, 1000).unref();
const browserClipboard = new BrowserClipboard(cdp, ({ id, text, context }) => {
  if (id !== activeId || !targets.has(id)) return;
  const payload = "event: clipboard\ndata: " + JSON.stringify({ id, text, context }) + "\n\n";
  for (const stream of events) writeEvent(stream, payload);
}, { source: clipboardSource });
async function clipboardSource() {
  const { browserContextId } = await cdp("Target.createBrowserContext", { disposeOnDetach: true });
  if (!browserContextId || typeof browserContextId !== "string") throw new Error("duplicate browser context");
  ownership.claim(browserContextId, "clipboard-source", { kind: "context", hidden: true });
  auditExclusions.add(browserContextId);
  let claimedTargetId = "";
  try {
    const origin = "http://127.0.0.1:18500";
    await cdp("Browser.grantPermissions", { browserContextId, origin, permissions: ["clipboardReadWrite", "clipboardSanitizedWrite"] });
    const { targetId } = await cdp("Target.createTarget", { browserContextId, url: origin, hidden: true, background: true });
    if (!targetId || typeof targetId !== "string") throw new Error("duplicate target");
    ownership.claim(targetId, "clipboard-source", { hidden: true }); claimedTargetId = targetId;
    const { sessionId } = await cdp("Target.attachToTarget", { targetId, flatten: true });
    for (let attempt = 0; attempt < 40; attempt++) {
      const ready = await cdp("Runtime.evaluate", { expression: "!!navigator.clipboard", returnByValue: true }, sessionId);
      if (ready.result?.value) return sessionId;
      await new Promise(resolve => setTimeout(resolve, 50));
    }
    throw new Error("Clipboard source page unavailable");
  } catch (error) {
    // Only dispose/release what we claimed; a conflict means the id is
    // another owner's live context.
    if (claimedTargetId) ownership.releaseId(claimedTargetId, "clipboard-source");
    if (ownership.isOwner(browserContextId, "clipboard-source")) {
      await cdp("Target.disposeBrowserContext", { browserContextId }).then(
        () => ownership.releaseId(browserContextId, "clipboard-source"), () => {});
      auditExclusions.delete(browserContextId);
    }
    throw error;
  }
}
const vault = new BrowserVault({ cdp, active: () => activeId, tab: id => targets.get(id) });
const downloads = new DownloadManager({
  directory: "/home/cage-browser",
  changed: () => broadcastState(),
  cancel: id => cdp("Browser.cancelDownload", { guid: id }),
  save: async (id, name) => {
    let output;
    try {
      output = (await runFile("/usr/local/libexec/save-download", [id, name], { maxBuffer: 16384, timeout: 30000, killSignal: "SIGKILL" })).stdout;
    } catch (error) {
      output = error.stdout || '{"ok":false,"error":"下载保存未完成，请检查共享目录后重试。"}';
    }
    return JSON.parse(output);
  },
});
const uploadDirectory = "/home/cage-browser/.uploads";
rmSync(uploadDirectory, { recursive: true, force: true });
rmSync("/home/cage-browser/.cage-uploads", { recursive: true, force: true });
const uploadSessions = new Map();
const uploads = new UploadManager({ directory: uploadDirectory, cdp, changed: () => broadcastState() });
function cdp(method, params = {}, sessionId, timeout = 4500) {
  return new Promise((resolve, reject) => {
    const id = ++sequence;
    const timer = setTimeout(() => {
      pending.delete(id);
      reject(new Error(`Browser command timed out: ${method}`));
    }, timeout);
    pending.set(id, { resolve, reject, timer });
    chrome.stdio[3].write(
      JSON.stringify({
        id,
        method,
        params,
        ...(sessionId ? { sessionId } : {}),
      }) + "\0",
    );
  });
}

function classifyTab(raw, previous) {
  const tab = profileBrowser.tab(privateBrowser.tab(loginBrowser.tab(rememberOpener(raw, previous), previous)), previous);
  if (tab.profileId || tab.login || tab.incognito || tab.routeScoped) return tab;
  if (ownership.adopt(tab.targetId, "agent:normal")) return tab;
  return null; // foreign-owned id: fail closed, never list/adopt it
}
function updateTargetInfo(t) {
  if (!t || typeof t.type !== "string" || !t.type || typeof t.targetId !== "string" || !t.targetId || typeof t.url !== "string") return;
  t = { ...t, title: typeof t.title === "string" ? t.title.slice(0, 512) : "", url: t.url.slice(0, 8192),
    openerId: typeof t.openerId === "string" ? t.openerId : undefined,
    browserContextId: typeof t.browserContextId === "string" ? t.browserContextId : undefined };
  if (t.type !== "page") { knownNonPageIds.delete(t.targetId); knownNonPageIds.set(t.targetId, Date.now()); while (knownNonPageIds.size > 2048) knownNonPageIds.delete(knownNonPageIds.keys().next().value); }
  else knownNonPageIds.delete(t.targetId);
  if (agentDestroyedIds.has(t.targetId)) { rememberAgentDestroyed(t.targetId); return; }
  if (t.url.startsWith("devtools://")) inspectors.add(t.targetId);
  else inspectors.delete(t.targetId);
  if (!isBrowserTab(t)) {
    // A duplicate id replayed with an excluded URL/context must not forget
    // (and notify-destroy) a profile/login/private victim tab.
    const owner = ownership.ownerOf(t.targetId);
    const existing = targets.get(t.targetId);
    if (targets.has(t.targetId) && (!owner || owner === "agent:normal") &&
        !existing?.profileId && !existing?.login && !existing?.incognito && !existing?.routeScoped) {
      forgetTarget(t.targetId);
    }
    return;
  }
  const fresh = !targets.has(t.targetId);
  const previous = targets.get(t.targetId);
  const classified = classifyTab(t, previous);
  if (!classified) { if (targets.has(t.targetId)) forgetTarget(t.targetId, { notify: false }); return; }
  targets.set(t.targetId, classified);
  if (isNativeNewTab(t.url)) void restoreHomepage(t.targetId).catch(error => console.error("Could not open homepage:", error.message));
  if (fresh && !openingGate.active) void session(t.targetId).catch(() => {});
  else if (fresh) openingGate.defer(t.targetId);
  if (t.targetId === activeId) rememberSelection();
  broadcastState();
  if (!activeId) activeId = t.targetId;
  if (ready && fresh && t.openerId)
    void activate(t.targetId, true).catch(() => {});
  else if (ready && fresh && !openingGate.active)
    void visibility.sync().catch(() => {});
}

function restoreHomepage(id) {
  if (homepageRedirects.has(id)) return homepageRedirects.get(id);
  const pending = internalCoalesce('homepage:' + id, async () => {
    if (!isNativeNewTab(targets.get(id)?.url)) return;
    await cdp("Page.navigate", { url: homeURL }, await session(id));
  }).finally(() => homepageRedirects.delete(id));
  homepageRedirects.set(id, pending);
  return pending;
}

async function auditCDP(method, params, ...args) {
  if (method !== "Target.createTarget" || params.browserContextId)
    return cdp(method, params, ...args);
  // Chromium initially announces a background tab as about:blank, before its
  // diagnostic URL or creation reply. Delay classification until its ID is known.
  let complete;
  const creating = new Promise(resolve => { complete = resolve; });
  auditCreations.add(creating);
  try {
    const result = await cdp(method, params, ...args);
    // Never exclude an id another owner already claimed/tracks: a duplicate
    // id from createTarget would otherwise make replay forget (dispose) the
    // victim profile/login tab. The unique settings URL exclusion still
    // covers the real settings page until audit claims it.
    if (result?.targetId && typeof result.targetId === "string" && !ownership.ownerOf(result.targetId) && !targets.has(result.targetId)) auditExclusions.add(result.targetId);
    return result;
  } finally {
    auditCreations.delete(creating);
    if (!auditCreations.size) {
      for (const t of deferredTargetInfo.values()) updateTargetInfo(t);
      deferredTargetInfo.clear();
    }
    complete();
  }
}
chrome.stdio[4].on("data", (chunk) => {
  buffer = Buffer.concat([buffer, chunk]);
  let end;
  while ((end = buffer.indexOf(0)) >= 0) {
    const raw = buffer.subarray(0, end);
    buffer = buffer.subarray(end + 1);
    let event;
    try {
      event = JSON.parse(raw);
    } catch {
      continue;
    }
    if (event.id) {
      const call = pending.get(event.id);
      if (!call) continue;
      pending.delete(event.id);
      clearTimeout(call.timer);
      event.error
        ? call.reject(new Error(event.error.message))
        : call.resolve(event.result);
      continue;
    }
    vault.event(event);
    const p = event.params || {};
    browserClipboard.event(event);
    if (event.sessionId === splitSession && event.method === "Runtime.bindingCalled" &&
        p.name === "paneFaviconChanged") refreshFavicon(p.payload);
    if (event.sessionId === splitSession && event.method === "Runtime.bindingCalled" &&
        p.name === "paneActivated" && splitView &&
        [splitView.left, splitView.right].includes(p.payload) && p.payload !== activeId) {
      activeId = p.payload;
      rememberSelection();
      broadcastState(true);
    }
    if (event.sessionId === splitSession && event.method === "Runtime.bindingCalled" &&
        p.name === "paneSeparated" && splitView && [splitView.left, splitView.right].includes(p.payload)) {
      splitView = null;
      broadcastState();
    }
    if (splitView && ["Page.frameResized", "Page.frameNavigated", "Page.navigatedWithinDocument"].includes(event.method))
      scheduleSplitMeasure();
    if (
      event.method === "Target.targetCreated" ||
      event.method === "Target.targetInfoChanged"
    ) {
      const t = p.targetInfo;
      if (auditCreations.size) {
        if (t && typeof t.targetId === "string" && t.targetId) {
          deferredTargetInfo.set(t.targetId, t);
          while (deferredTargetInfo.size > 2048) deferredTargetInfo.delete(deferredTargetInfo.keys().next().value);
        }
      } else updateTargetInfo(t);
    }
    if (event.method === "Target.targetDestroyed") {
      if (p.targetId === splitTarget) {
        ownership.releaseId(p.targetId, "agent:split");
        splitTarget = null; splitSession = null;
        if (!shuttingDown) void internalCoalesce('split-repair', async () => {
          await cdp("Extensions.loadUnpacked", { path: splitDirectory });
          await splitController();
        }).catch(() => {});
      }
      if (knownNonPageIds.has(p.targetId) && !targets.has(p.targetId)) { knownNonPageIds.delete(p.targetId); inspectors.delete(p.targetId); auditExclusions.delete(p.targetId); }
      else { forgetTarget(p.targetId); broadcastState(); }
    }
    if (event.method === "Browser.downloadWillBegin")
      downloads.begin(p.guid, p.suggestedFilename);
    if (event.method === "Browser.downloadProgress") downloads.progress(p);
    const uploadTab = uploadSessions.get(event.sessionId);
    if (uploadTab && event.method === "Page.frameNavigated" && !p.frame?.parentId) {
      documents.set(uploadTab, p.frame.loaderId);
      favicons.delete(uploadTab);
      faviconRequests.delete(uploadTab);
      broadcastState();
    }
    if (uploadTab && event.method === "Page.loadEventFired") refreshFavicon(uploadTab);
    if (uploadTab === activeId && (
      event.method === "Page.loadEventFired" ||
      event.method === "Page.navigatedWithinDocument" ||
      (event.method === "Page.frameNavigated" && !p.frame?.parentId)
    )) void refreshNavigation();
    if (uploadTab && event.method === "Page.fileChooserOpened")
      void uploads.opened(uploadTab, event.sessionId, p).catch(() => {});
    if (uploadTab && event.method === "Page.frameNavigated" && !p.frame?.parentId)
      uploads.cancelTab(uploadTab);
  }
});
// systemd restarts the controller after an unexpected error. Record its kind
// and source line only: error messages can carry page addresses.
const fatal = kind => error => {
  const frame = String(error?.stack || "").split("\n").find(line => line.trimStart().startsWith("at "))?.trim();
  console.error(`Browser controller ${kind}: ${error?.name || typeof error}${error?.code ? ` ${error.code}` : ""}${frame ? ` ${frame}` : ""}`);
  process.exit(1);
};
process.on("uncaughtException", fatal("uncaught exception"));
process.on("unhandledRejection", fatal("unhandled rejection"));
chrome.on("exit", (code, signal) => {
  // Record only how Chromium ended; never page addresses or contents.
  if (!shuttingDown) console.error(`Chromium exited unexpectedly: code=${code} signal=${signal}`);
  ready = false;
  for (const p of pending.values()) {
    clearTimeout(p.timer);
    p.reject(new Error("Browser stopped"));
  }
  pending.clear();
  if (shuttingDown) return; // SIGTERM handler/deadline decides the exit code
  process.exit(1);
});
for (const channel of chrome.stdio.slice(3))
  channel.on("error", (error) => {
    if (shuttingDown) return;
    console.error(`Chromium control pipe failed: ${error?.code || error?.name || "unknown"}`);
    process.exit(1);
  });
async function applyTabColorScheme(sessionId) {
  await cdp("Emulation.setEmulatedMedia", {
    features: [{ name: "prefers-color-scheme", value: browserTheme }],
  }, sessionId).catch(() => {});
}
async function session(id, timeout = 12000) {
  if (!targets.has(id)) throw new Error("Tab no longer exists");
  if (!sessions.has(id))
    sessions.set(
      id,
      cdp("Target.attachToTarget", { targetId: id, flatten: true }, undefined, timeout).then(async (r) => {
        if (!r?.sessionId) throw new Error("attachToTarget malformed");
        uploadSessions.set(r.sessionId, id);
        try {
        await cdp("Page.enable", {}, r.sessionId, timeout);
        await cdp("Page.setInterceptFileChooserDialog", { enabled: true }, r.sessionId, timeout);
        await browserClipboard.attach(r.sessionId, id).then(result => {
          if (result?.skipped.length) console.warn("Browser copy observer skipped a modified or replaced document; reload the page to enable copy buttons.");
        }).catch(() => console.warn("Browser copy observer unavailable for this page."));
        await vault.attach(id, r.sessionId).catch(() => {});
        await profileBrowser.applySession(id, r.sessionId).catch(() => {});
        if (browserTheme) await applyTabColorScheme(r.sessionId);
        return r.sessionId;
        } catch (error) {
          if (uploadSessions.get(r.sessionId) === id) uploadSessions.delete(r.sessionId);
          await cdp("Target.detachFromTarget", { sessionId: r.sessionId }).catch(() => {});
          throw error;
        }
      }).catch(error => { sessions.delete(id); throw error; }),
    );
  return sessions.get(id);
}
function scheduleSplitMeasure() {
  clearTimeout(resizeTimer);
  resizeTimer = setTimeout(async () => {
    const pair = splitView;
    if (!pair) return;
    try {
      const pages = await Promise.all([pair.left, pair.right].map(async id => {
        const sid = await session(id);
        const [metrics, history] = await Promise.all([
          cdp("Page.getLayoutMetrics", {}, sid), cdp("Page.getNavigationHistory", {}, sid),
        ]);
        return { width: metrics.cssLayoutViewport.clientWidth, back: history.currentIndex > 0,
          forward: history.currentIndex < history.entries.length - 1 };
      }));
      if (pair !== splitView) return;
      const fraction = pages[0].width / (pages[0].width + pages[1].width);
      if (fraction > 0 && fraction < 1) pair.fraction = fraction;
      pair.history = Object.fromEntries([pair.left, pair.right].map((id, index) =>
        [id, { back: pages[index].back, forward: pages[index].forward }]));
      broadcastState();
    } catch { /* A closing tab may already have lost its renderer. */ }
  }, 80);
}

async function splitController(repair = false) {
  if (repair) {
    const previous = splitTarget;
    splitTarget = null; splitSession = null;
    if (previous) await cdp("Target.closeTarget", { targetId: previous }).then(() => ownership.releaseId(previous, "agent:split"), () => {});
  }
  if (splitSession) return splitSession;
  if (splitOpening) return splitOpening;
  splitOpening = (async () => {
    const { extensions } = await cdp("Extensions.getExtensions").catch(() => ({ extensions: [] }));
    if (repair || extensions.some(item => item.id === extensionId && !item.enabled)) {
      const { targetId } = await cdp("Target.createTarget", { url: extensionRepairURL, hidden: true, background: true });
      ownership.claim(targetId, "agent:split-repair", { hidden: true });
      try {
        const { sessionId } = await cdp("Target.attachToTarget", { targetId, flatten: true });
        await cdp("Runtime.evaluate", { expression: `new Promise(resolve => document.readyState === 'complete' ? resolve() : addEventListener('load', resolve, {once:true}))`, awaitPromise: true }, sessionId);
        const result = await cdp("Runtime.evaluate", { expression: `chrome.management.setEnabled(${JSON.stringify(extensionId)}, true).then(() => true)`, awaitPromise: true, returnByValue: true, userGesture: true }, sessionId);
        if (result.exceptionDetails || result.result?.value !== true) throw new Error("浏览器组件未能恢复，请重启环境");
      } finally { await cdp("Target.closeTarget", { targetId }).then(() => ownership.releaseId(targetId, "agent:split-repair"), () => {}); }
    }
    return openSplitController();
  })().finally(() => { splitOpening = null; });
  return splitOpening;
}

async function openSplitController() {
  const { targetId } = await cdp("Target.createTarget", { url: splitURL, hidden: true, background: true });
  ownership.claim(targetId, "agent:split", { hidden: true });
  splitTarget = targetId;
  try {
    const { sessionId } = await cdp("Target.attachToTarget", { targetId, flatten: true });
    await cdp("Runtime.enable", {}, sessionId);
    await cdp("Runtime.addBinding", { name: "paneActivated" }, sessionId);
    await cdp("Runtime.addBinding", { name: "paneSeparated" }, sessionId);
    await cdp("Runtime.addBinding", { name: "paneFaviconChanged" }, sessionId);
    const loaded = await cdp("Runtime.evaluate", { awaitPromise: true, returnByValue: true,
      expression: `new Promise(resolve => {
        const ready = () => resolve(typeof setSplitPanes === "function");
        document.readyState !== "complete" ? addEventListener("DOMContentLoaded", ready, { once: true }) : ready();
      })` }, sessionId);
    if (!loaded.result.value) throw new Error("Split controller unavailable");
    splitSession = sessionId;
    for (const id of targets.keys()) refreshFavicon(id);
    return sessionId;
  } catch (error) {
    if (splitTarget === targetId) splitTarget = null;
    await cdp("Target.closeTarget", { targetId }).then(() => ownership.releaseId(targetId, "agent:split"), () => {});
    throw error;
  }
}

function refreshFavicon(id) {
  if (!targets.has(id) || !splitSession) return;
  const request = {};
  faviconRequests.set(id, request);
  void cdp("Runtime.evaluate", {
    expression: `readPaneFavicon(${JSON.stringify(id)})`, awaitPromise: true, returnByValue: true,
  }, splitSession).then(({ result }) => {
    if (faviconRequests.get(id) !== request) return;
    const icon = result.value;
    if (!icon || icon.url !== targets.get(id)?.url || typeof icon.favicon !== "string" ||
        icon.favicon.length > 8192 || (icon.favicon && !/^data:image\/png;base64,[A-Za-z0-9+/=]+$/.test(icon.favicon))) return;
    if ((favicons.get(id) || "") === icon.favicon) return;
    favicons.set(id, icon.favicon);
    broadcastState();
  }).catch(() => {}).finally(() => {
    if (faviconRequests.get(id) === request) faviconRequests.delete(id);
  });
}

async function setSplit({ left, right, id }) {
  if (left && (!targets.has(left) || !targets.has(right) || left === right ||
      ![left, right].includes(id))) throw new Error("Invalid split tabs");
  if (left && targets.get(left).browserContextId !== targets.get(right).browserContextId)
    throw new Error("不同浏览会话不能分屏");
  if (left && (targets.get(left).incognito || targets.get(right).incognito))
    throw new Error("无痕标签暂不支持双网页分屏");
  if (left && [left, right].some(id => isSettingsTab(targets.get(id))))
    throw new Error("设置页请在单个浏览器窗格内使用");
  const sid = await splitController();
  const result = await cdp("Runtime.evaluate", { awaitPromise: true, returnByValue: true,
    expression: `setSplitPanes(${JSON.stringify(left || "")}, ${JSON.stringify(right || "")})`,
  }, sid);
  splitView = null;
  if (result.exceptionDetails) {
    broadcastState();
    throw new Error("Cannot split these Chromium tabs");
  }
  if (left) {
    splitView = { left, right, fraction: 0.5 };
    scheduleSplitMeasure();
  }
  if (id && targets.has(id)) await activate(id);
  else broadcastState();
  return { split: splitView };
}

async function activate(id, focus = false) {
  if (!targets.has(id)) throw new Error("Tab no longer exists");
  // Restored background tabs may have no live renderer until activated.
  // Page.enable must not block the command that wakes that renderer.
  try {
    await visibility.activate(id);
  } catch (error) {
    if (!focus) throw error;
    // A newly focused tab (such as a login page opened while the browser view
    // is hidden) must still open and navigate even if Openbox lags on window
    // state sync; the subsequent /visibility call re-syncs fullscreen state.
    console.error("Browser visibility sync deferred during focus:", formatCDPDiagnostic(error));
    await cdp("Target.activateTarget", { targetId: id }).catch(() => {});
  }
  await session(id);
  activeId = id;
  void refreshNavigation();
  rememberSelection();
  broadcastState(focus);
}
function checkedURL(value) {
  if (value === "about:blank") return value;
  if (/^https?:\/\//i.test(value)) {
    const url = new URL(value);
    if (url.username || url.password) throw new Error("Only HTTP(S) URLs without credentials are accepted");
    return url.href;
  }
  if (value === "chrome://extensions/" || value === "chrome://settings/content" || value === "chrome://settings/clearBrowserData") return value;
  if (/^chrome:\/\/extensions\/\?id=[a-p]{32}$/.test(value)) return value;
  if (value === settingsURL || value.startsWith(settingsURL + "#")) return value;
  throw new Error("Only HTTP(S) URLs and supported browser pages are accepted");
}
async function newTab(url = homeURL, incognito = false) {
  const address = checkedURL(url);
  openingGate.begin();
  try {
    if (incognito) {
      const result = await privateBrowser.open("about:blank", async tab => {
        targets.set(tab.targetId, tab);
        await activate(tab.targetId, true);
      });
      await cdp("Page.navigate", { url: address }, await session(result.id), 12000);
      return result;
    }
    const { targetId } = await cdp("Target.createTarget", {
      url: "about:blank",
      background: false,
    }, undefined, 12000);
    if (!targetId || typeof targetId !== "string") throw new Error("duplicate target");
    ownership.claim(targetId, "agent:normal");
    // The response and discovery event may arrive in either order.
    if (!targets.has(targetId))
      targets.set(targetId, { targetId, type: "page", url: "about:blank", title: "" });
    await activate(targetId, true);
    await cdp("Page.navigate", { url: address }, await session(targetId), 12000);
    return { id: targetId };
  } finally {
    endOpening();
  }
}
async function browserSettings(section = "general") {
  if (!["general", "appearance", "privacy", "extensions", "about"].includes(section)) throw new Error("设置分类无效");
  const url = settingsURL + "#" + section;
  const existing = [...targets.values()].find(isSettingsTab);
  if (existing) {
    await cdp("Page.navigate", { url }, await session(existing.targetId));
    existing.url = url;
    await activate(existing.targetId, true);
    return { id: existing.targetId, kind: "browser-settings", title: "设置", url: publicURL(existing) };
  }
  const result = await newTab(url);
  const created = targets.get(result.id);
  if (created) created.url = url;
  return { ...result, kind: "browser-settings", title: "设置", url: "cage://settings#" + section };
}
async function editor(workspace = config.workspace, reload = false) {
  if (typeof workspace !== "string" || !workspace.startsWith("/")) throw new Error("Invalid workspace");
  if (!existsSync("/usr/bin/code-server")) throw new Error("Editor is not installed");
  const editorURL = `http://127.0.0.1:18080/?folder=${encodeURIComponent(workspace)}`;
  const existing = [...targets.values()].find((t) =>
    t.url === editorURL,
  );
  if (existing && !reload) {
    await activate(existing.targetId);
    return { id: existing.targetId };
  }
  const response = await fetch("http://127.0.0.1:18080/login", {
    method: "POST",
    redirect: "manual",
    headers: { "Content-Type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({ password: config.editorPassword }),
    // The first request also wakes an idle editor and waits for its health check.
    signal: AbortSignal.timeout(20000),
  });
  const cookies = response.headers.getSetCookie().map((raw) => {
    const first = raw.split(";")[0],
      index = first.indexOf("=");
    return {
      name: first.slice(0, index),
      value: first.slice(index + 1),
      domain: "127.0.0.1",
      path: "/",
      httpOnly: true,
      sameSite: "Lax",
    };
  });
  if (!cookies.length) throw new Error("Editor authentication is unavailable");
  await cdp("Storage.setCookies", { cookies });
  if (existing) {
    await activate(existing.targetId);
    await cdp("Page.reload", {}, await session(existing.targetId));
    return { id: existing.targetId };
  }
  return newTab(editorURL);
}
async function restartEditor(workspace) {
  await runFile("/usr/bin/sudo", ["/usr/bin/systemctl", "restart", "code-editor.service"], { timeout: 18000, maxBuffer: 4096 });
  const deadline = Date.now() + 5000;
  while (Date.now() < deadline) {
    try {
      const response = await fetch("http://127.0.0.1:18080/healthz", { signal: AbortSignal.timeout(1000) });
      if (response.ok) return editor(workspace || config.workspace, true);
    } catch {}
    await new Promise(resolve => setTimeout(resolve, 200));
  }
  throw new Error("编辑器尚未恢复，请稍后重试。");
}
async function tabState() {
  await Promise.allSettled([...auditCreations]);
  const trackedBefore = new Set(targets.keys());
  const inspectorsBefore = new Set(inspectors);
  const result = await cdp("Target.getTargets");
  // Malformed snapshot must never prune live tabs (fail closed).
  if (!Array.isArray(result?.targetInfos) || result.targetInfos.some(t =>
    !t || typeof t.targetId !== "string" || !t.targetId || typeof t.url !== "string" ||
    typeof t.type !== "string" || !t.type)) {
    throw new Error("Target.getTargets response malformed");
  }
  const live = new Set();
  for (const tab of result.targetInfos) {
    if (tab.url.startsWith("devtools://")) inspectors.add(tab.targetId);
    if (!isBrowserTab(tab) || agentDestroyedIds.has(tab.targetId)) continue;
    live.add(tab.targetId);
    const previous = targets.get(tab.targetId);
    // Normalize like updateTargetInfo: an untruncated data: URL/title here
    // could single-handedly blow the 1 MiB snapshot budget.
    const normalized = { ...tab, title: typeof tab.title === "string" ? tab.title.slice(0, 512) : "", url: tab.url.slice(0, 8192),
      openerId: typeof tab.openerId === "string" ? tab.openerId : undefined,
      browserContextId: typeof tab.browserContextId === "string" ? tab.browserContextId : undefined };
    const classified = classifyTab(normalized, previous);
    if (classified) targets.set(tab.targetId, classified);
  }
  // Reconcile ghosts whose destroy notice was lost: only ids tracked
  // before the query, so tabs created during it are kept.
  for (const id of trackedBefore) if (!live.has(id)) forgetTarget(id);
  for (const id of inspectorsBefore) {
    if (!result.targetInfos.some(t => t.targetId === id)) inspectors.delete(id);
  }
  await refreshNavigation();
  return publicState();
}
async function refreshNavigation() {
  const id = activeId, sequence = ++navigationSequence;
  if (!targets.has(id)) return;
  try {
    const history = await cdp("Page.getNavigationHistory", {}, await session(id));
    // A slow response for an earlier navigation must not replace newer state.
    if (id !== activeId || sequence !== navigationSequence || !targets.has(id)) return;
    navigation = {
      id,
      back: history.currentIndex > 0,
      forward: history.currentIndex < history.entries.length - 1,
    };
    broadcastState();
  } catch {
    // Keep the last confirmed state while the browser is temporarily unavailable.
  }
}
function displayTitle(tab) {
  if (isSettingsTab(tab)) return "设置";
  if (tab.login) return "账号授权";
  if (tab.url === "about:blank") return "新标签页";
  const title = tab.title;
  if (
    !title ||
    title === tab.url ||
    title === tab.url.replace(/^https?:\/\//, "")
  ) {
    try {
      return new URL(tab.url).hostname;
    } catch {
      return "新标签页";
    }
  }
  return title.slice(0, 160);
}
function publicState() {
  return {
    active: activeId,
    split: splitView,
    back: navigation.id === activeId && targets.has(activeId) && navigation.back,
    forward: navigation.id === activeId && targets.has(activeId) && navigation.forward,
    downloads: downloads.snapshot(),
    uploads: uploads.snapshot(),
    profiles: profileBrowser.list(targets, activeId),
    login_cookie_save_errors: loginBrowser.listCookieSaveErrors(),
    tabs: [...targets.values()].map((t) => ({
      id: t.targetId,
      incognito: Boolean(t.incognito),
      login: Boolean(t.login),
      profile_id: t.profileId || undefined,
      profile_name: t.profileName || undefined,
      profile_number: t.profileNumber || undefined,
      route_scoped: Boolean(t.routeScoped) || undefined,
      resumeAuthorization: t.resumeAuthorization || undefined,
      title: displayTitle(t),
      url: publicURL(t),
      document: documents.get(t.targetId) || "",
      favicon: favicons.get(t.targetId) || "",
      kind: isSettingsTab(t) ? "browser-settings" : t.url.startsWith("http://127.0.0.1:18080/") ? "editor" : "web",
      workspace: t.url.startsWith("http://127.0.0.1:18080/") ? new URL(t.url).searchParams.get("folder") || config.workspace : undefined,
    })),
  };
}
function writeEvent(stream, payload) {
  // Snapshot semantics: a consumer that cannot keep up must not buffer
  // unboundedly in this process. Drop the slow stream; the host
  // reconnects and receives a fresh snapshot.
  if ((stream.writableLength || 0) + Buffer.byteLength(payload) > 1024 * 1024) { events.delete(stream); stream.destroy?.(); return false; }
  stream.write(payload); return true;
}
// Snapshot must always be deliverable: if the full state exceeds the
// stream budget, degrade in tiers (favicons, long URLs, download/upload
// lists) instead of destroying every stream and looping reconnects
// against an equally oversized fresh snapshot.
function statePayload(extra = {}) {
  const state = { ...publicState(), ...extra };
  let payload = "data: " + JSON.stringify(state) + "\n\n";
  if (Buffer.byteLength(payload) <= 900 * 1024) return payload;
  state.truncated = true;
  for (const tab of state.tabs) { tab.favicon = ""; if (tab.url.length > 512) tab.url = tab.url.slice(0, 512); }
  payload = "data: " + JSON.stringify(state) + "\n\n";
  if (Buffer.byteLength(payload) <= 900 * 1024) return payload;
  state.downloads = [];
  state.uploads = [];
  for (const profile of state.profiles || []) { if (profile.active_url?.length > 512) profile.active_url = profile.active_url.slice(0, 512); }
  payload = "data: " + JSON.stringify(state) + "\n\n";
  if (Buffer.byteLength(payload) <= 900 * 1024) return payload;
  // Final tier must always be deliverable: cap every unbounded field,
  // keep the active tab, and re-check bytes until under budget.
  for (const tab of state.tabs) { if (tab.workspace?.length > 256) tab.workspace = tab.workspace.slice(0, 256); if (tab.title?.length > 160) tab.title = tab.title.slice(0, 160); }
  for (const profile of state.profiles || []) {
    if (Array.isArray(profile.tab_ids)) profile.tab_ids = profile.tab_ids.slice(0, 64);
    for (const k of ["profile_name", "name", "cookie_save_error", "session_override_error", "navigation_error"]) if (profile[k]?.length > 256) profile[k] = profile[k].slice(0, 256);
  }
  const activeTab = state.tabs.find(t => t.id === state.active);
  state.tabs = state.tabs.slice(0, 128);
  if (activeTab && !state.tabs.includes(activeTab)) state.tabs[state.tabs.length - 1] = activeTab;
  state.profiles = (state.profiles || []).slice(0, 128);
  payload = "data: " + JSON.stringify(state) + "\n\n";
  while (Buffer.byteLength(payload) > 900 * 1024 && (state.tabs.length > 1 || state.profiles.length > 1)) {
    if (state.tabs.length > 1) state.tabs = state.tabs.filter(t => t.id === state.active).concat(state.tabs.filter(t => t.id !== state.active).slice(0, Math.floor(state.tabs.length / 2)));
    if (state.profiles.length > 1) state.profiles = state.profiles.slice(0, Math.floor(state.profiles.length / 2));
    payload = "data: " + JSON.stringify(state) + "\n\n";
  }
  if (Buffer.byteLength(payload) > 900 * 1024) { state.tabs = state.tabs.filter(t => t.id === state.active); state.profiles = []; payload = "data: " + JSON.stringify(state) + "\n\n"; }
  return payload;
}
function broadcastState(focus = false, desktopFocus = false) {
  if (!events.size) return;
  const payload = statePayload({ focus, desktopFocus });
  for (const stream of events) writeEvent(stream, payload);
}
setInterval(() => {
  for (const stream of events) writeEvent(stream, ": heartbeat\n\n");
}, 10000).unref();
let displaySize = "";
async function resizeDisplay(width, height, density) {
  // A viewer that names no density sized its display for the configured one.
  const scale = density === undefined || !displaySettings.available ? displayScale : displayDensity(density);
  if (
    scale === null ||
    !Number.isInteger(width) ||
    !Number.isInteger(height) ||
    width < 160 * scale ||
    height < 240 * scale ||
    width > 8192 ||
    height > 8192
  )
    throw new Error("Invalid display size");
  const result = { ok: true, ...(displaySettings.available ? { scale: displaySettings.set(scale) } : {}) };
  const name = `mode-${width}x${height}`;
  if (displaySize === name) {
    // A viewer attaching at an unchanged size still restores the full rate.
    // A display that restarted no longer has this mode and is set up again,
    // instead of keeping its default size behind a successful reply.
    try {
      await runFile("/usr/bin/xrandr", ["--output", "VNC-0", "--mode", name], { timeout: 10000 });
      return result;
    } catch {
      displaySize = "";
    }
  }
  const { stdout } = await runFile("/usr/bin/xrandr", ["--query"], { timeout: 10000 });
  if (!stdout.includes(name)) {
    const rate = (((width + 32) * (height + 8) * 60) / 1000000).toFixed(3);
    await runFile("/usr/bin/xrandr", [
      "--newmode",
      name,
      rate,
      String(width),
      String(width + 8),
      String(width + 16),
      String(width + 32),
      String(height),
      String(height + 1),
      String(height + 2),
      String(height + 8),
      "+HSync",
      "-VSync",
    ], { timeout: 10000 });
    await runFile("/usr/bin/xrandr", ["--addmode", "VNC-0", name], { timeout: 10000 });
  }
  await runFile("/usr/bin/xrandr", ["--output", "VNC-0", "--mode", name], { timeout: 10000 });
  displaySize = name;
  // Bounded cleanup: unbounded old modes x 2 calls x 10s inside the
  // mutate queue would stall every browser operation.
  let cleaned = 0;
  for (const old of stdout.matchAll(/^\s+((?:mode|cage)-\d+x\d+)/gm))
    if (old[1] !== name && cleaned++ < 8) {
      await runFile("/usr/bin/xrandr", ["--delmode", "VNC-0", old[1]], { timeout: 3000, killSignal: "SIGKILL" }).catch(
        () => {},
      );
      await runFile("/usr/bin/xrandr", ["--rmmode", old[1]], { timeout: 3000, killSignal: "SIGKILL" }).catch(() => {});
    }
  return result;
}
const mutationLanes = new Map(); // lane -> {tail, pending}
let mutationsPending = 0;
let profileFocusSeq = 0;
const internalChains = new Map();
// Internal repair work (private prune, homepage restore, split repair)
// must never be dropped by the user-traffic cap: coalesce per key on a
// dedicated chain, latest call wins while one is queued/running.
function internalCoalesce(key, fn) {
  const existing = internalChains.get(key);
  if (existing) { existing.fn = fn; existing.dirty = true; return existing.promise; }
  const entry = { fn, promise: null, dirty: false };
  entry.promise = (async () => {
    try {
      let result;
      for (;;) {
        entry.dirty = false;
        try { result = await entry.fn(); }
        catch (error) { if (!entry.dirty) throw error; continue; }
        if (!entry.dirty) return result;
      }
    } finally { if (internalChains.get(key) === entry) internalChains.delete(key); }
  })();
  internalChains.set(key, entry);
  return entry.promise;
}
function mutate(fn, maxWaitMs = 0, { dead, lane = "global", exemptCap = false } = {}) {
  const laneState = mutationLanes.get(lane) || { tail: Promise.resolve(), pending: 0 };
  // Cleanup ops (profile-close/login-finish) are exempt from the cap,
  // same reason they are exempt from stale expiry: dropping them
  // leaves live windows/contexts behind, and internal one-shot
  // callers (compensating close, login finish) never retry. They
  // still count toward pending so other ops see the load, and host
  // lane + idempotence bound their number (wave31).
  if (!exemptCap && (mutationsPending >= 64 || laneState.pending >= 16)) {
    const error = new Error("浏览器操作进行中，请稍后重试");
    error.code = "browser_busy";
    return Promise.reject(error);
  }
  mutationsPending++; laneState.pending++;
  mutationLanes.set(lane, laneState);
  const enqueuedAt = Date.now();
  const run = async () => {
    try {
      if (dead?.()) { const e = new Error("浏览器操作已过期，请重试"); e.code = "browser_stale"; throw e; }
      if (maxWaitMs && Date.now() - enqueuedAt > maxWaitMs) {
        const error = new Error("浏览器操作已过期，请重试");
        error.code = "browser_stale";
        throw error;
      }
      return await fn();
    } finally { mutationsPending--; laneState.pending--; if (!laneState.pending && mutationLanes.get(lane) === laneState) mutationLanes.delete(lane); }
  };
  const result = laneState.tail.then(run, run);
  laneState.tail = result.catch(() => {});
  return result;
}

function pasteImage(png) {
  if (typeof png !== "string" || png.length > 27962028) throw new Error("Image too large");
  const data = Buffer.from(png, "base64");
  if (!data.subarray(0, 8).equals(Buffer.from([137,80,78,71,13,10,26,10]))) throw new Error("Invalid PNG");
  return new Promise((resolve, reject) => {
    const child = spawn("/usr/local/libexec/image-input", ["paste"], {
      stdio: ["pipe", "ignore", "ignore"], timeout: 15000,
    });
    child.on("error", reject);
    child.stdin.on("error", reject);
    child.on("close", (code) => code === 0 ? resolve() : reject(new Error("Image paste failed")));
    child.stdin.end(data);
  });
}

let phoneBrowser;
const server = http.createServer(async (req, res) => {
  res.setHeader("Cache-Control", "no-store");
  res.setHeader("Content-Type", "application/json");
  const auth = Buffer.from(req.headers.authorization || ""),
    expected = Buffer.from("Bearer " + config.token);
  if (auth.length !== expected.length || !timingSafeEqual(auth, expected)) {
    res.writeHead(401);
    res.end("{}");
    return;
  }
  if (req.headers.origin) {
    res.writeHead(403);
    res.end("{}");
    return;
  }
  const reqStartedAt = Date.now();
  try {
    if (!ready) throw new Error("Browser is starting");
    const route = new URL(req.url, "http://localhost");
    if (req.method === "POST" && route.pathname === "/extensions-upload") {
      if (Number(req.headers["content-length"]) > extensionUploadLimit) throw new Error("扩展 ZIP 不能超过 32 MB");
      res.end(JSON.stringify(await browserExtensions.upload(req)));
      return;
    }
    if (req.method === "POST" && route.pathname === "/upload-file") {
      if (Number(req.headers["content-length"]) > uploadLimit) throw new Error("每个文件不能超过 2 GB");
      res.end(JSON.stringify(await uploads.receive(route.searchParams.get("id"), route.searchParams.get("name"), req)));
      return;
    }
    if (req.method === "GET" && route.pathname === "/download-file") {
      const source = downloads.sourceFile(route.searchParams.get("id"));
      const file = await open(source, constants.O_RDONLY | constants.O_NOFOLLOW);
      const stat = await file.stat();
      if (!stat.isFile()) { await file.close(); throw new Error("下载文件不可用"); }
      res.setHeader("Content-Type", "application/octet-stream");
      res.setHeader("Content-Length", stat.size);
      const stream = file.createReadStream();
      res.on("close", () => stream.destroy());
      stream.on("error", () => res.destroy());
      stream.pipe(res);
      return;
    }
    if (req.method === "GET" && req.url === "/health") {
      res.end('{"ready":true}');
      return;
    }
    if (req.method === "GET" && req.url === "/events") {
      if (events.size >= 16) { res.writeHead(503); res.end("{}"); return; }
      res.setHeader("Content-Type", "text/event-stream");
      res.setHeader("Connection", "keep-alive");
      res.flushHeaders();
      events.add(res);
      writeEvent(res, statePayload());
      res.on("close", () => events.delete(res));
      return;
    }
    if (req.method === "GET" && req.url === "/tabs") {
      res.end(JSON.stringify(await tabState()));
      return;
    }
    if (req.method !== "POST") {
      res.writeHead(404);
      res.end("{}");
      return;
    }
    let text = "";
    for await (const chunk of req) {
      text += chunk;
      if (text.length > (req.url === "/paste-image" ? 28 * 1024 * 1024 : req.url === "/paste-text" ? 12 * 1024 * 1024 + 4096 : req.url === "/cookies" ? 1 << 20 : 65536)) throw new Error("Request too large");
    }
    const input = JSON.parse(text || "{}");
    // Ahead of the queue below: a scroll does not wait for a tab operation.
    if (req.url === "/wheel") { res.end(JSON.stringify(await browserWheel.deliver(input))); return; }
    if (["/phone-desktop/open", "/phone-desktop/frame", "/phone-desktop/action", "/phone-desktop/close"].includes(req.url)) {
      const { phoneDesktop } = await import("./browser-phone-desktop.mjs");
      try { res.end(JSON.stringify(await phoneDesktop(req.url.split("/").pop(), input))); }
      catch (error) { res.writeHead(error.status || 503); res.end("{}"); }
      return;
    }
    if (["/phone-browser/open", "/phone-browser/action", "/phone-browser/frame", "/phone-browser/close", "/phone-browser/history"].includes(req.url)) {
      // Load only for a phone operation, keeping desktop startup independent.
      const { PhoneBrowser } = await import("./browser-phone.mjs");
      phoneBrowser ??= new PhoneBrowser({ binary: browserBinary });
      try {
        const op = req.url.slice("/phone-browser/".length);
        res.end(JSON.stringify(op === "history" ? await phoneBrowser.history(input) : await phoneBrowser.run(op, input)));
      } catch (error) {
        res.writeHead([403, 409, 410, 503].includes(error.status) ? error.status : 400);
        res.end(JSON.stringify({ error: error.message, ...(error.code ? { code: String(error.code).slice(0, 64) } : {}) }));
      }
      return;
    }
    if (req.url === "/desktop-focus") {
      broadcastState(false, true);
      res.end('{"ok":true}');
      return;
    }
    if (req.url === "/desktop-update") {
      if (events.size === 0) {
        res.writeHead(409);
        res.end('{"error":"no workbench connected"}');
        return;
      }
      const payload = "event: desktop-update\ndata: {}\n\n";
      let delivered = 0;
      for (const stream of events) if (writeEvent(stream, payload)) delivered++;
      if (!delivered) { res.writeHead(409); res.end('{"error":"no workbench connected"}'); return; }
      res.end('{"ok":true}');
      return;
    }
    if (req.url === "/upload-start" || req.url === "/upload-finish") {
      const result = await mutate(async () => {
        const tabId = req.url === "/upload-start" ? input.id : uploads.request(input.id).tabId;
        if (!targets.has(tabId) || activeId !== tabId) throw new Error("文件接收网页已切换，请返回原网页重试");
        return req.url === "/upload-start"
          ? uploads.start(tabId, await session(tabId), input)
          : uploads.finish(input.id);
      });
      res.end(JSON.stringify(result)); return;
    }
    if (req.url === "/upload-cancel") { uploads.cancel(input.id); res.end('{"ok":true}'); return; }
    if (req.url === "/download-retry") {
      res.end(JSON.stringify(downloads.retry(input.id)));
      return;
    }
    if (req.url === "/download-discard") {
      res.end(JSON.stringify(downloads.discard(input.id)));
      return;
    }
    if (req.url === "/audit") {
      if (typeof input.timezone !== "string" || input.timezone.length > 128) {
        const invalid = classifyAuditFailure(new Error("诊断时区无效"));
        res.writeHead(invalid.status);
        res.end(JSON.stringify({ error: invalid.error, stage: invalid.stage, code: invalid.code }));
        return;
      }
      // Settings-only monitoring reads the profile. It does not need to run
      // while a user tab is still being created; that race is what times the
      // sample out and looks like a timezone failure.
      if (input.network !== true) {
        const stillOpening = await waitUntilTabOpenSettles(
          () => openingGate.active,
          (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
        );
        if (stillOpening) {
          const busy = classifyAuditFailure(Object.assign(new Error("tab open"), { code: "browser_busy" }));
          res.writeHead(busy.status);
          res.end(JSON.stringify({ error: busy.error, stage: busy.stage, code: busy.code }));
          return;
        }
      }
      try {
        res.end(JSON.stringify(await auditBrowser(auditCDP, auditExclusions, input.network === true, input.timezone, input.device === true, ownership)));
      } catch (error) {
        const failure = classifyAuditFailure(error);
        res.writeHead(failure.status);
        res.end(JSON.stringify({ error: failure.error, stage: failure.stage, code: failure.code }));
      }
      return;
    }
    // Read-only snapshot must not queue behind slow mutations (extension
    // upload, editor restart): the host probe times out at 3s.
    if (req.url === "/profile-list") {
      res.end(JSON.stringify({ profiles: profileBrowser.list(targets, activeId), login_cookie_save_errors: loginBrowser.listCookieSaveErrors() }));
      return;
    }
    if (req.url === "/info") {
      const { product, protocolVersion } = await cdp("Browser.getVersion");
      res.end(JSON.stringify({ product, protocolVersion }));
      return;
    }
    const lightOps = ["/activate", "/navigate", "/reload", "/back", "/forward", "/insert-text", "/copy-context", "/ime"];
    const profileLane = ["/profile-open", "/profile-close", "/profile-rotate", "/profile-delete"].includes(req.url) && /^[a-f0-9]{24}$/.test(input.id || "") ? "profile:" + input.id : "global";
    const focusSeq = req.url === "/profile-open" && /^[a-f0-9]{24}$/.test(input.id || "") ? ++profileFocusSeq : 0;
    const result = await mutate(async () => {
      if (req.url === "/vault") {
        try { return await vault.request(input); }
        catch (error) { return { vaultError: error.message }; }
      }
      const accountHome = input.account && (input.url === "https://claude.ai" || input.url === "https://claude.ai/");
      if (req.url === "/login-open" || (req.url === "/new" && (input.route || accountHome || isClaudeSignIn(input.url)))) {
        if (shuttingDown) throw new Error("浏览器正在退出");
        const external = req.url === "/new" && !isClaudeSignIn(input.url);
        const privateLogin = !external && !existsSync("/etc/workbench/login-browser-mode");
        openingGate.begin();
        try {
          return await loginBrowser.open(input.login || randomUUID(), input.url, async tab => {
            targets.set(tab.targetId, loginBrowser.tab(tab));
            await activate(tab.targetId, true);
            return session(tab.targetId);
          }, { private: privateLogin, route: input.route, account: input.account, external });
        } finally {
          endOpening();
        }
      }
      if (req.url === "/login-finish") {
        await loginBrowser.finish(input.login);
        return { ok: true };
      }
      if (req.url === "/profile-open") {
        if (Date.now() - reqStartedAt > 24000) { const e = new Error("浏览器操作已过期，请重试"); e.code = "browser_stale"; throw e; }
        openingGate.begin();
        try {
          const opened = await profileBrowser.open(input, async (tab) => {
            if (!tab.reuse) {
              targets.set(tab.targetId, profileBrowser.tab(tab));
            }
            if ((tab.focus || tab.reuse) && focusSeq === profileFocusSeq) {
              await activate(tab.targetId, true);
            }
            return session(tab.targetId);
          }, { stale: () => res.destroyed || Date.now() - reqStartedAt > 24000 });
          broadcastState(true);
          return opened;
        } finally {
          endOpening();
        }
      }
      if (req.url === "/profile-close") {
        // No stale expiry for close: it is idempotent, lane FIFO already
        // orders it after the slow open it may be compensating for, and
        // rejecting it left a live window whose egress was torn down.
        await profileBrowser.close(input.id);
        broadcastState();
        return { ok: true };
      }
      if (req.url === "/profile-rotate") {
        if (Date.now() - reqStartedAt > 10000) { const e = new Error("浏览器操作已过期，请重试"); e.code = "browser_stale"; throw e; }
        await profileBrowser.rotate(input.id, { stale: () => res.destroyed || Date.now() - reqStartedAt > 10000 });
        broadcastState();
        return { ok: true };
      }
      if (req.url === "/profile-delete") {
        if (Date.now() - reqStartedAt > 10000) { const e = new Error("浏览器操作已过期，请重试"); e.code = "browser_stale"; throw e; }
        await profileBrowser.remove(input.id, { stale: () => res.destroyed || Date.now() - reqStartedAt > 10000 });
        broadcastState();
        return { ok: true };
      }
      if (req.url === "/homepage") {
        const url = checkedURL(input.url);
        if (url === "about:blank") throw new Error("Homepage must be an HTTP(S) URL");
        saveHomepage(homepageFile, url);
        homeURL = url;
        for (const tab of targets.values()) {
          if (tab.url === "about:blank" || isNativeNewTab(tab.url)) {
            const sid = await session(tab.targetId);
            await cdp("Page.navigate", { url: homeURL }, sid);
          }
        }
        return { ok: true };
      }
      if (req.url === "/split") return setSplit(input);
      if (req.url === "/settings") return browserSettings(input.mode || "general");
      if (req.url === "/info") {
        const { product, protocolVersion } = await cdp("Browser.getVersion");
        return { product, protocolVersion };
      }
      if (req.url === "/history") return browserHistory.request(input);
      if (req.url === "/extensions") {
        const result = await browserExtensions.request(input);
        if (input.mode === "options" && result.url) {
          if (!result.url.startsWith(`chrome-extension://${input.id}/`)) throw new Error("扩展设置地址无效");
          const { targetId } = await cdp("Target.createTarget", { url: result.url });
          if (!targetId || typeof targetId !== "string") throw new Error("扩展设置地址无效");
          // Claim like every other creator: a duplicate id must not expose
          // a hidden/profile/login tab as a normal closable tab.
          if (targets.has(targetId)) {
            const existing = targets.get(targetId);
            if (ownership.ownerOf(targetId) !== "agent:normal" || existing.profileId || existing.login || existing.incognito || existing.routeScoped || existing.url !== result.url) {
              throw new Error("扩展设置地址无效");
            }
          } else { ownership.claim(targetId, "agent:normal"); targets.set(targetId, { targetId, type: "page", url: result.url }); }
          await activate(targetId, true);
          return { id: targetId, url: result.url, kind: "web", title: "扩展选项" };
        }
        return result;
      }
      if (req.url === "/internal-page") {
        const destinations = { extensions: "chrome://extensions/", permissions: "chrome://settings/content", clear: "chrome://settings/clearBrowserData" };
        let url = destinations[input.mode];
        if (input.mode === "extensions" && input.id) {
          if (!/^[a-p]{32}$/.test(input.id)) throw new Error("扩展标识无效");
          url += "?id=" + input.id;
        }
        if (!url) throw new Error("内部页面无效");
        return { ...await newTab(url), url, kind: "web", title: "浏览器设置" };
      }
      if (req.url === "/visibility") {
        await visibility.set(input.visible);
        return { ok: true };
      }
      if (req.url === "/theme") {
        const next = input.variant === "light" || input.variant === "dark" ? input.variant : "";
        if (input.variant !== undefined && input.variant !== "" && next === "")
          throw new Error("Invalid browser theme");
        browserTheme = next;
        if (browserTheme) {
          writeFileSync(themeFile, JSON.stringify({ variant: browserTheme }), { mode: 0o600 });
        } else {
          rmSync(themeFile, { force: true });
        }
        displaySettings.setTheme(browserTheme);
        await Promise.allSettled([...sessions.values()].map(async pendingSession => applyTabColorScheme(await pendingSession)));
        return { ok: true, variant: browserTheme };
      }
      if (req.url === "/resize")
        return resizeDisplay(input.width, input.height, input.scale);
      if (req.url === "/new") return newTab(input.url || undefined, input.incognito === true);
      if (req.url === "/editor") return editor(input.workspace || config.workspace);
      if (req.url === "/editor-restart") return restartEditor(input.workspace);
      if (req.url === "/ime") {
        if (!["browser", "desktop"].includes(input.target)) throw new Error("Input target is invalid");
        if (input.target === "browser" && input.mode !== "cancel" &&
            (input.id !== activeId || !targets.has(input.id))) throw new Error("Input target changed");
        return nativeInput(input);
      }
      const id = input.id || activeId;
      if (!targets.has(id)) throw new Error("Tab no longer exists");
      switch (req.url) {
        case "/cookies": {
          const tab = targets.get(id);
          const run = async () => {
            const current = targets.get(id);
            if (!current || current.profileId !== tab.profileId) throw new Error("Tab no longer exists");
            const mutating = ["delete", "delete-selected", "clear", "set"].includes(input.mode);
            try {
              const result = await browserCookies(cdp, session, { ...current, url: publicURL(current) }, input);
              // Explicit mutation must persist before success is reported:
              // crash before tab close otherwise resurrects deleted
              // cookies from the stale jar on reopen (wave35).
              if (mutating && tab.profileId) await profileBrowser.persistCookiesLocked(tab.profileId);
              return result;
            } catch (error) {
              // Partial mutation: persist what landed, keep original error.
              if (mutating && tab.profileId) await profileBrowser.persistCookiesLocked(tab.profileId).catch(() => {});
              throw error;
            }
          };
          // Profile cookie writes must serialize with close/shutdown
          // snapshots on the per-profile queue, else a delete landing
          // inside the snapshot window is written back into the jar
          // and resurrects on reopen.
          return tab.profileId ? profileBrowser.enqueue(tab.profileId, run) : run();
        }
        case "/copy-context": {
          if (!/^[a-f0-9]{32}$/.test(input.context || "") || id !== activeId)
            throw new Error("Copy target changed");
          const ids = splitView ? [splitView.left, splitView.right] : [id];
          for (const tab of ids) {
            await session(tab);
            await browserClipboard.setContext(tab, input.context);
          }
          break;
        }
        case "/paste-image":
          if (input.id !== activeId) throw new Error("Image target changed");
          await pasteImage(input.png);
          break;
        case "/paste-text": {
          if (input.id !== activeId || typeof input.text !== "string" || Buffer.byteLength(input.text) > 2 * 1024 * 1024)
            throw new Error("Input target or text is invalid");
          const field = await nativeInput({ target: "browser", mode: "status" });
          if (!field.available || field.context !== input.context || input.id !== activeId) throw new Error("Input target changed");
          await cdp("Input.insertText", { text: input.text }, await session(id));
          break;
        }
        case "/insert-text":
          if (input.id !== activeId || typeof input.text !== "string" ||
              !input.text || Buffer.byteLength(input.text, "utf8") > 8192)
            throw new Error("Input target or text is invalid");
          await cdp("Input.insertText", { text: input.text }, await session(id));
          break;
        case "/activate":
          await activate(id);
          break;
        case "/close": {
          const wasPrivate = targets.get(id).incognito;
          let timer;
          const closed = new Promise((resolve, reject) => {
            closingTargets.set(id, resolve);
            timer = setTimeout(() => reject(new Error("标签尚未关闭，请重试")), 4500);
          });
          // Keep consecutive close/new commands ordered after target destruction.
          closed.catch(() => {});
          let retry;
          try {
            await cdp("Target.closeTarget", { targetId: id });
            // Chromium can accept a close while a new window's first
            // navigation is starting, then keep the page. Ask again.
            retry = setInterval(() => {
              if (targets.has(id)) void cdp("Target.closeTarget", { targetId: id }).catch(() => {});
            }, 750);
            await closed;
            if (wasPrivate) await privateBrowser.prune();
          } finally { clearTimeout(timer); clearInterval(retry); closingTargets.delete(id); }
          break;
        }
        case "/navigate":
          await cdp(
            "Page.navigate",
            { url: checkedURL(input.url) },
            await session(id),
          );
          break;
        case "/resume-authorization":
          if (!targets.get(input.id)?.resumeAuthorization) throw new Error("授权页面已关闭");
          await loginBrowser.resumeAuthorization(input.id, session);
          break;
        case "/reload":
          await cdp("Page.reload", {}, await session(id));
          break;
        case "/back":
        case "/forward": {
          const sid = await session(id),
            h = await cdp("Page.getNavigationHistory", {}, sid),
            entry = h.entries[h.currentIndex + (req.url === "/back" ? -1 : 1)];
          if (entry)
            await cdp(
              "Page.navigateToHistoryEntry",
              { entryId: entry.id },
              sid,
            );
          break;
        }
        default:
          throw new Error("Unknown browser action");
      }
      return { ok: true };
    }, lightOps.includes(req.url) ? 4000 : 0, { dead: ["/profile-close", "/login-finish"].includes(req.url) ? undefined : () => res.destroyed, lane: profileLane, exemptCap: ["/profile-close", "/login-finish"].includes(req.url) }); // cleanup ops are idempotent and lane-ordered; dropping them when the host timed out leaves live windows/contexts behind // req.destroyed is true once body read; res.destroyed = client gone
    res.end(JSON.stringify(result));
  } catch (error) {
    if (error.code === "ENOSPC" || error.code === "EDQUOT") {
      res.writeHead(507);
      // Preserve the already-closed semantics (wave48): rewriting
      // every ENOSPC to a bare disk message hid that the window was
      // closed, so the host never stopped the egress link and repeat
      // closes could never stop it either. Fixed guest texts only;
      // no raw paths.
      const closed = typeof error.message === "string" && error.message.includes("已关闭");
      res.end(JSON.stringify({ code: "disk_full", error: closed ? error.message : "客机磁盘空间不足" }));
      return;
    }
    // This catch serves every route, not only /audit. A CDP command that
    // timed out means the controller did not answer, so it is 503 here as
    // well as on /audit. Other failures stay HTTP 400 with their own message.
    const timeout = classifyAuditFailure(error);
    if (timeout.code === "cdp_timeout") {
      res.writeHead(timeout.status);
      res.end(JSON.stringify({ error: timeout.error, stage: timeout.stage, code: timeout.code }));
      return;
    }
    res.writeHead(400);
    res.end(JSON.stringify({ error: error.message, ...(typeof error.code === "string" && error.code ? { code: error.code } : {}) }));
  }
});
// The workbench keeps its connections for 30 seconds between requests and
// each new one costs it an SSH session. Node's default of 5 seconds closed
// them first, also in the middle of a request that had just been sent.
server.keepAliveTimeout = 45000;
server.listen(18500, "127.0.0.1");
// Narrow opener socket for desktop sessions running under NoNewPrivileges=yes.
// Exposes only the five URL/focus/update routes, never browser admin APIs.
// It cannot tell which account a request comes from: guest-open checks that,
// and a program that connects here itself can name another account's route.
const openSocketDir = "/run/workbench-browser";
const openSocketPath = `${openSocketDir}/open.sock`;
const openServer = http.createServer(async (req, res) => {
  res.setHeader("Content-Type", "application/json");
  if (req.headers.origin !== undefined || req.method !== "POST" || !["/new", "/login-open", "/login-finish", "/desktop-focus", "/desktop-update"].includes(req.url)) {
    res.writeHead(403);
    res.end('{"error":"forbidden"}');
    return;
  }
  if (!ready || shuttingDown) {
    res.writeHead(503);
    res.end('{"error":"browser unavailable"}');
    return;
  }
  try {
    req.setEncoding("utf8");
    let text = "";
    for await (const chunk of req) {
      text += chunk;
      if (Buffer.byteLength(text) > 65536) throw new Error("Request too large");
    }
    const input = JSON.parse(text || "{}");
    // Only accept the fields supplied by guest-open. Never forward privileged
    // browser options or allow an opener to navigate to an internal URL.
    if (!input || typeof input !== "object" || Array.isArray(input) ||
        Object.keys(input).some(k => !["url", "login", "route", "account"].includes(k)) ||
        ["route", "account"].some(k => input[k] !== undefined &&
          (typeof input[k] !== "string" || !/^[a-f0-9]{24}$/.test(input[k])))) {
      throw new Error("invalid opener request");
    }
    if (req.url === "/login-open" || req.url === "/login-finish") {
      if (typeof input.login !== "string" || !/^[a-f0-9-]{16,64}$/.test(input.login)) throw new Error("invalid login");
    } else if (input.login) {
      throw new Error("unexpected login");
    }
    if (req.url === "/new" || req.url === "/login-open") {
      if (typeof input.url !== "string" || /[\x00-\x1f\x7f]/.test(input.url) ||
          !(req.url === "/new" && input.url === "about:blank" ||
            /^https?:\/\//.test(input.url) && new URL(input.url).hostname &&
            (req.url === "/new" || input.url.startsWith("https://")))) {
        throw new Error("invalid opener URL");
      }
    } else if (input.url) {
      throw new Error("unexpected URL");
    }
    if (req.url === "/desktop-focus") {
      broadcastState(false, true);
      res.end('{"ok":true}');
      return;
    }
    if (req.url === "/desktop-update") {
      if (events.size === 0) {
        res.writeHead(409);
        res.end('{"error":"no workbench connected"}');
        return;
      }
      const payload = "event: desktop-update\ndata: {}\n\n";
      for (const stream of events) stream.write(payload);
      res.end('{"ok":true}');
      return;
    }
    await mutate(async () => {
      const accountHome = input.account && (input.url === "https://claude.ai" || input.url === "https://claude.ai/");
      if (req.url === "/login-open" || (req.url === "/new" && (input.route || accountHome || isClaudeSignIn(input.url)))) {
        const external = req.url === "/new" && !isClaudeSignIn(input.url);
        const privateLogin = !external && !existsSync("/etc/workbench/login-browser-mode");
        openingTargets++;
        try {
          return await loginBrowser.open(input.login || randomUUID(), input.url, async tab => {
            targets.set(tab.targetId, loginBrowser.tab(tab));
            await activate(tab.targetId, true);
            return session(tab.targetId);
          }, { private: privateLogin, route: input.route, account: input.account, external });
        } finally {
          openingTargets--;
        }
      }
      if (req.url === "/login-finish") {
        await loginBrowser.finish(input.login);
        return { ok: true };
      }
      return newTab(input.url);
    });
    // Acknowledge only. Tab data stays on the authenticated control channel.
    res.end('{"ok":true}');
  } catch {
    res.writeHead(400);
    res.end('{"error":"invalid opener request"}');
  }
});
openServer.requestTimeout = 15000;
if (existsSync(openSocketDir)) {
  rmSync(openSocketPath, { force: true });
  openServer.listen(openSocketPath, () => {
    // Permission errors must fail the service so systemd can retry it.
    chmodSync(openSocketPath, 0o660);
  });
}
(async () => {
  // A cold guest can spend several seconds initializing the sandbox and fonts.
  // Keep ordinary commands bounded separately from this initial handshake.
  await cdp("Browser.getVersion", {}, undefined, 30000);
  await cdp("Target.setDiscoverTargets", { discover: true });
  const { targetInfos } = await cdp("Target.getTargets");
  for (const t of targetInfos) {
    if (t.url.startsWith("devtools://")) inspectors.add(t.targetId);
    if (isBrowserTab(t)) { const classified = classifyTab(t); if (classified) targets.set(t.targetId, classified); }
  }
  await cdp("Browser.setDownloadBehavior", {
    behavior: "allowAndName",
    downloadPath,
    eventsEnabled: true,
  });
  if (!targets.size) await newTab();
  else
    await activate(
      [...targets.values()].find((t) => t.url === restoreURL)?.targetId ||
        [...targets.keys()][0],
    );
  await setSplit({}).catch(() => {});
  await browserExtensions.restore();
  for (const tab of targets.values()) if (isNativeNewTab(tab.url)) await restoreHomepage(tab.targetId);
  if (freshProfile && activeId && targets.get(activeId)?.url === "about:blank")
    await cdp("Page.navigate", { url: homeURL }, await session(activeId));
  ready = true;
})().catch(error => {
  console.error("Browser startup failed:", error.message);
  process.exit(1);
});
process.on("SIGTERM", () => {
  shuttingDown = true;
  server.close();
  openServer.close();
  try { rmSync(openSocketPath, { force: true }); } catch {}
  void phoneBrowser?.dispose();
  // Cookie persistence can take up to the 12s CDP command timeout; the
  // old unconditional 2s exit(0) truncated saves and reported success.
  // Wait for shutdown summaries (browser-session unit sets no TimeoutStopSec;
  // log any profile/login that lost state, and exit non-zero then.
  const deadline = setTimeout(() => {
    console.error("Browser shutdown deadline exceeded; exiting with possible unsaved state");
    process.exit(1);
  }, 60000);
  void (async () => {
    const [login, profile] = await Promise.allSettled([loginBrowser.shutdown(), profileBrowser.shutdown()]);
    let failed = false;
    for (const [kind, result] of [["login", login], ["profile", profile]]) {
      if (result.status === "rejected") {
        failed = true;
        console.error(`Browser ${kind} shutdown failed: ${result.reason?.message || result.reason}`);
      } else if (result.value?.failures?.length) {
        failed = true;
        console.error(`Browser ${kind} shutdown failures: ${JSON.stringify(result.value.failures)}`);
      }
    }
    await cdp("Browser.close").catch(() => {});
    clearTimeout(deadline);
    process.exit(failed ? 1 : 0);
  })();
});
