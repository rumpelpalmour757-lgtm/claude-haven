// All user-created private tabs share one off-the-record Chromium context.
// Login and diagnostic contexts have independent owners.
export class PrivateBrowser {
  constructor(cdp, downloadPath) {
    this.cdp = cdp;
    this.downloadPath = downloadPath;
    this.context = "";
    this.disposeFailures = 0;
  }

  tab(raw) {
    return { ...raw, incognito: Boolean(raw.incognito || this.context && raw.browserContextId === this.context) };
  }

  async open(url, activate) {
    await this.prune().catch(() => {});
    if (!this.context) {
      const { browserContextId } = await this.cdp("Target.createBrowserContext", { disposeOnDetach: true }, undefined, 12000);
      if (!browserContextId || typeof browserContextId !== "string") throw new Error("duplicate browser context");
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
      await activate(this.tab({ targetId, browserContextId: this.context, type: "page", url }));
      return { id: targetId, incognito: true };
    } catch (error) {
      await this.prune().catch(() => {});
      throw error;
    }
  }

  async prune() {
    if (!this.context) return;
    const { targetInfos } = await this.cdp("Target.getTargets");
    // Missing/empty browserContextId means the default context (CDP makes
    // the field optional); it must not block disposing an empty private
    // context forever. Other malformed entries still fail closed.
    if (!Array.isArray(targetInfos) || targetInfos.some(tab => !tab || typeof tab.type !== "string" || !tab.type || typeof tab.targetId !== "string" || !tab.targetId || (tab.browserContextId !== undefined && typeof tab.browserContextId !== "string"))) return;
    if (targetInfos.some(tab => tab.browserContextId === this.context)) return;
    try {
      await this.cdp("Target.disposeBrowserContext", { browserContextId: this.context });
      this.context = "";
      this.disposeFailures = 0;
    } catch {
      // Retain for retry, but a permanently-gone context must not wedge
      // private browsing forever: after bounded failures, drop it so the
      // next open creates a fresh context.
      if (++this.disposeFailures >= 3) { this.context = ""; this.disposeFailures = 0; }
    }
  }
}
