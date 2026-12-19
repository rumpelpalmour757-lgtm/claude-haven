import { reportDiagnostic } from "./diagnostics.mjs";
import { httpErrorMessage, connectionErrorMessage, operationName, nativeFailureMessage, errorText, localizeFailure } from "./error-message.mjs";
import { assertConnection, connectionHeaders, getClientContext, isProjectSharesPath } from "./client-context.mjs";
import { getActiveAccountSession } from "./account-lock.mjs";
import { installAgentNativeConsumer } from "./agent-native.js";
import { translate } from "./message-catalog.mjs";

function captureAccountEventMeta(connection, source, path) {
  const snap = getActiveAccountSession();
  const hasSessionSnapshot = Boolean(snap && (!snap.connectionId || snap.connectionId === connection));
  return {
    connectionId: connection,
    source,
    path,
    hasSessionSnapshot,
    owner: snap?.owner,
    epoch: hasSessionSnapshot ? snap.epoch : undefined,
    generation: hasSessionSnapshot ? snap.generation : undefined,
    binding: hasSessionSnapshot ? snap.binding : undefined,
  };
}

function accountRequestCurrent(meta) {
  if (meta.connectionId !== getClientContext().connection_id) return false;
  const live = getActiveAccountSession();
  if (!meta.hasSessionSnapshot) return !live;
  return Boolean(live && meta.owner === live.owner && meta.generation === live.generation && meta.binding === live.binding &&
    (!live.connectionId || live.connectionId === meta.connectionId));
}

function dispatchAccountEvent(name, meta, extra = {}) {
  if (!accountRequestCurrent(meta)) return;
  if (typeof window !== "undefined" && typeof window.dispatchEvent === "function") {
    const detail = { ...meta, ...extra };
    const event = typeof CustomEvent === "function"
      ? new CustomEvent(name, { detail })
      : Object.assign(new Event(name), { detail });
    window.dispatchEvent(event);
  }
}

let sessionRenewal;
class WorkbenchUnreachable extends Error {}
async function responseError(response, path, method = "GET") {
  const body = await response.text();
  const error = new Error(
    httpErrorMessage(path, response.status, body, response.headers.get("Content-Type") || "", method, translate),
  );
  error.status = response.status;
  // Plugin page calls answer with a JSON-RPC error code and message.
  try {
    const value = JSON.parse(body);
    if (Number.isInteger(value?.code)) { error.code = value.code; error.detail = typeof value.message === "string" ? value.message : ""; }
  } catch { /* Most errors are plain text. */ }
  error.recovery = response.headers.get("X-Cage-Recovery") || "";
  return error;
}
async function renewSession(meta) {
  // Do not exchange a ticket, share a renewal, or retry a rejected mutation
  // across an account change, including a re-login on the same connection.
  if (!accountRequestCurrent(meta)) return false;
  if (!sessionRenewal || !accountRequestCurrent(sessionRenewal.meta)) {
    const result = (async () => {
      const { url } = await native("refreshSession");
      if (!accountRequestCurrent(meta)) return false;
      const entry = new URL(url);
      if (entry.origin !== location.origin) {
        await native("reconnect");
        throw new Error(translate("工作台地址已更新，连接恢复后请重试刚才的操作。"));
      }
      const response = await fetch("/api/session", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ token: entry.hash.slice(1) }),
      });
      if (!response.ok) throw await responseError(response, "/session");
      return true;
    })().finally(() => {
      if (sessionRenewal?.result === result) sessionRenewal = null;
    });
    sessionRenewal = { result, meta };
  }
  return sessionRenewal.result;
}
export async function api(path, body, method, headers = {}, { signal } = {}) {
  const connection = getClientContext().connection_id;
  const eventMeta = captureAccountEventMeta(connection, "api", path);
  const options = {
    method: method || (body === undefined ? "GET" : "POST"),
    headers: { ...connectionHeaders(path), ...(body === undefined ? {} : { "Content-Type": "application/json" }), ...headers },
    body: body === undefined ? undefined : JSON.stringify(body),
    signal,
  };
  const send = async () => {
    try { return await fetch("/api" + path, options); }
    catch (error) {
      if (signal?.aborted) throw signal.reason;
      reportDiagnostic("frontend", error);
      const message = connectionErrorMessage(path, options.method, translate);
      if (error instanceof TypeError) throw new WorkbenchUnreachable(message, { cause: error });
      throw new Error(message, { cause: error });
    }
  };
  let response = await send();
  // Authentication fails before a handler runs, so retrying this rejected
  // request once does not repeat an accepted mutation.
  if (response.status === 401 && path !== "/session" && nativeAvailable() && accountRequestCurrent(eventMeta)) {
    let renewed;
    try {
      renewed = await renewSession(eventMeta);
    } catch (renewError) {
      if (signal?.aborted) throw signal.reason;
      if (!renewError.status) renewError.status = 401;
      renewError.sessionExpired = true;
      dispatchAccountEvent("cage-session-expired", eventMeta, { message: renewError.message });
      throw renewError;
    }
    if (signal?.aborted) throw signal.reason;
    if (renewed && accountRequestCurrent(eventMeta)) response = await send();
  }
  if (response.status === 401 && path !== "/session") {
    const error = await responseError(response, path, options.method);
    error.sessionExpired = true;
    dispatchAccountEvent("cage-session-expired", eventMeta, { message: error.message });
    throw error;
  }
  if (response.status === 423 && !path.startsWith("/client/") && path !== "/account") {
    dispatchAccountEvent("cage-account-locked", eventMeta);
  }
  if (!response.ok) throw await responseError(response, path, options.method);
  let value;
  try { value = await response.json(); }
  catch (error) {
    if (signal?.aborted) throw signal.reason;
    reportDiagnostic("frontend", error);
    throw new Error(localizeFailure(translate, errorText.invalidResponse, operationName(path, options.method)), { cause: error });
  }
  if (path !== "/session" && !path.startsWith("/agent/native") && (!path.startsWith("/client/") || isProjectSharesPath(path))) assertConnection(connection);
  return value;
}
export async function uploadFile(path, file, { signal, onProgress } = {}) {
  const headers = connectionHeaders(path);
  const connection = getClientContext().connection_id;
  const eventMeta = captureAccountEventMeta(connection, "upload", path);
  const send = () => new Promise((resolve, reject) => {
    if (signal?.aborted) { reject(new DOMException(translate("上传已取消"), "AbortError")); return; }
    const request = new XMLHttpRequest();
    const abort = () => request.abort();
    const cleanup = () => signal?.removeEventListener("abort", abort);
    request.open("POST", "/api" + path);
    request.setRequestHeader("Content-Type", "application/octet-stream");
    for (const [name, value] of Object.entries(headers)) request.setRequestHeader(name, value);
    request.upload.onprogress = event => onProgress?.(event.loaded, event.total || file.size);
    request.onerror = () => { cleanup(); reject(new Error(translate("上传文件失败：与 Cage 后台的连接中断。请恢复连接后核对目标是否已收到文件，再重新选择文件。"))); };
    request.onabort = () => { cleanup(); reject(new DOMException(translate("上传已取消"), "AbortError")); };
    request.onload = () => {
      cleanup();
      if (request.status === 423 && !path.startsWith("/client/")) {
        dispatchAccountEvent("cage-account-locked", eventMeta);
      }
      if (request.status !== 200) {
        const error = new Error(httpErrorMessage(path, request.status, request.responseText, request.getResponseHeader("Content-Type") || "", "POST", translate));
        error.status = request.status; reject(error); return;
      }
      try { assertConnection(connection); }
      catch (error) { reject(error); return; }
      try { resolve(JSON.parse(request.responseText)); }
      catch { reject(new Error(translate("上传文件后未收到有效确认。请先核对目标是否已收到文件，避免重复上传；仍失败时导出诊断包。"))); }
    };
    signal?.addEventListener("abort", abort, { once: true });
    request.send(file);
  });
  try { return await send(); }
  catch (error) {
    if (error.status !== 401 || signal?.aborted || !accountRequestCurrent(eventMeta)) throw error;
    if (!nativeAvailable()) {
      error.sessionExpired = true;
      dispatchAccountEvent("cage-session-expired", eventMeta, { message: error.message });
      throw error;
    }
    let renewed;
    try {
      renewed = await renewSession(eventMeta);
    } catch (renewError) {
      if (signal?.aborted) throw signal.reason;
      if (!renewError.status) renewError.status = 401;
      renewError.sessionExpired = true;
      dispatchAccountEvent("cage-session-expired", eventMeta, { message: renewError.message });
      throw renewError;
    }
    if (signal?.aborted) throw signal.reason;
    if (!renewed || !accountRequestCurrent(eventMeta)) throw error;
    try {
      return await send();
    } catch (retryError) {
      if (retryError.status === 401 && !signal?.aborted) {
        retryError.sessionExpired = true;
        dispatchAccountEvent("cage-session-expired", eventMeta, { message: retryError.message });
      }
      throw retryError;
    }
  }
}
const nativeBridge = () =>
  window.cageNativeBridge || window.webkit?.messageHandlers?.cage;
export const nativeAvailable = () => Boolean(nativeBridge());
const lostLocalView = (context) =>
  context.desktop_gateway && context.mode === "local" &&
  context.connection?.state === "failed" && context.connection.error_code === "connection_lost";

async function suspendBeforeQuit(context) {
  if (context.mode !== "local" || context.client_only || lostLocalView(context)) return;
  try {
    await api("/account/suspend", {});
  } catch (error) {
    if (error.status === 423) return;
    // The first request after CLI shutdown can fail before the next context poll.
    if (context.desktop_gateway && [409, 502].includes(error.status)) {
      const latest = await api("/client/context");
      if (latest.connection_id === context.connection_id && lostLocalView(latest)) return;
    }
    throw error;
  }
}
export async function native(action, extra = {}) {
  const context = getClientContext();
  const connection = context.connection_id;
  if (action === "quitNow") {
    try { await suspendBeforeQuit(context); }
    catch (error) { if (!(error instanceof WorkbenchUnreachable)) throw error; }
    assertConnection(connection);
  }
  try {
    const result = await nativeBridge().postMessage({ action, ...extra, connection_id: connection });
    assertConnection(connection);
    return result;
  }
  catch (error) {
    // Bridge failures may echo request details. Never record or display a secret.
    if (action === "clipboardWrite" && extra.sensitive) throw new Error(translate("无法写入本机剪贴板"));
    reportDiagnostic("frontend", error);
    const original = error?.message || String(error);
    const message = nativeFailureMessage(action, original, translate);
    if (message === original) throw error;
    throw new Error(message, { cause: error });
  }
}
export const readClipboard = () =>
  nativeAvailable() ? native("clipboardRead", { explicit: true }) : navigator.clipboard.readText();
export const writeClipboard = (text) =>
  nativeAvailable()
    ? native("clipboardWrite", { text })
    : navigator.clipboard.writeText(text);
// Sensitive secrets must use the native shell's protected clipboard handler
// (excluded from OS clipboard history and cloud sync, cleared after timeout).
// Pure-web sessions must never silently fall back to navigator.clipboard.
export async function writeSensitiveClipboard(text) {
  if (!nativeAvailable()) throw new Error(translate("无法写入本机剪贴板"));
  if (await native("clipboardWrite", { text, sensitive: true }) !== true)
    throw new Error(translate("无法写入本机剪贴板"));
}
export function normalizeURL(text) {
  const value = text.trim();
  if (!value || value === "about:blank") return "about:blank";
  if (/^https?:\/\//i.test(value)) return new URL(value).href;
  if (/^[a-z][a-z\d+.-]*:/i.test(value) && !/^localhost:\d+/i.test(value))
    throw new Error(translate("地址仅支持 http 或 https"));
  if (
    !/\s/.test(value) &&
    (value.includes(".") || /^localhost(?::\d+)?(?:\/|$)/i.test(value))
  )
    return new URL(
      (/^localhost|^127\./.test(value) ? "http://" : "https://") + value,
    ).href;
  return "https://www.google.com/search?q=" + encodeURIComponent(value);
}

installAgentNativeConsumer({ api, native, nativeAvailable, getContext: getClientContext });
