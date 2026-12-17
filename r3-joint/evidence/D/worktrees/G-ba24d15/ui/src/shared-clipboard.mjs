export async function copyGuestText({ request, sendCopy, valid }) {
  const before = await request({ phase: "prepare" });
  if (!valid() || typeof before.revision !== "number" || typeof before.session !== "string") throw new Error("复制窗口已变化，请重新选择文本。");
  await sendCopy();
  if (!valid()) throw new Error("复制窗口已变化，请重新选择文本。");
  const result = await request({ phase: "read", revision: before.revision, session: before.session });
  if (!valid() || result.session !== before.session || result.revision === before.revision || typeof result.text !== "string") {
    throw new Error("未收到新的选中文本，请重新选择后复制。");
  }
  return { text: result.text };
}

// A guest whose clipboard service keeps failing, for example while its
// components wait for an update, must not be hit every 1.5 seconds.
export const clipboardReconnectDelay = failures => Math.min(1500 * 2 ** Math.max(0, failures), 30000);

// Guest copies may arrive while the canvas is hidden. Only a user paste can
// read or forward host content. A session announcement is never a paste.
export function shareClipboard({ connect, native, onStatus, setActive, schedule = setTimeout, isVisible = () => true }) {
  let socket, retry, disposed = false, generation = 0, guestReady = false, guestSession, failures = 0;
  let visible = Boolean(isVisible());
  let polling, writes = Promise.resolve(), lastPayload = "", serial = 0, errorShown = false, acknowledgedRevision;
  // A host copy that was read but never reached the guest. The native side
  // may already count it as seen, so the next read asks for it in full.
  let undelivered = false;
  let sessionGeneration = 0;
  let sessionController = new AbortController();
  const acknowledgements = new Map();
  const fileReferences = new Map();
  const retainFiles = value => {
    const id = value?.files;
    if (typeof id !== "string") return () => {};
    fileReferences.set(id, (fileReferences.get(id) || 0) + 1);
    return () => {
      const remaining = fileReferences.get(id) - 1;
      if (remaining) { fileReferences.set(id, remaining); return; }
      fileReferences.delete(id);
      void native("clipboardSyncRelease", { files: id }).catch(() => {});
    };
  };
  const disconnected = () => new Error("剪贴板连接已变化，请确认客机已连接后重新粘贴。");
  const invalidateSession = () => {
    generation++; sessionGeneration++;
    sessionController.abort(); sessionController = new AbortController();
    guestReady = false; acknowledgedRevision = undefined; lastPayload = "";
    polling = undefined; writes = Promise.resolve();
    for (const pending of acknowledgements.values()) pending.reject();
    acknowledgements.clear();
    setActive(false);
    void native("clipboardSyncCancel").catch(() => {});
  };
  const requireSession = (signal, valid) => {
    if (disposed || signal.aborted || !visible || !valid() || !guestReady || socket?.readyState !== 1) throw disconnected();
  };
  const waitForSession = (work, signal) => new Promise((resolve, reject) => {
    const abort = () => { signal.removeEventListener("abort", abort); reject(disconnected()); };
    Promise.resolve(work).then(resolve, reject).finally(() => signal.removeEventListener("abort", abort));
    if (signal.aborted) abort();
    else signal.addEventListener("abort", abort, { once: true });
  });
  const warn = () => { if (!disposed && !errorShown) { errorShown = true; onStatus("剪贴板共享暂未完成。请检查文件和大小；若格式无法安全清理，可在设置→通用中明确允许原样传递，元数据可能保留。"); } };
  const send = (connection, content) => new Promise((resolve, reject) => {
    const id = ++serial;
    const timeout = setTimeout(() => { acknowledgements.delete(id); reject(new Error("Clipboard acknowledgement timed out")); }, 8000);
    acknowledgements.set(id, { resolve: () => { clearTimeout(timeout); resolve(); }, reject: () => { clearTimeout(timeout); reject(new Error("Clipboard disconnected")); } });
    try { connection.send(JSON.stringify({ ...content, serial: id })); }
    catch { acknowledgements.get(id)?.reject(); acknowledgements.delete(id); }
  });
  const payload = value => typeof value.text === "string" ? { text: value.text }
    : typeof value.png === "string" ? { png: value.png }
      : typeof value.files === "string" ? { files: value.files } : null;
  const readHost = async (initial, valid) => {
    const currentSocket = socket, currentGeneration = generation, session = sessionGeneration;
    const stale = () => disposed || !guestReady || socket !== currentSocket || currentGeneration !== generation;
    let releaseFiles = () => {};
    const protectedCopy = new Error("此剪贴板内容仅供本机使用，未粘贴到当前环境。");
    try {
      if (initial) {
        // The guest starts reporting copies only after the first message.
        // A neutral handshake avoids seeding it with a pre-existing host copy.
        await send(currentSocket, { text: "" });
        if (disposed || socket !== currentSocket || session !== sessionGeneration) return;
        setActive(true);
        errorShown = false;
        failures = 0;
        return;
      }
      const current = await native("clipboardRevision");
      if (stale() || !visible || !valid()) return;
      if (typeof current !== "number") throw new Error("Clipboard revision unavailable");
      if (current === acknowledgedRevision) return;
      const whole = undelivered || acknowledgedRevision === undefined;
      const value = await native("clipboardSyncRead", { explicit: true, initial: whole });
      releaseFiles = retainFiles(value);
      if (value?.sensitive === true) throw protectedCopy;
      if (value?.files_pending === true || (whole && value?.unchanged === true)) {
        throw new Error("Clipboard content unavailable");
      }
      const finalRevision = await native("clipboardRevision");
      if (stale() || !visible || !valid() || value?.revision !== finalRevision) {
        undelivered = true;
        return;
      }
      if (!value?.unchanged) {
        const content = payload(value);
        if (!content) throw new Error("Clipboard content unavailable");
        const encoded = JSON.stringify(content);
        if (encoded !== lastPayload) await send(currentSocket, content);
        if (stale()) return;
        lastPayload = encoded;
      }
      acknowledgedRevision = value.revision;
      undelivered = false;
      errorShown = false;
      failures = 0;
    } catch (error) {
      if (disposed || socket !== currentSocket || session !== sessionGeneration) return;
      if (error === protectedCopy) {
        // Keep sharing active so the next paste cannot bypass this guard.
        acknowledgedRevision = undefined;
        lastPayload = "";
        undelivered = true;
        throw protectedCopy;
      }
      warn();
      setActive(false);
      lastPayload = ""; undelivered = true;
      currentSocket.close();
      throw new Error("Clipboard synchronization failed");
    } finally { releaseFiles(); }
  };
  const transfer = (initial, valid) => {
    if (!polling) {
      const current = readHost(initial, valid).finally(() => { if (polling === current) polling = undefined; });
      polling = current;
    }
    return polling;
  };
  const receive = (value) => {
    if (value.hello) {
      const hello = value.hello;
      const supported = hello.version === 1 && ["linux", "windows", "darwin"].includes(hello.os) &&
        typeof hello.session === "string" && hello.session.length > 0 &&
        ["text", "png", "files"].every(format => hello.formats?.includes(format));
      const previouslyReady = guestReady;
      const guestSessionChanged = guestSession !== hello.session;
      if (previouslyReady && (guestSessionChanged || !supported || !hello.available)) invalidateSession();
      guestSession = hello.session;
      guestReady = supported && hello.available === true;
      if (!guestReady) setActive(false);
      if (guestReady && (!previouslyReady || guestSessionChanged)) void transfer(true).catch(warn);
      return;
    }
    if (value.ack) {
      acknowledgements.get(value.ack)?.resolve(); acknowledgements.delete(value.ack); return;
    }
    if (value.error) { warn(); socket?.close(); return; }
    const content = payload(value), sequence = ++generation, currentSocket = socket, session = sessionGeneration;
    if (!content) return;
    const releaseFiles = retainFiles(content);
    // Capture the revision at arrival, before waiting for other native writes.
    // The native compare-and-set prevents overwriting a newer local copy.
    const expected = native("clipboardRevision").catch(() => undefined);
    writes = writes.then(async () => {
      if (disposed || !guestReady || socket !== currentSocket || sequence !== generation) return;
      const revision = await expected;
      if (disposed || !guestReady || socket !== currentSocket || sequence !== generation) return;
      if (typeof revision !== "number") throw new Error("Clipboard revision unavailable");
      if (revision === acknowledgedRevision && JSON.stringify(content) === lastPayload) return;
      const result = await native("clipboardSyncWrite", { ...content, revision });
      if (disposed || socket !== currentSocket || session !== sessionGeneration || result.superseded) return;
      acknowledgedRevision = result.revision;
      lastPayload = JSON.stringify(content);
      onStatus(content.files ? "文件已复制到本机，可在本机粘贴" : "已复制到本机");
    }).catch(() => {
      if (session === sessionGeneration) warn();
    }).finally(releaseFiles);
  };
  const open = () => {
    if (disposed) return;
    lastPayload = ""; guestReady = false;
    socket = connect();
    const connection = socket;
    socket.onmessage = event => {
      if (disposed || socket !== connection) return;
      try { receive(JSON.parse(event.data)); } catch { /* Invalid transport data is not a clipboard change. */ }
    };
    socket.onclose = () => {
      if (disposed || socket !== connection) return;
      invalidateSession();
      retry = schedule(open, clipboardReconnectDelay(failures++));
    };
    socket.onerror = () => { /* onclose owns reconnects. */ };
  };
  open();
  return { setVisible(next) {
    visible = Boolean(next);
  }, async sync(valid = () => true) {
    const signal = sessionController.signal;
    for (;;) {
      requireSession(signal, valid);
      await waitForSession(transfer(false, valid), signal);
      const pendingWrites = writes;
      await waitForSession(pendingWrites, signal);
      const sequence = generation;
      const current = await waitForSession(native("clipboardRevision"), signal);
      requireSession(signal, valid);
      if (typeof current !== "number") throw new Error("无法确认当前剪贴板版本，请重新粘贴。");
      if (current === acknowledgedRevision && sequence === generation && pendingWrites === writes) return;
    }
  }, dispose() {
    disposed = true; invalidateSession(); clearTimeout(retry);
    socket?.close();
  } };
}
