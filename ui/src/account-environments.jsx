import React, { useCallback, useEffect, useRef, useState } from "react";
import { Clock, Columns2, FolderOpen, Monitor, Pin, Plus, RefreshCw, X } from "lucide-react";
import { native, nativeAvailable } from "./api";
import { getClientContext } from "./client-context.mjs";
import { accountQueueMonitor, renewAccountRow } from "./account-queue-view.mjs";
import { useAccountPrivacy } from "./account-privacy";
import { accountEnvironmentPrivacy } from "./account-privacy-state.mjs";
import { useTranslation } from "./interface-language.mjs";

const changed = "cage-account-environments-changed";
const managing = "cage-account-environments-managing";
let pickerOpen = false;

export function canManageAccountEnvironments() {
  const context = getClientContext();
  return context.mode === "local" && context.client_platform === "windows" &&
    Boolean(context.connection_id) && window.cageAccountMode === "launcher" && nativeAvailable();
}

export async function manageAccountEnvironments() {
  if (pickerOpen || !canManageAccountEnvironments()) return;
  // The account settings page opens this same dialog. A focus event while
  // Windows is closing it must not invalidate a selection still being checked.
  pickerOpen = true;
  window.dispatchEvent(new Event(managing));
  try { await native("accountEnvironments"); }
  finally {
    pickerOpen = false;
    window.dispatchEvent(new Event(changed));
  }
}

// AccountGate unmounts this menu when locked. Keep opaque handles only in this
// local window, and never pass them to the current guest or a remote host.
export function AccountEnvironmentRows() {
  const connection = getClientContext().connection_id;
  return canManageAccountEnvironments() ? <LocalRows key={connection} connection={connection} /> : null;
}

function QueueStatus({ queue, busy, cancel, caption, redact }) {
  const tr = useTranslation();
  if (queue?.windows) {
    if (!queue.windows.length && !queue.message) return null;
    return <div className="account-queue" role="status">
      <div>{tr("已打开的独立桌面")} · {queue.windows.length}
        {queue.message && <div>{redact(queue.message)}</div>}
      </div>
    </div>;
  }
  if (queue === undefined || queue?.phase === "idle") return null;
  if (!queue) return <p className="desktop-access-note" role="status">{tr("暂时无法读取切换状态")}</p>;
  const labels = {
    starting: tr("正在启动"),
    active: tr("运行中"),
    waiting: tr("等待当前任务结束"),
    review: tr("请回到当前窗口确认"),
    stopping: tr("正在停止"),
    failed: tr("切换失败"),
  };
  return <div className="account-queue" data-phase={queue.phase}>
    <div role="status">
      <strong>{labels[queue.phase]}</strong>
      {queue.active && <div>{tr("当前")} · <bdi>{caption(queue.active)}</bdi></div>}
      {queue.pending && <div>{tr("下一位")} · <bdi>{caption(queue.pending)}</bdi></div>}
      {queue.message && <div>{redact(queue.message)}</div>}
    </div>
    {queue.canCancel && <button type="button" className="text-button" disabled={busy} onClick={cancel}>
      <X size={13} />{tr("取消排队")}
    </button>}
  </div>;
}

function LocalRows({ connection }) {
  const tr = useTranslation();
  const [rows, setRows] = useState([]);
  const [queue, setQueue] = useState();
  const monitor = useRef(null);
  const [unavailable, setUnavailable] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const active = useRef(false);
  const generation = useRef(0);
  const current = useCallback(() => active.current && canManageAccountEnvironments() &&
    getClientContext().connection_id === connection, [connection]);
  const opening = useRef(false);
  const refresh = useCallback(async () => {
    if (!current() || opening.current || pickerOpen) return;
    monitor.current.pause();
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
      if (current() && generation.current === token) {
        setBusy(false);
        void monitor.current.resume();
      }
    }
  }, [current]);
  useEffect(() => {
    active.current = true;
    let parallel = false;
    monitor.current = accountQueueMonitor({
      current, read: () => native("accountQueueStatus"),
      publish: snapshot => {
        parallel = Array.isArray(snapshot?.windows);
        setQueue(snapshot);
      },
    });
    // Focus precedes click on an inactive launcher. Do not invalidate the
    // current handles or disable that first click just to poll live windows.
    const onFocus = () => {
      if (opening.current || pickerOpen || !current()) return;
      if (parallel) void monitor.current.resume();
      else void refresh();
    };
    const pauseForPicker = () => {
      ++generation.current;
      monitor.current.pause();
      setBusy(true);
    };
    if (pickerOpen) pauseForPicker();
    else void refresh();
    window.addEventListener(managing, pauseForPicker);
    window.addEventListener("focus", onFocus);
    window.addEventListener(changed, refresh);
    return () => {
      active.current = false;
      monitor.current.pause();
      ++generation.current;
      window.removeEventListener(managing, pauseForPicker);
      window.removeEventListener("focus", onFocus);
      window.removeEventListener(changed, refresh);
    };
  }, [current, refresh]);
  async function act(action, row) {
    if (!current() || busy || opening.current || pickerOpen) return;
    opening.current = true;
    monitor.current.pause();
    const token = generation.current;
    let snapshot;
    setBusy(true);
    setError("");
    try {
      if (action === "cancel") snapshot = await native("cancelAccountQueue");
      else if (action === "open" || action === "keep") {
        const reply = action === "open"
          ? await native("openAccountEnvironment", { id: row.id })
          : await native("setAccountKeepRunning", { id: row.id, enabled: !windows.get(row.id).keepRunning });
        const renewal = renewAccountRow(rows, row.id, reply);
        if (renewal && current() && token === generation.current) {
          setRows(renewal.rows);
          snapshot = renewal.status;
        }
      }
      else if (action === "share") await native("shareAccountProject");
      else if (action === "tile") await native("tileAccountWindows");
      else await manageAccountEnvironments();
    } catch (e) {
      if (current()) setError(e.message || tr("操作失败"));
    } finally {
      opening.current = false;
      // A hot switch returns fresh handles and current status together.
      // For cold launches, errors and older hosts re-list once, never re-launch.
      if (current() && token === generation.current && (snapshot || action === "cancel")) {
        setBusy(false);
        void monitor.current.resume(snapshot);
      } else void refresh();
    }
  }
  const { caption, redact } = accountEnvironmentPrivacy(rows, queue, useAccountPrivacy(), tr);
  const windows = new Map(queue?.windows?.map(win => [win.id, win]));
  const available = rows.filter(row => windows.get(row.id)?.phase === "active").length;
  return (
    <div className="account-desktop-list" role="group" aria-label={tr("独立账号环境")} aria-busy={busy}>
      <QueueStatus queue={queue} caption={caption} redact={redact} busy={busy} cancel={() => act("cancel")} />
      {rows.map(row => {
        const name = caption(row.name);
        const win = windows.get(row.id);
        const active = win?.phase === "active";
        return (
          <div key={row.key ?? row.id} className="account-desktop-row">
            <button type="button" className="sidebar-link account-environment-row"
              title={name} disabled={busy || win?.phase === "stopping" || Boolean(queue?.pending && row.name !== queue.active)}
              onClick={() => act("open", row)}>
              {row.name === queue?.pending || win?.phase === "starting" || win?.phase === "stopping" ? <Clock size={17} /> : <Monitor size={17} />}
              <bdi className="account-desktop-label">{name}</bdi>
              {(row.name === queue?.active || active) && <span className="account-desktop-status" aria-hidden="true">●</span>}
            </button>
            {active && typeof win.keepRunning === "boolean" && (
              <button type="button" className="icon-button" aria-pressed={win.keepRunning}
                title={win.keepRunning ? tr("恢复自动停机") : tr("保持运行")}
                aria-label={tr("保持运行") + " · " + name} disabled={busy}
                onClick={() => act("keep", row)}>
                <Pin size={15} fill={win.keepRunning ? "currentColor" : "none"} />
              </button>
            )}
          </div>
        );
      })}
      {available >= 2 && <button type="button" className="sidebar-link" disabled={busy} onClick={() => act("tile")}>
        <Columns2 size={16} />{tr("并排显示")}
      </button>}
      {available >= 1 && <button type="button" className="sidebar-link" disabled={busy} onClick={() => act("share")}>
        <FolderOpen size={16} />{tr("共享本机项目")}
      </button>}
      <button type="button" className="sidebar-link" disabled={busy || Boolean(queue?.pending)} onClick={() => act("manage")}>
        <Plus size={16} />{tr("独立账号环境")}
      </button>
      {unavailable && <button type="button" className="sidebar-link" disabled={busy} onClick={refresh}>
        <RefreshCw size={15} />{tr("暂时无法读取")} · {tr("重试")}
      </button>}
      {error && <p role="alert" className="desktop-access-note">{redact(error)}</p>}
    </div>
  );
}
