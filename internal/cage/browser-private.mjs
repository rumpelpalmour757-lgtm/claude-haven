import { OwnershipRegistry } from "./browser-ownership.mjs";
// All user-created private tabs share one off-the-record Chromium context.
// Login and diagnostic contexts have independent owners.
export class PrivateBrowser {
  constructor(cdp, downloadPath, { ownership } = {}) {
    this.ownership = ownership || new OwnershipRegistry();
    this.contextToken = null;
    this.openChain = Promise.resolve();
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

  open(url, activate) {
    const run = this.openChain.then(() => this.openInner(url, activate), () => this.openInner(url, activate));
    this.openChain = run.catch(() => {});
    return run;
  }

  async openInner(url, activate) {
    await this.prune().catch(() => {});
    if (!this.context) {
      const { browserContextId } = await this.cdp("Target.createBrowserContext", { disposeOnDetach: true }, undefined, 12000);
      if (!browserContextId || typeof browserContextId !== "string") throw new Error("duplicate browser context");
      this.contextToken = this.ownership.claim(browserContextId, "private", { kind: "context" });
      this.context = browserContextId;
      this.disposeFailures = 0;
    }
    try {
      await this.cdp("Browser.setDownloadBehavior", {
        browserContextId: this.context, behavior: "allowAndName",
        downloadPath: this.downloadPath, eventsEnabled: true,
      }, undefined, 12000);
      const { targetId } = await this.cdp("Target.createTarget", {
        browserContextId: this.context, url, newWindow: true,
      }, undefined, 12000);
      if (!targetId || typeof targetId !== "string" || targetId === this.context) throw new Error("duplicate target");
      this.ownership.claim(targetId, "private"); this.targetIds.add(targetId);
      await activate(this.tab({ targetId, browserContextId: this.context, type: "page", url }));
      return { id: targetId, incognito: true };
    } catch (error) {
      await this.prune().catch(() => {});
      throw error;
    }
  }

  async prune() {
    if (!this.context) return;
    const context = this.context;
    const trackedBefore = new Set(this.targetIds);
    let targetInfos;
    try { ({ targetInfos } = await this.cdp("Target.getTargets")); }
    catch {
      if (++this.disposeFailures >= 3 && this.context === context) { this.ownership.release(this.contextToken); this.context = ""; this.contextToken = null; this.disposeFailures = 0; }
      return;
    }
    // Missing/empty browserContextId means the default context (CDP makes
    // the field optional); it must not block disposing an empty private
    // context forever. Other malformed entries still fail closed.
    if (!Array.isArray(targetInfos) || targetInfos.some(tab => !tab || typeof tab.type !== "string" || !tab.type || typeof tab.targetId !== "string" || !tab.targetId || (tab.browserContextId !== undefined && typeof tab.browserContextId !== "string"))) {
      if (++this.disposeFailures >= 3 && this.context === context) { this.ownership.release(this.contextToken); this.context = ""; this.contextToken = null; this.disposeFailures = 0; }
      return;
    }
    const livePrivate = new Set(targetInfos.filter(tab => tab.browserContextId === context).map(tab => tab.targetId));
    for (const id of trackedBefore) if (!livePrivate.has(id)) { this.ownership.releaseId(id, "private"); this.targetIds.delete(id); }
    if (livePrivate.size || this.targetIds.size) { this.disposeFailures = 0; return; }
    try {
      await this.cdp("Target.disposeBrowserContext", { browserContextId: context });
      if (this.context === context) { this.ownership.release(this.contextToken); this.context = ""; this.contextToken = null; }
      this.disposeFailures = 0;
    } catch {
      // Retain for retry, but a permanently-gone context must not wedge
      // private browsing forever: after bounded failures, drop it so the
      // next open creates a fresh context.
      if (++this.disposeFailures >= 3 && this.context === context) { this.ownership.release(this.contextToken); this.context = ""; this.contextToken = null; this.disposeFailures = 0; }
    }
  }
}
