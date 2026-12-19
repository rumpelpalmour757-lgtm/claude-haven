// Do not store queue data in preferences or expose it to the guest. The native
// launcher owns the queue and remains authoritative even when WebView sleeps.
const phases = new Set(["idle", "starting", "active", "waiting", "review", "stopping", "failed"]);

export function accountQueueView(value) {
  if (!phases.has(value?.phase)) return null;
  const text = (field) => typeof value[field] === "string" ? value[field] : "";
  if (Array.isArray(value.windows)) {
    const seen = new Set();
    const windows = [];
    for (const item of value.windows) {
      if (!item || !["starting", "active", "stopping"].includes(item.phase) ||
          typeof item.id !== "string" || !item.id || seen.has(item.id)) continue;
      seen.add(item.id);
      windows.push({id: item.id, phase: item.phase});
    }
    return {phase: value.phase, message: text("message"), windows};
  }
  const pending = text("pending");
  return {
    phase: value.phase,
    active: text("active"),
    pending,
    message: text("message"),
    canCancel: Boolean(pending) && value.canCancel === true,
  };
}

// Pause before any mutation. An older status response must never undo a
// cancellation, resurrect a previous connection or start another polling loop.
export function accountQueueMonitor({ read, current, publish, schedule = setTimeout, clear = clearTimeout }) {
  let timer, revision = 0;
  function pause() {
    ++revision;
    clear(timer);
  }
  async function poll(token) {
    if (token !== revision || !current()) return;
    let snapshot;
    try { snapshot = await read(); }
    catch { snapshot = null; }
    update(snapshot, token);
  }
  function update(snapshot, token) {
    if (token !== revision || !current()) return;
    publish(accountQueueView(snapshot));
    timer = schedule(() => poll(token), 2000);
  }
  function resume(snapshot) {
    pause();
    if (snapshot === undefined) return poll(revision);
    update(snapshot, revision);
  }
  return { pause, resume };
}
