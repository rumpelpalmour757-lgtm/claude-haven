import { useLayoutEffect, useRef } from "react";
import { native, nativeAvailable } from "./api";
import { getClientContext } from "./client-context.mjs";
import { managedBrowserChild, singleHavenBrowser } from "./haven-browser.mjs";
import { browserDispatch } from "./main-browser-relay.mjs";

function launcherConnection() {
  const context = getClientContext();
  return singleHavenBrowser() && !managedBrowserChild() && nativeAvailable() &&
    context.desktop_gateway && !context.client_only && context.connection?.state === "connected" &&
    location.pathname === "/" ? context.connection_id : "";
}

export function useMainBrowser(view) {
  const live = useRef(null), relay = useRef(null);
  const id = launcherConnection();
  useLayoutEffect(() => {
    live.current = view;
    void relay.current?.resume();
  });
  useLayoutEffect(() => {
    if (!id) return;
    const dispatch = browserDispatch({
      context: launcherConnection,
      view: () => live.current,
      reply: values => native("mainBrowserReply", values),
    });
    relay.current = dispatch;
    const receive = event => {
      if (event.target !== window || launcherConnection() !== id) return;
      event.preventDefault();
      void dispatch.command(event.detail).catch(() => {});
    };
    window.addEventListener("haven-main-browser", receive);
    window.addEventListener("cage-account-locked", dispatch.invalidate);
    window.addEventListener("pagehide", dispatch.invalidate);
    return () => {
      dispatch.dispose();
      relay.current = null;
      window.removeEventListener("haven-main-browser", receive);
      window.removeEventListener("cage-account-locked", dispatch.invalidate);
      window.removeEventListener("pagehide", dispatch.invalidate);
    };
  }, [id]);
}
