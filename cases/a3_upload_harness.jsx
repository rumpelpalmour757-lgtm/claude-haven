import React, { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { BrowserUploads } from "@target-ui/browser-uploads.jsx";
import { setClientContext } from "@target-ui/client-context.mjs";

setClientContext({
  mode: "local",
  connection_id: "conn-a3",
  desktop_gateway: false,
  client_platform: "windows",
});

function UploadHarnessRoot() {
  const [requests, setRequests] = useState([]);
  const [mountKey, setMountKey] = useState(1);

  useEffect(() => {
    window.__a3.setRequests = (next) => setRequests(next);
    window.__a3.remount = () => {
      window.__a3.statuses = [];
      setRequests([]);
      setMountKey((k) => k + 1);
    };
    window.__a3.setNativeMode = (handlerCode) => {
      if (!handlerCode) {
        delete window.cageNativeBridge;
        return;
      }
      window.cageNativeBridge = {
        postMessage(msg) {
          window.__a3.nativeCalls.push(msg);
          if (window.__a3.nativeHandler) return window.__a3.nativeHandler(msg);
          return Promise.resolve({ canceled: true });
        },
      };
    };
    window.__a3.ready = true;
  }, []);

  return (
    <div data-testid="a3-shell">
      <BrowserUploads
        key={mountKey}
        requests={requests}
        onStatus={(msg) => window.__a3.statuses.push(String(msg))}
      />
    </div>
  );
}

window.__a3 = {
  ready: false,
  statuses: [],
  nativeCalls: [],
  nativeHandler: null,
  inspect() {
    const modal = document.querySelector(".modal, [role='dialog']");
    const fileInput = document.querySelector('input[type="file"]');
    const primaryBtn = document.querySelector("button.primary");
    const cancelBtn = [...document.querySelectorAll("button")].find((b) => b.textContent?.includes("取消上传"));
    const progressEl = document.querySelector("progress");
    const statusTexts = [...document.querySelectorAll('[role="status"]')].map((e) => e.textContent?.trim() || "");
    const alertTexts = [...document.querySelectorAll('[role="alert"]')].map((e) => e.textContent?.trim() || "");
    return {
      modalOpen: Boolean(modal),
      hasFileInput: Boolean(fileInput),
      fileInputDisabled: Boolean(fileInput?.disabled),
      hasPrimaryBtn: Boolean(primaryBtn),
      primaryBtnDisabled: Boolean(primaryBtn?.disabled),
      hasCancelBtn: Boolean(cancelBtn),
      hasProgress: Boolean(progressEl),
      statusTexts,
      alertTexts,
      onStatuses: [...this.statuses],
      nativeCalls: this.nativeCalls.map((c) => ({ action: c.action, id: c.id, target: c.target })),
    };
  },
  selectSyntheticFiles(fileSpecs) {
    const input = document.querySelector('input[type="file"]');
    if (!input) throw new Error("file input not mounted");
    const dt = new DataTransfer();
    for (const f of fileSpecs) {
      dt.items.add(new File([f.content || "synth-data"], f.name, { type: f.type || "text/plain" }));
    }
    input.files = dt.files;
    input.dispatchEvent(new Event("change", { bubbles: true }));
  },
};

createRoot(document.getElementById("root")).render(<UploadHarnessRoot />);
