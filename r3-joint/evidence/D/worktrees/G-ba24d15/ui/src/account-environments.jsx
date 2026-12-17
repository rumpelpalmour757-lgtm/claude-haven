import React, { useCallback, useEffect, useRef, useState } from "react";
import { Monitor, Plus, RefreshCw } from "lucide-react";
import { native, nativeAvailable } from "./api";
import { getClientContext } from "./client-context.mjs";
import { useTranslation } from "./interface-language.mjs";

const changed = "cage-account-environments-changed";

export function canManageAccountEnvironments() {
  const context = getClientContext();
  return context.mode === "local" && context.client_platform === "windows" &&
    Boolean(context.connection_id) && window.cageAccountMode === "launcher" && nativeAvailable();
}

export async function manageAccountEnvironments() {
  if (!canManageAccountEnvironments()) return;
  await native("accountEnvironments");
  window.dispatchEvent(new Event(changed));
}

// AccountGate unmounts this menu when locked. Keep opaque handles only in this
// local window, and never pass them to the current guest or a remote host.
export function AccountEnvironmentRows() {
  const connection = getClientContext().connection_id;
  return canManageAccountEnvironments() ? <LocalRows key={connection} connection={connection} /> : null;
}

function LocalRows({ connection }) {
  const tr = useTranslation();
  const [rows, setRows] = useState([]);
  const [unavailable, setUnavailable] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const active = useRef(false);
  const generation = useRef(0);
  const current = useCallback(() => active.current && canManageAccountEnvironments() &&
    getClientContext().connection_id === connection, [connection]);
  const opening = useRef(false);
  const refresh = useCallback(async () => {
    if (!current() || opening.current) return;
    const token = ++generation.current;
    setBusy(true);
    try {
      const data = await native("listAccountEnvironments");
      if (current() && generation.current === token) {
        setRows(Array.isArray(data?.environments) ? data.environments : []);
        setUnavailable(!Array.isArray(data?.environments) || data.unavailable > 0);
      }
    } catch {
      if (current() && generation.current === token) {
        setRows([]);
        setUnavailable(true);
      }
    } finally {
      if (current() && generation.current === token) setBusy(false);
    }
  }, [current]);
  useEffect(() => {
    active.current = true;
    void refresh();
    window.addEventListener("focus", refresh);
    window.addEventListener(changed, refresh);
    return () => {
      active.current = false;
      ++generation.current;
      window.removeEventListener("focus", refresh);
      window.removeEventListener(changed, refresh);
    };
  }, [refresh]);
  async function open(row) {
    if (!current() || busy || opening.current) return;
    opening.current = true;
    setBusy(true);
    setError("");
    try {
      if (row) await native("openAccountEnvironment", { id: row.id });
      else await manageAccountEnvironments();
    } catch (e) {
      if (current()) setError(e.message || tr("操作失败"));
    } finally {
      opening.current = false;
      // Never retry a launch. Refresh the handles even on cancellation.
      void refresh();
    }
  }
  return (
    <div className="account-desktop-list" role="group" aria-label={tr("独立账号环境")} aria-busy={busy}>
      {rows.map(row => (
        <button type="button" key={row.id} className="sidebar-link account-environment-row"
          title={row.name} disabled={busy} onClick={() => open(row)}>
          <Monitor size={17} /><bdi className="account-desktop-label">{row.name}</bdi>
        </button>
      ))}
      <button type="button" className="sidebar-link" disabled={busy} onClick={() => open(null)}>
        <Plus size={16} />{tr("独立账号环境")}
      </button>
      {unavailable && <button type="button" className="sidebar-link" disabled={busy} onClick={refresh}>
        <RefreshCw size={15} />{tr("暂时无法读取")} · {tr("重试")}
      </button>}
      {error && <p role="alert" className="desktop-access-note">{error}</p>}
    </div>
  );
}
