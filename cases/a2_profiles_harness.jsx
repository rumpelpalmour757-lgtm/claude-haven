import React, { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { BrowserProfilesPanel } from "@target-ui/browser-profiles.jsx";
import { setClientContext } from "@target-ui/client-context.mjs";

setClientContext({
  mode: "local",
  connection_id: "conn-a2",
  desktop_gateway: false,
  client_platform: "windows",
});

window.__a2 = {
  ready: false,
  toasts: [],
  confirms: [],
  openedSettings: [],
  openedProfiles: [],
  resetLogs() {
    this.toasts = [];
    this.confirms = [];
    this.openedSettings = [];
    this.openedProfiles = [];
  },
  inspect() {
    const root = document.getElementById("root");
    const docOverflowX = document.documentElement.scrollWidth - document.documentElement.clientWidth;
    const buttons = [...document.querySelectorAll("button")].map((b) => ({
      text: (b.textContent || "").trim(),
      title: b.getAttribute("title") || "",
      ariaLabel: b.getAttribute("aria-label") || "",
      disabled: b.disabled,
      visible: b.getBoundingClientRect().width > 0 && b.getBoundingClientRect().height > 0,
    }));
    const alerts = [...document.querySelectorAll('[role="alert"], [role="status"]')].map((e) => (e.textContent || "").trim());
    return {
      text: root?.innerText || "",
      docOverflowX,
      viewportWidth: window.innerWidth,
      devicePixelRatio: window.devicePixelRatio,
      buttonCount: buttons.length,
      visibleButtons: buttons.filter((b) => b.visible).length,
      buttons,
      alerts,
      toasts: [...this.toasts],
      confirms: [...this.confirms],
      openedSettings: [...this.openedSettings],
    };
  },
};

function A2HarnessRoot() {
  const [status, setStatus] = useState({ ready: true });
  const [mountKey, setMountKey] = useState(1);

  useEffect(() => {
    window.__a2.setStatus = setStatus;
    window.__a2.remount = () => setMountKey((k) => k + 1);
    window.__a2.ready = true;
  }, []);

  return (
    <BrowserProfilesPanel
      key={mountKey}
      status={status}
      running={Boolean(status?.ready)}
      busy={false}
      onConfirm={(opts) => {
        window.__a2.confirms.push(opts);
        opts?.onConfirm?.();
      }}
      onNotify={(msg) => {
        window.__a2.toasts.push(String(msg));
      }}
      onOpenSettings={(tab) => {
        window.__a2.openedSettings.push(tab);
      }}
      onOpened={(p) => {
        window.__a2.openedProfiles.push(p);
      }}
    />
  );
}

createRoot(document.getElementById("root")).render(<A2HarnessRoot />);
