import React, { useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { MessagesSquare } from "lucide-react";
import { api, nativeAvailable } from "./api";
import { desktopTitle } from "./account-desktop-state.mjs";
import { getClientContext } from "./client-context.mjs";
import { idleConnection } from "./idle-view.mjs";
import { useTranslation } from "./interface-language.mjs";
import { Modal } from "./modal";
import { boundChatDesktop, confirmedChatTarget, draftLimit, exportLimit, visibleText } from "./desktop-chat-handoff.mjs";
import "./desktop-chat-handoff.css";

function localConnection(context = getClientContext()) {
  const id = idleConnection(context);
  return window === window.top && location.protocol === "http:" && location.hostname === "127.0.0.1" &&
    location.pathname === "/" && ["isolated", "launcher"].includes(window.cageAccountMode) &&
    nativeAvailable() && context.desktop_gateway === true && context.client_platform === "windows" &&
    context.client_only === false && /^[a-f0-9]{64}$/.test(id) ? id : "";
}

function canvasFor(desktop) {
  const pane = document.getElementById("desktop-pane-" + desktop.id);
  return pane?.dataset.focused === "true" && pane.querySelector("canvas");
}

function HandoffDialog({ desktop, connection, canvas, inputStatus, paste, close }) {
  const tr = useTranslation();
  const worker = useRef(null), picker = useRef(null), body = useRef(null), busy = useRef(false);
  const [field, setField] = useState("");
  const [reading, setReading] = useState(false);
  const [labels, setLabels] = useState([]);
  const [draft, setDraft] = useState("");
  const [clipped, setClipped] = useState(false);
  const [approved, setApproved] = useState(false);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState("");
  const unavailable = tr("目标桌面未就绪或已切换，请重新打开。");
  const invalid = tr("请使用不超过 32 MB 的 Claude conversations.json，或直接粘贴对话。");
  const overLimit = draft.length > draftLimit;

  const current = () => Boolean(body.current && canvas && canvas === canvasFor(desktop) &&
    localConnection() === connection && document.visibilityState === "visible" &&
    document.hasFocus() && window.cageWindowFocused !== false &&
    [...document.querySelectorAll('[role="dialog"]')].at(-1)?.contains(body.current));

  useLayoutEffect(() => {
    let live = true;
    const stop = () => { live = false; close(); };
    const blur = () => {
      // The local file chooser can take focus. Never retain consent across a blur.
      if (busy.current) stop();
      else setApproved(false);
    };
    const focus = () => { if (window.cageWindowFocused === false) blur(); };
    const check = async () => {
      const state = await inputStatus();
      if (!live) return;
      if (!current() || !state?.available || !/^[a-f0-9]{32}$/.test(state.context)) setError(unavailable);
      else setField(state.context);
    };
    check().catch(() => { if (live) setError(unavailable); });
    window.addEventListener("blur", blur);
    window.addEventListener("cage-window-focus", focus);
    window.addEventListener("pagehide", stop);
    window.addEventListener("cage-account-locked", stop);
    return () => {
      live = false;
      worker.current?.terminate();
      worker.current = null;
      window.removeEventListener("blur", blur);
      window.removeEventListener("cage-window-focus", focus);
      window.removeEventListener("pagehide", stop);
      window.removeEventListener("cage-account-locked", stop);
    };
  }, []);

  useLayoutEffect(() => {
    if (field && current()) body.current.querySelector("textarea")?.focus();
  }, [field]);

  function chooseFile(event) {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!event.isTrusted || !file || !field || busy.current) return;
    worker.current?.terminate();
    worker.current = null;
    setApproved(false);
    setLabels([]);
    setDraft("");
    setClipped(false);
    setError("");
    if (!/\.json$/i.test(file.name) || !file.size || file.size > exportLimit) {
      setError(invalid);
      return;
    }
    setReading(true);
    const fail = () => {
      worker.current?.terminate();
      worker.current = null;
      setReading(false);
      setError(invalid);
    };
    try {
      const reader = new Worker(new URL("./desktop-chat-handoff-worker.mjs", import.meta.url), { type: "module" });
      worker.current = reader;
      reader.onerror = event => { event.preventDefault(); if (worker.current === reader) fail(); };
      reader.onmessage = ({ data }) => {
        if (worker.current !== reader) return;
        setReading(false);
        if (data.labels) setLabels(data.labels);
        else if (data.chat) {
          setLabels([]);
          setDraft(data.chat.text);
          setClipped(data.chat.clipped);
          reader.terminate();
          worker.current = null;
        } else fail();
      };
      reader.postMessage(file);
    } catch { fail(); }
  }

  const canPaste = approved && field && draft.trim() && !overLimit && !reading && !sending;
  async function submit(event) {
    if (!event.isTrusted || !canPaste || busy.current || !current()) return;
    busy.current = true;
    setSending(true);
    setApproved(false);
    try {
      // Read only local workbench state. Neither the archive nor the draft is
      // part of any request. The existing viewer owns the only paste route.
      const catalog = await api("/desktop-instances");
      if (!current()) throw new Error();
      const [registry, account, context] = await Promise.all([
        api("/claude-accounts"), api("/account"), api("/client/context"),
      ]);
      if (!current() || localConnection(context) !== connection ||
          !confirmedChatTarget(desktop, catalog, registry, account)) throw new Error();
      const state = await inputStatus();
      if (!current() || !state?.available || state.context !== field || !paste(draft, desktop)) throw new Error();
      close();
      // Modal restores its opener on close. Hand the keyboard back only if
      // that same pane and window still have focus after the dialog is gone.
      requestAnimationFrame(() => {
        if (document.hasFocus() && document.activeElement?.closest(".desktop-chat-toolbar") &&
            canvas === canvasFor(desktop) && localConnection() === connection) canvas.focus();
      });
    } catch {
      if (body.current) {
        setDraft("");
        setField("");
        setError(unavailable);
        setSending(false);
      }
    }
  }

  const edit = tr("粘贴或编辑对话，删掉不想分享的内容");
  return createPortal(
    <Modal wide title={tr("接续聊天")} onClose={close} footer={<>
      <button type="button" onClick={close}>{tr("取消")}</button>
      <button type="button" className="primary" disabled={!canPaste} onClick={submit}>
        {sending ? tr("正在粘贴…") : tr("粘贴草稿")}
      </button>
    </>}>
      <div ref={body} className="modal-body desktop-chat-handoff" data-environment-dialog>
        <strong><bdi>{desktopTitle(desktop)}</bdi></strong>
        <p>{tr("先点目标 Desktop 的新聊天输入框，再选择解压后的 conversations.json 或粘贴对话。只粘贴草稿，不迁移云端历史。")}</p>
        <div className="desktop-chat-source">
          <input hidden disabled={!field || reading || sending} ref={picker} type="file" accept=".json,application/json"
            aria-label={tr("选择文件")} onChange={chooseFile} />
          <button type="button" disabled={!field || reading || sending}
            onClick={event => { if (event.isTrusted) picker.current.click(); }}>{tr("打开文件")}</button>
          {reading && <span role="status">{tr("正在读取…")}</span>}
          {labels.length > 0 && <select aria-label={tr("选择对话")} defaultValue="" disabled={reading}
            onChange={event => {
              if (!event.isTrusted || !event.target.value || !worker.current) return;
              setReading(true);
              worker.current.postMessage(Number(event.target.value));
            }}>
            <option value="" disabled>{tr("选择对话")}</option>
            {labels.map((label, i) => <option key={i} value={i}>{i + 1}. {label}</option>)}
          </select>}
        </div>
        {clipped && <p role="status">{tr("只保留了对话末尾，请检查上下文是否完整。")}</p>}
        <textarea aria-label={edit} placeholder={edit} rows={9} value={draft} spellCheck={false} autoComplete="off"
          disabled={!field || reading || sending}
          onChange={event => {
            if (labels.length) {
              worker.current?.terminate();
              worker.current = null;
              setLabels([]);
            }
            setApproved(false);
            setError("");
            setDraft(visibleText(event.target.value));
          }} />
        {(overLimit || error) && <p role="alert" className="account-error">{overLimit ? tr("输入内容过长") : error}</p>}
        <label className="check-line">
          <input type="checkbox" disabled={!draft.trim() || overLimit || sending} checked={approved}
            onChange={event => setApproved(event.isTrusted && event.target.checked)} />
          {tr("我已核对内容和目标输入框")}
          <small>{draft.length} / {draftLimit}</small>
        </label>
      </div>
    </Modal>, document.body,
  );
}

function HandoffButton({ desktop, connection, inputStatus, paste }) {
  const tr = useTranslation();
  const [source, setSource] = useState(null);
  return <>
    <div className="desktop-chat-toolbar">
      <button type="button" className="quiet-button" aria-haspopup="dialog"
        onClick={event => { if (event.isTrusted) setSource({ canvas: canvasFor(desktop) }); }}>
        <MessagesSquare size={15} aria-hidden="true" />{tr("接续聊天")}
      </button>
      <bdi>{desktopTitle(desktop)}</bdi>
    </div>
    {source && <HandoffDialog desktop={desktop} connection={connection} canvas={source.canvas}
      inputStatus={inputStatus} paste={paste} close={() => setSource(null)} />}
  </>;
}

export function DesktopChatHandoff({ desktop, inputStatus, paste, revision }) {
  const connection = localConnection();
  if (!connection || !boundChatDesktop(desktop)) return null;
  const key = [connection, desktop.id, desktop.account_id, desktop.generation, revision].join("/");
  return <HandoffButton key={key} desktop={desktop} connection={connection} inputStatus={inputStatus} paste={paste} />;
}
