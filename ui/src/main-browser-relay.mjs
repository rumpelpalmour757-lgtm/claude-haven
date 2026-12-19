// This wire carries only a browsing intent; never a login tab, request body,
// cookies or the ID of a tab in a different workbench.
const verbs = new Set(["focus", "new", "private", "claude", "link"]);
export function browserIntent(url, incognito) {
  if (url == null || url === "") return { mode: incognito ? "private" : "new" };
  if (url === "https://claude.ai/" && !incognito) return { mode:"claude" };
  if (incognito || typeof url !== "string" || url.length > 2048 ||
      !/^https:\/\//i.test(url) || /[^!-~]|[\\?#%@]/.test(url)) return null;
  try {
    const parsed = new URL(url);
    if (parsed.href.includes("%") || parsed.href.length > 2048 || parsed.protocol !== "https:" || parsed.username || parsed.password || parsed.port ||
        parsed.hostname === "login.tailscale.com" || !/^(?:[a-z0-9-]+\.)+[a-z][a-z0-9-]*$/.test(parsed.hostname) || /\.(?:local|localhost|internal|lan|home|arpa|\d+)$|\.$/i.test(parsed.hostname) ||
        /auth|callback|login|signin|token|session|activate|verify|secret|password|magic-link|\/sso/i.test(parsed.pathname)) return null;
    return {mode:"link", url:parsed.href};
  } catch { return null; }
}

export function validBrowserCommand(detail, connection) {
  return Boolean(detail && connection && /^[a-f0-9]{64}$/.test(connection) && detail.connection === connection &&
    typeof detail.id === "string" && /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i.test(detail.id) &&
    verbs.has(detail.mode) && (detail.mode === "link" ? browserIntent(detail.url, false)?.mode === "link" : !detail.url));
}

export function browserDispatch({ context, view, reply, time = Date.now }) {
  const seen = new Set();
  let pending = null, disposed = false, running = false, revision = 0;
  function eligible(connection) {
    return !disposed && connection && context() === connection && !view().blocked;
  }
  async function show(command) {
    const ui = view();
    if (command.mode === "focus") return Boolean(await ui.focus());
    const url = command.mode === "link" ? command.url : command.mode === "claude" ? "https://claude.ai/" : undefined;
    return Boolean((await ui.open(url, command.mode === "private"))?.id);
  }
  function invalidate() { revision++; pending = null; }
  async function resume() {
    const plan = pending;
    if (!plan) return;
    const {status, tabsReady} = view();
    if (!eligible(plan.connection) || time() >= plan.until ||
        (status?.job?.id && status.job.id !== plan.job && status.job.id !== plan.previous)) return invalidate();
    if (status?.job?.id !== plan.job) return;
    if (status.job.error || status.job.canceled) return invalidate();
    if (status.job.running || !status.vm_running || !status.ready || !tabsReady) return;
    pending = null;
    try { await show(plan); } catch { /* The normal browser action reports errors. */ }
  }
  async function command(detail) {
    const connection = context();
    if (!validBrowserCommand(detail, connection) || seen.has(detail.id)) return;
    seen.add(detail.id);
    if (seen.size > 128) seen.delete(seen.values().next().value);
    if (pending && time() >= pending.until) invalidate();
    let state = "unavailable";
    if (eligible(connection) && !running && !pending) {
      running = true;
      try {
        const ui = view();
        if (ui.status?.ready && ui.status.vm_running && !ui.status.job?.running) {
          if (ui.tabsReady && await show(detail)) state = "opened";
        } else if (detail.mode !== "link" && ui.canStart && !ui.status?.vm_running && !ui.status?.job?.running) {
          // Only a fixed shortcut can start the configured main VM. Never
          // retain a URL across a lock, startup delay or connection change.
          const epoch = revision, until = time() + 180000;
          const mode = detail.mode, previous = ui.status.job?.id;
          const job = await ui.start();
          if (epoch === revision && time() < until && job?.id && !job.error && !job.canceled && eligible(connection)) {
            pending = {connection, mode, job:job.id, previous, until};
            state = "opened";
            await resume();
          }
        }
      } catch { state = "unavailable"; }
      finally { running = false; }
    }
    if (!disposed && context() === connection) await reply({requestId:detail.id,state});
  }
  return {command, resume, invalidate, dispose() { disposed = true; invalidate(); }};
}
