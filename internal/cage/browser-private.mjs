import { OwnershipRegistry } from "./browser-ownership.mjs";
// All user-created private tabs share one off-the-record Chromium context.
// Login and diagnostic contexts have independent owners.
export class PrivateBrowser {
  constructor(cdp, downloadPath, { ownership } = {}) {
    this.ownership = ownership || new OwnershipRegistry();
    this.contextToken = null;
    this.chain = Promise.resolve();
    this.pruneQueued = null;
    this.cdp = cdp;
    this.downloadPath = downloadPath;
    this.context = "";
    this.disposeFailures = 0;
    this.targetIds = new Set();
  }

  tab(raw) {
    const mine = this.context && raw.browserContextId === this.context;
    const adopted = mine && raw.targetId ? this.ownership.adopt(raw.targetId, "private", { stealFrom: ["agent:normal"] }) : null;
    if (adopted) this.targetIds.add(raw.targetId);
    return { ...raw, incognito: Boolean(raw.incognito || adopted) };
  }

  // Open and prune share one chain: a prune disposing the context while
  // an open is between its own prune and createTarget used to hand the
  // open a just-disposed (or empty) context id.
  enqueue(operation) {
    const run = this.chain.then(operation, operation);
    this.chain = run.catch(() => {});
    return run;
  }

  open(url, activate) {
    return this.enqueue(() => this.openInner(url, activate));
  }

  // Concurrent prunes coalesce into one attempt: one /close triggers two
  // prune paths, and three parallel prunes during one CDP fault must not
  // burn the bounded dispose-retry budget in a single instant.
  prune() {
    if (!this.pruneQueued) {
      this.pruneQueued = this.enqueue(async () => {
        // A prune requested while this snapshot was in flight (tab closed
        // mid-snapshot) must rerun, not coalesce into the stale snapshot
        // that still saw the tab alive.
        do { this.pruneAgain = false; const live = await this.pruneInner(); if (!live) this.pruneAgain = false; } while (this.pruneAgain);
      }).finally(() => { this.pruneQueued = null; });
    } else {
      this.pruneAgain = true;
    }
    return this.pruneQueued;
  }

  async openInner(url, activate) {
    await this.pruneInner().catch(() => {});
    if (!this.context) {
      const { browserContextId } = await this.cdp("Target.createBrowserContext", { disposeOnDetach: true }, undefined, 12000);
      if (!browserContextId || typeof browserContextId !== "string") throw new Error("duplicate browser context");
      try {
        this.contextToken = this.ownership.claim(browserContextId, "private", { kind: "context" });
      } catch (error) {
        // The context exists in Chromium but is not ours to track; dispose
        // it instead of leaking an unregistered off-the-record context.
        // A conflict means the id is another owner's live context, which
        // must never be disposed here.
        if (!this.ownership.ownerOf(browserContextId)) {
          await this.cdp("Target.disposeBrowserContext", { browserContextId }).catch(() => {});
        }
        throw error;
      }
      this.context = browserContextId;
      this.disposeFailures = 0;
    }
    const context = this.context;
    try {
      await this.cdp("Browser.setDownloadBehavior", {
        browserContextId: context, behavior: "allowAndName",
        downloadPath: this.downloadPath, eventsEnabled: true,
      }, undefined, 12000);
      if (this.context !== context) throw new Error("private context changed");
      const { targetId } = await this.cdp("Target.createTarget", {
        browserContextId: context, url, newWindow: true,
      }, undefined, 12000);
      if (!targetId || typeof targetId !== "string" || targetId === context) throw new Error("duplicate target");
      this.ownership.claim(targetId, "private"); this.targetIds.add(targetId);
      await activate(this.tab({ targetId, browserContextId: context, type: "page", url }));
      return { id: targetId, incognito: true };
    } catch (error) {
      await this.pruneInner().catch(() => {});
      throw error;
    }
  }

  dropContext(context) {
    if (this.context !== context) return;
    this.ownership.release(this.contextToken);
    this.context = "";
    this.contextToken = null;
    this.disposeFailures = 0;
    // Tabs adopted while dispose was in flight died with the context;
    // release their claims instead of leaking them forever.
    for (const id of this.targetIds) this.ownership.releaseId(id, "private");
    this.targetIds.clear();
  }

  async pruneInner() {
    if (!this.context) return;
    const context = this.context;
    const trackedBefore = new Set(this.targetIds);
    let targetInfos;
    try { ({ targetInfos } = await this.cdp("Target.getTargets")); }
    catch {
      // Unknown state: never discard. The context may still hold live
      // private tabs; dropping the reference orphans it undisposed and
      // makes those tabs vanish from tracking. Only a snapshot that
      // confirms empty plus a failing dispose counts toward the bound.
      return;
    }
    // Missing/empty browserContextId means the default context (CDP makes
    // the field optional); it must not block disposing an empty private
    // context forever. Other malformed entries still fail closed, and a
    // malformed snapshot is unknown state, not proof of emptiness.
    if (!Array.isArray(targetInfos) || targetInfos.some(tab => !tab || typeof tab.type !== "string" || !tab.type || typeof tab.targetId !== "string" || !tab.targetId || (tab.browserContextId !== undefined && typeof tab.browserContextId !== "string"))) {
      return;
    }
    // Only page targets keep the private context alive: a leftover
    // service worker must not carry cookies/storage into the next
    // private session (same leftover wave20 fixed for profiles).
    const livePrivate = new Set(targetInfos.filter(tab => tab.browserContextId === context && tab.type === "page").map(tab => tab.targetId));
    for (const id of trackedBefore) if (!livePrivate.has(id)) { this.ownership.releaseId(id, "private"); this.targetIds.delete(id); }
    if (livePrivate.size || this.targetIds.size) { this.disposeFailures = 0; return true; }
    try {
      await this.cdp("Target.disposeBrowserContext", { browserContextId: context });
      this.dropContext(context);
    } catch {
      // Retain for retry, but a permanently-gone context must not wedge
      // private browsing forever: after bounded failures, drop it so the
      // next open creates a fresh context. Count only failures for this
      // context generation; a stale failure must not tax a fresh context.
      if (this.context === context && ++this.disposeFailures >= 3) this.dropContext(context);
    }
  }
}
