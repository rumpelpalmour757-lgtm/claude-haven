import net from "node:net";
import { join } from "node:path";
import { mkdir, rm } from "node:fs/promises";
import { formatCDPDiagnostic } from "./browser-login.mjs";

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
async function profileRouteProxy(route) {
  if (!idPattern.test(route)) throw new Error("账号出口无效");
  const sockets = new Set();
  const server = net.createServer((client) => {
    const remote = net.connect({ path: `/run/account-routes/${route}/browser.sock` });
    for (const [socket, peer] of [[client, remote], [remote, client]]) {
      sockets.add(socket);
      socket.on("error", () => socket.destroy());
      socket.on("close", () => {
        sockets.delete(socket);
        peer.destroy();
      });
    }
    client.pipe(remote).pipe(client);
  });
  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  return {
    options: {
      proxyServer: "socks5://127.0.0.1:" + server.address().port,
      proxyBypassList: "<-loopback>",
    },
    close() {
      server.close();
      for (const socket of sockets) socket.destroy();
    },
  };
}

function serializeCookies(cookies) {
  return cookies
    .filter((cookie) => !cookie.partitionKeyOpaque)
    .map((cookie) => {
      const { size, session, partitionKeyOpaque, ...params } = cookie;
      if (session) delete params.expires;
      if (!cookie.domain.startsWith(".")) {
        params.url = (cookie.secure ? "https://" : "http://") + cookie.domain + "/";
        delete params.domain;
      }
      return params;
    });
}

// Manages AdsPower-style isolated Chromium BrowserContexts inside the VM.
// Each profile owns an isolated storage partition, encrypted cookie jar,
// optional per-node network namespace proxy bridge, and honest CDP region
// overrides without ever enabling DevTools runtime domain on user pages.
export class ProfileBrowser {
  constructor(cdp, cookies, { downloadBase = "", commandTimeout = 12000, navigateTimeout = 25000, navigateWait = 2500 } = {}) {
    this.cdp = cdp;
    this.cookies = cookies;
    this.downloadBase = downloadBase;
    this.commandTimeout = commandTimeout;
    this.navigateTimeout = navigateTimeout;
    this.navigateWait = navigateWait;
    this.profiles = new Map();
    this.contexts = new Map();
    this.targets = new Map();
  }

  tab(raw, previous) {
    const entry =
      this.targets.get(raw.targetId) ||
      this.contexts.get(raw.browserContextId) ||
      this.targets.get(raw.openerId);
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

  async applySession(targetId, sessionId) {
    const entry = this.targets.get(targetId);
    if (!entry) return;
    if (entry.timezone) {
      await this.cdp("Emulation.setTimezoneOverride", { timezoneId: entry.timezone }, sessionId, this.commandTimeout).catch(() => {});
    }
    if (entry.language) {
      await this.cdp("Emulation.setLocaleOverride", { locale: entry.language }, sessionId, this.commandTimeout).catch(() => {});
    }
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
        close_issue: entry.closeIssue,
        tab_count: tabIds.length,
        tab_ids: tabIds,
        active_tab_id: activeTabId,
        active_url: activeTarget?.url || "",
        route_id: entry.route || "",
        timezone: entry.timezone || "",
        language: entry.language || "",
        cookie_count: entry.cookieCount || 0,
        opened_at: entry.openedAt,
      });
    }
    return items;
  }

  async open(spec, activateTab) {
    const id = typeof spec?.id === "string" ? spec.id : "";
    if (!idPattern.test(id)) throw new Error("浏览器档案无效");
    const route = typeof spec?.route === "string" && spec.route ? spec.route : "";
    if (route && !idPattern.test(route)) throw new Error("账号出口无效");

    const name = typeof spec?.name === "string" && spec.name.trim() ? spec.name.trim().slice(0, 64) : `环境 #${spec?.number || 1}`;
    const number = Number.isInteger(spec?.number) && spec.number > 0 ? spec.number : 0;
    const timezone = typeof spec?.timezone === "string" && spec.timezone.length <= 128 ? spec.timezone.trim() : "";
    const rawLanguage = typeof spec?.browser_language === "string" ? spec.browser_language.trim() : "";
    const language = langPattern.test(rawLanguage) ? rawLanguage : "";
    const urls = Array.isArray(spec?.startup_urls)
      ? spec.startup_urls.map(validProfileURL).filter(Boolean).slice(0, 8)
      : [];
    if (!urls.length) urls.push("https://www.bing.com/");

    const existing = this.profiles.get(id);
    if (existing) {
      if (existing.closing || existing.saving) throw new Error("关闭环境失败");
      if (existing.route === route && existing.targets.size > 0) {
        existing.name = name;
        existing.number = number;
        existing.timezone = timezone;
        existing.language = language;
        const firstTab = [...existing.targets][existing.targets.length - 1];
        await activateTab({ targetId: firstTab, browserContextId: existing.browserContextId, type: "page", reuse: true });
        return {
          id,
          running: true,
          tab_id: firstTab,
          tab_count: existing.targets.size,
          route_id: existing.route,
          reused: true,
        };
      }
      await this.close(id);
    }

    let stage = "init";
    let proxy = null;
    let browserContextId = "";
    try {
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
      browserContextId = created.browserContextId;

      if (this.downloadBase) {
        const profileDownloads = join(this.downloadBase, "profile-" + id);
        await mkdir(profileDownloads, { recursive: true, mode: 0o700 }).catch(() => {});
        await this.cdp(
          "Browser.setDownloadBehavior",
          { behavior: "allowAndName", browserContextId, downloadPath: profileDownloads, eventsEnabled: true },
          undefined,
          this.commandTimeout,
        ).catch(() => {});
      }

      stage = "load-cookies";
      const restored = await this.cookies.load(id);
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
        browserContextId,
        proxy,
        cookieCount: restored.length,
        openedAt: new Date().toISOString(),
        targets: new Set(),
      };
      this.profiles.set(id, entry);
      this.contexts.set(browserContextId, entry);

      let firstTargetId = "";
      for (let i = 0; i < urls.length; i++) {
        stage = "create-target";
        const { targetId } = await this.cdp(
          "Target.createTarget",
          { browserContextId, url: "about:blank", newWindow: i === 0 },
          undefined,
          this.commandTimeout,
        );
        entry.targets.add(targetId);
        this.targets.set(targetId, entry);
        if (i === 0) firstTargetId = targetId;

        stage = "activate-target";
        const sessionId = await activateTab({
          targetId,
          browserContextId,
          type: "page",
          url: urls[i],
          focus: i === 0,
        });
        await this.applySession(targetId, sessionId);
        stage = "navigate";
        await this.navigate(urls[i], sessionId);
      }

      return {
        id,
        running: true,
        tab_id: firstTargetId,
        tab_count: entry.targets.size,
        route_id: route,
        cookie_count: entry.cookieCount,
      };
    } catch (error) {
      console.error(`Profile browser open failed (stage=${stage}): ${formatCDPDiagnostic(error)}`);
      if (this.profiles.has(id)) {
        await this.close(id, { persistCookies: false }).catch(() => {});
      } else {
        if (browserContextId) {
          await this.cdp("Target.disposeBrowserContext", { browserContextId }).catch(() => {});
        }
        proxy?.close();
      }
      throw new Error("浏览器档案未能打开");
    }
  }

  async navigate(url, sessionId) {
    const navigation = Promise.resolve(this.cdp("Page.navigate", { url }, sessionId, this.navigateTimeout));
    let deferred = false;
    let waitTimer;
    try {
      await Promise.race([
        navigation,
        new Promise((resolve) => {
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
      void navigation.catch((error) => {
        console.error(`Profile navigation failed after handoff: ${formatCDPDiagnostic(error)}`);
      });
    }
  }

  async persistCookies(entry) {
    if (entry.saving) throw new Error("保存失败");
    entry.saving = true;
    try {
      const { cookies } = await this.cdp(
        "Storage.getCookies",
        { browserContextId: entry.browserContextId },
        undefined,
        this.commandTimeout,
      );
      if (!Array.isArray(cookies)) throw new Error("保存失败");
      const serialized = serializeCookies(cookies);
      await this.cookies.save(entry.id, serialized);
      entry.cookieCount = serialized.length;
      if (entry.closeIssue === "save_failed") delete entry.closeIssue;
    } catch {
      entry.closeIssue = "save_failed";
      throw new Error("保存失败");
    } finally {
      entry.saving = false;
    }
  }

  async targetClosed(targetId) {
    const entry = this.targets.get(targetId);
    if (!entry) return;
    this.targets.delete(targetId);
    entry.targets.delete(targetId);
    if (entry.closing) return;
    if (entry.targets.size === 0) {
      await this.close(entry.id, { persistCookies: true });
    } else {
      await this.persistCookies(entry);
    }
  }

  async close(id, { persistCookies = true } = {}) {
    if (!idPattern.test(id)) throw new Error("浏览器档案无效");
    const entry = this.profiles.get(id);
    if (!entry) return;
    if (entry.closing || entry.saving) throw new Error("关闭环境失败");
    entry.closing = true;
    try {
      // Keep the context and its route available for a retry until both
      // operations are acknowledged. Closing individual tabs cannot prove
      // that the context itself was disposed.
      if (persistCookies) await this.persistCookies(entry);
      try {
        await this.cdp("Target.disposeBrowserContext", { browserContextId: entry.browserContextId }, undefined, this.commandTimeout);
      } catch {
        entry.closeIssue = "close_failed";
        throw new Error("关闭环境失败");
      }
      this.profiles.delete(id);
      this.contexts.delete(entry.browserContextId);
      for (const targetId of entry.targets) {
        if (this.targets.get(targetId) === entry) this.targets.delete(targetId);
      }
      entry.proxy?.close();
      return { ok: true, id, closed: true, cookie_saved: persistCookies };
    } finally {
      entry.closing = false;
    }
  }

  async wipeCookieFile(id) {
    if (!idPattern.test(id)) throw new Error("浏览器档案无效");
    const file = join(this.cookies.directory, id);
    await rm(file, { force: true }).catch(() => {});
  }

  async rotate(id) {
    if (!idPattern.test(id)) throw new Error("浏览器档案无效");
    await this.close(id, { persistCookies: false });
    await this.wipeCookieFile(id);
  }

  async remove(id) {
    if (!idPattern.test(id)) throw new Error("浏览器档案无效");
    await this.close(id, { persistCookies: false });
    await this.wipeCookieFile(id);
    if (this.downloadBase) {
      await rm(join(this.downloadBase, "profile-" + id), { recursive: true, force: true }).catch(() => {});
    }
  }

  async shutdown() {
    for (const id of [...this.profiles.keys()]) {
      await this.close(id, { persistCookies: true }).catch(() => {});
    }
  }
}
