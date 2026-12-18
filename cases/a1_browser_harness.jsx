import React, { useEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { AccountProvider, AccountGate, useAccount } from "@target-ui/account.jsx";
import { api, uploadFile } from "@target-ui/api.js";
import { setClientContext, getClientContext } from "@target-ui/client-context.mjs";

// Set initial local client context matching production desktop/web runtime.
setClientContext({
  mode: "local",
  connection_id: "conn-1",
  desktop_gateway: false,
  client_platform: "windows",
});

function MockWorkspace() {
  const { account, refresh, act } = useAccount();
  const [draft, setDraft] = useState("");
  const [route, setRoute] = useState("main");
  const [actionCount, setActionCount] = useState(0);
  const [profileNotice, setProfileNotice] = useState("");
  const [dialogOpen, setDialogOpen] = useState(false);

  useEffect(() => {
    window.__v2.workspaceMountCount += 1;
    window.__v2.setWorkspaceRoute = setRoute;
    window.__v2.setProfileNotice = setProfileNotice;
    window.__v2.setDialogOpen = setDialogOpen;
    window.__v2.getWorkspaceDraft = () => document.getElementById("ws-input")?.value ?? "";
    return () => {
      window.__v2.workspaceUnmountCount += 1;
    };
  }, []);

  const triggerWorkspaceAction = async () => {
    setActionCount((c) => c + 1);
    try {
      await api("/workspace/action", { binding: account?.device_binding || "", draft });
    } catch { /* recorded server-side */ }
  };

  return (
    <section data-testid="workspace-root" data-binding={account?.device_binding || ""} data-route={route}>
      <h2 data-testid="workspace-heading">Workspace: {account?.username || "unknown"}</h2>
      <input
        id="ws-input"
        data-testid="workspace-input"
        aria-label="工作区输入"
        value={draft}
        onChange={(e) => setDraft(e.target.value)}
      />
      <button
        id="ws-action-btn"
        data-testid="workspace-action-btn"
        type="button"
        onClick={triggerWorkspaceAction}
      >
        执行工作区操作 ({actionCount})
      </button>
      <button
        id="ws-refresh-btn"
        type="button"
        onClick={() => void refresh().catch(() => {})}
      >
        刷新状态
      </button>
      <button
        id="ws-lock-btn"
        type="button"
        onClick={() => void act("lock").catch(() => {})}
      >
        锁定
      </button>
      {profileNotice ? (
        <div id="ws-profile-notice" role="status" data-testid="profile-notice-banner">{profileNotice}</div>
      ) : null}
      {dialogOpen ? (
        <div id="ws-modal" role="dialog" aria-modal="true" data-testid="stability-modal">
          <p>确认执行档案状态核对</p>
          <button id="ws-modal-cancel" type="button" onClick={() => setDialogOpen(false)}>取消</button>
        </div>
      ) : null}
    </section>
  );
}

function HarnessRoot() {
  const [mountKey, setMountKey] = useState(1);
  const [mounted, setMounted] = useState(true);
  const accountApiRef = useRef(null);

  function AccountHookBridge({ children }) {
    const ctx = useAccount();
    accountApiRef.current = ctx;
    return children;
  }

  useEffect(() => {
    window.__v2.remount = () => setMountKey((k) => k + 1);
    window.__v2.setMounted = (flag) => setMounted(Boolean(flag));
    window.__v2.getAccountCtx = () => accountApiRef.current;
    window.__v2.callApi = (p, b) => api(p, b);
    window.__v2.callUpload = (p, text = "synth-file") =>
      uploadFile(p, new Blob([text], { type: "text/plain" }));
    window.__v2.setConn = (connection_id) => {
      setClientContext({ ...getClientContext(), connection_id });
    };
    window.__v2.setNativeRenew = (mode) => {
      if (!mode || mode === "none") {
        delete window.cageNativeBridge;
        return;
      }
      window.cageNativeBridge = {
        async postMessage(msg) {
          window.__v2.nativeCalls.push(msg);
          if (msg.action === "refreshSession") {
            if (mode === "fail") throw new Error("native refreshSession failed");
            return { url: `${location.origin}/#renewed-token-${window.__v2.nativeCalls.length}` };
          }
          if (msg.action === "accountDevice") return { supported: false };
          if (msg.action === "workbenchReady") return true;
          return true;
        },
      };
    };
    window.__v2.ready = true;
  }, []);

  if (!mounted) return <div data-testid="unmounted-shell">unmounted</div>;
  return (
    <AccountProvider key={mountKey}>
      <AccountHookBridge>
        <AccountGate>
          <MockWorkspace />
        </AccountGate>
      </AccountHookBridge>
    </AccountProvider>
  );
}

// Frame-level MutationObserver + RAF exposure detector
window.__v2 = {
  ready: false,
  nativeCalls: [],
  workspaceMountCount: 0,
  workspaceUnmountCount: 0,
  watchingExposure: false,
  exposedWorkspaceFrames: 0,
  exposureLog: [],
  eventsLog: [],
  startExposureWatch() {
    this.watchingExposure = true;
    this.exposedWorkspaceFrames = 0;
    this.exposureLog = [];
  },
  stopExposureWatch() {
    this.watchingExposure = false;
    return { exposedWorkspaceFrames: this.exposedWorkspaceFrames, exposureLog: this.exposureLog.slice(0, 10) };
  },
  inspect() {
    const ws = document.querySelector('[data-testid="workspace-root"]');
    const gate = document.querySelector(".account-gate");
    const recovery = document.querySelector(".account-recovery");
    const formInputs = [...document.querySelectorAll(".account-gate input, .account-gate textarea")].map((el) => ({
      type: el.type || el.tagName,
      valueLen: (el.value || "").length,
      disabled: Boolean(el.disabled),
    }));
    const wsRect = ws ? ws.getBoundingClientRect() : null;
    const wsStyle = ws ? getComputedStyle(ws) : null;
    const wsVisible = Boolean(
      ws &&
        wsRect &&
        wsRect.width > 0 &&
        wsRect.height > 0 &&
        wsStyle &&
        wsStyle.display !== "none" &&
        wsStyle.visibility !== "hidden" &&
        Number(wsStyle.opacity) > 0,
    );
    const activeEl = document.activeElement;
    return {
      wsDomPresent: Boolean(ws),
      wsVisible,
      wsBinding: ws?.getAttribute("data-binding") || null,
      wsInputVal: document.getElementById("ws-input")?.value ?? null,
      gateVisible: Boolean(gate),
      recoveryVisible: Boolean(recovery),
      heading: document.querySelector("h1, h2")?.textContent?.trim() || "",
      alerts: [...document.querySelectorAll('[role="alert"]')].map((e) => e.textContent?.trim() || ""),
      statuses: [...document.querySelectorAll('[role="status"]')].map((e) => e.textContent?.trim() || ""),
      formInputs,
      activeElementId: activeEl?.id || "",
      activeElementTag: activeEl?.tagName || "",
      activeInWorkspace: Boolean(ws && activeEl && ws.contains(activeEl)),
      exposedWorkspaceFrames: this.exposedWorkspaceFrames,
      eventsCount: this.eventsLog.length,
    };
  },
};

for (const evName of ["cage-account-locked", "cage-session-expired"]) {
  window.addEventListener(evName, (ev) => {
    window.__v2.eventsLog.push({ type: evName, detail: ev.detail ? { ...ev.detail } : null, ts: performance.now() });
  });
}

const checkExposure = (source) => {
  if (!window.__v2.watchingExposure) return;
  const ws = document.querySelector('[data-testid="workspace-root"]');
  if (ws) {
    const r = ws.getBoundingClientRect();
    const s = getComputedStyle(ws);
    if (r.width > 0 && r.height > 0 && s.display !== "none" && s.visibility !== "hidden") {
      window.__v2.exposedWorkspaceFrames += 1;
      window.__v2.exposureLog.push({ source, binding: ws.getAttribute("data-binding"), ts: performance.now() });
    }
  }
};

const observer = new MutationObserver(() => checkExposure("mutation"));
observer.observe(document.body, { childList: true, subtree: true, attributes: true });

createRoot(document.getElementById("root")).render(<HarnessRoot />);
