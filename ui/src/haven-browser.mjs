import { getClientContext } from "./client-context.mjs";

// Only a local Windows launcher owns the persistent browser. Remote connections
// keep their own server's behavior even inside a Windows desktop window.
export function singleHavenBrowser() {
  const context = getClientContext();
  const mode = globalThis.window?.cageAccountMode;
  return context.mode === "local" && context.client_platform === "windows" &&
    (mode === "launcher" || mode === "isolated");
}

export function managedBrowserChild() {
  return singleHavenBrowser() && globalThis.window.cageAccountMode === "isolated";
}

export function sharedBrowserTab(tab) {
  return singleHavenBrowser() && !managedBrowserChild() &&
    tab?.kind === "web" && !tab.login && !tab.incognito && !tab.profile_id;
}
