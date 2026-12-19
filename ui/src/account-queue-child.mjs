import { canIdleView, idleConnection } from "./idle-view.mjs";

export function managedAccountWindow(win, nativeAvailable) {
  return win === win.top && win.location.protocol === "http:" && win.location.hostname === "127.0.0.1" &&
    win.location.pathname === "/" && win.cageAccountMode === "isolated" &&
    win.cageAccountQueueManaged === true && nativeAvailable();
}

function generation(context) {
  const id = idleConnection(context);
  return context?.desktop_gateway === true && context.client_platform === "windows" &&
    context.client_only === false && typeof id === "string" && /^[a-f0-9]{64}$/.test(id) ? id : "";
}

function unlocked(account) {
  return account?.exists === true && account.unlocked === true && !account.require_authentication;
}

// A Desktop-only login can have a signed-out CLI. Only Desktop's own login
// state and its unique, matching owner permit reopening its existing viewer.
function boundDesktop(profile, catalog) {
  if (catalog?.single_desktop !== true || catalog.legacy_conflict || catalog.supported !== true ||
      catalog.instances?.length !== 1 || catalog.accounts?.length !== 1 ||
      catalog.accounts[0]?.id !== profile?.id || profile?.desktop_status !== "ready") return;
  const entry = catalog.instances[0];
  if (entry?.account_bound === true && entry.account_id === profile.id &&
      entry.id === profile.desktop_instance_id && !entry.browser_only &&
      (entry.id === "default" || /^[a-f0-9]{24}$/.test(entry.id))) return entry;
}

function canStart(status) {
  return status?.single_desktop === true && status.standard_desktops === false &&
    status.local_vm_storage === true && typeof status.vm_running === "boolean" &&
    status.job?.running === false && !status.job.error && !status.job.canceled &&
    !status.storage_missing && !status.storage_recovery?.required && !status.guest_system_error &&
    !status.abandoned_environment && !status.environment_update_required && !status.environment_update_error;
}

function readyProfile(registry) {
  if (registry?.isolated !== true || registry.single_desktop !== true ||
      registry.legacy_conflict || registry.accounts?.length !== 1) return;
  const profile = registry.accounts[0];
  if (profile?.id && (profile.desktop_instance_id ? profile.desktop_status : profile.status) === "ready") return profile;
}

function localFolder(path) {
  return typeof path === "string" && /^[a-z]:\\/i.test(path) &&
    path.slice(3).split("\\").every(part => part && !/[. ]$|[\x00-\x1f<>:"/|?*]/.test(part));
}

const unknown = { state: "unknown" };
const busy = { state: "busy" };
const setup = { state: "setup" };
const active = { state: "active" };

// The ticket never crosses the native bridge. A user action, lock, new
// connection or another probe invalidates the old decision, including review.
export function createAccountQueueChild({ context, account, view, request, reply, hasDialog, freeze, now = Date.now }) {
  const connection = generation(context());
  const seen = new Set();
  let previous, pending, inFlight, opening = false, stopping = false, stopped = false;
  let revision = 0, disposed = false, activated = false, lastInput = -Infinity;
  const current = () => !disposed && connection && generation(context()) === connection;
  const valid = token => current() && revision === token && unlocked(account());
  const invalidate = () => { revision++; previous = pending = null; };
  // Make input between two polls visible to the native idle timer.
  const activity = () => { lastInput = now(); invalidate(); };
  const blocked = () => !view() || view().activity.blocked || hasDialog();
  const quiet = () => {
    const ui = view();
    if (now() - lastInput < 6000 || blocked() || ui.status?.job?.running !== false || ui.fault || ui.starting || opening) return false;
    if (ui.status.vm_running === false) {
      // The browser snapshot may still contain an outstanding download even
      // when the last status sample already reports the VM as off.
      return [ui.activity.browser, ui.activity.desktopFiles].every(files => !files?.uploads?.length &&
        !files?.downloads?.some(d => !["saved", "failed", "canceled"].includes(d?.state)));
    }
    return canIdleView({ ...ui.activity, status: ui.status, context: context(), unlocked: unlocked(account()) });
  };

  async function verify(token) {
    if (!valid(token) || generation(await request("/client/context")) !== connection || !valid(token)) return false;
    const fresh = await request("/account");
    return valid(token) && unlocked(fresh) && Boolean(fresh.device_binding) && fresh.device_binding === account().device_binding;
  }

  // Wait for the existing status poll to show this exact start job finishing.
  // There is no timer that can issue another start after a switch or logout.
  async function restore() {
    const plan = pending, ui = view();
    if (!plan || !ui || opening) return;
    const { token, profile, job } = plan;
    if (!valid(token) || stopping || stopped || hasDialog() || ui.fault || now() >= plan.until) {
      pending = null;
      return;
    }
    if (!ui.status || ui.starting || ui.status.job?.running || !ui.status.ready || !ui.status.network_open || !ui.catalog) return;
    // A different desktop may be in use while this one finishes booting.
    // Wait for its next visible render without starting another VM.
    if (ui.windowVisible === false) return;
    if (blocked() || !canStart(ui.status) || !ui.status.vm_running ||
        (job && ui.status.job.id !== job) || !boundDesktop(profile, ui.catalog) || !ui.canOpen) {
      pending = null;
      return;
    }
    opening = true;
    let defer = false;
    try {
      if (!await verify(token) || !valid(token) || pending !== plan) return;
      const [desktop, catalog, registry] = await Promise.all([
        request("/claude-desktop"), request("/desktop-instances"), request("/claude-accounts"),
      ]);
      if (!valid(token) || desktop?.installed !== true || desktop.failed ||
          !registry?.isolated || !registry.single_desktop || registry.legacy_conflict ||
          registry.accounts?.length !== 1 || registry.accounts[0].id !== profile.id ||
          registry.accounts[0].desktop_instance_id !== profile.desktop_instance_id) return;
      const entry = boundDesktop(registry.accounts[0], catalog);
      const latest = view();
      if (pending !== plan || now() >= plan.until || !entry || !latest || blocked() || latest.fault || !canStart(latest.status) ||
          !latest.status.vm_running || !latest.status.ready || !latest.status.network_open || latest.status.job.id !== ui.status.job.id ||
          !boundDesktop(profile, latest.catalog)) return;
      // Minimized during the lookup. Discard these reads and verify afresh
      // when visible. A lock, input, or explicit stop clears the plan.
      if (latest.windowVisible === false) { defer = true; return; }
      if (!latest.canOpen) return;
      await latest.open(entry);
    } catch { /* Leave installation, login and repair to the original workbench. */ }
    finally {
      if (!defer && pending === plan) pending = null;
      opening = false;
    }
  }

  async function activate(token) {
    // If a native reply was lost, acknowledge a retry without issuing a
    // second start, even if a later manual shutdown left the VM off.
    if (activated) return active;
    const deadline = now() + 22000;
    const init = await request("/environment/initialization");
    if (!valid(token)) return unknown;
    if (init?.required !== false || init.prepared !== true) return setup;
    const ui = view();
    if (!ui?.status || !ui.settings || ui.starting || ui.status.job?.running) return unknown;
    if (ui.fault || ui.setupProxy || !canStart(ui.status)) return setup;
    if (blocked() || opening) return unknown;
    const [status, registry] = await Promise.all([request("/status"), request("/claude-accounts")]);
    if (!valid(token) || blocked() || status?.job?.running || status?.vm_running !== ui.status.vm_running) return unknown;
    const profile = readyProfile(registry);
    if (!canStart(status) || !profile) return setup;
    let job;
    if (!status.vm_running) {
      const guest = await request("/environment/guest-systems");
      if (guest?.fresh !== false || guest.pending) return setup;
      if (!await verify(token) || !valid(token) || now() >= deadline || blocked() || view().setupProxy ||
          !canStart(view().status) || view().status.vm_running) return unknown;
      const started = await view().start();
      if (!started?.id || started.error || started.canceled) return setup;
      job = started.id;
    } else if (!status.ready) return unknown;
    activated = true;
    if (!valid(token)) return unknown;
    if (profile.desktop_instance_id && !view()?.desktopOpen) {
      pending = { token, profile, job, until: now() + 120000 };
      void restore();
    }
    return active;
  }

  async function projectScope(token, binding) {
    const [status, registry] = await Promise.all([request("/status"), request("/claude-accounts")]);
    const profile = readyProfile(registry);
    const ui = view();
    const entry = profile?.desktop_instance_id && boundDesktop(profile, ui?.catalog);
    if (!valid(token) || account().device_binding !== binding || !profile || ui?.isolated !== true ||
        ui.fault || ui.setupProxy || ui.starting || opening || blocked() ||
        ![status, ui.status].every(s => canStart(s) && s.vm_running === true && s.ready === true) ||
        (profile.desktop_instance_id && !entry) || !Array.isArray(status.projects) ||
        typeof status.workspace !== "string" || ui.status.workspace !== status.workspace ||
        typeof status.job.id !== "string" || !Number.isSafeInteger(status.desktop_catalog_revision) ||
        status.job.id !== ui.status.job.id || status.desktop_catalog_revision !== ui.status.desktop_catalog_revision) return;
    // Copy primitives rather than holding the live UI state across the grant.
    return {
      id: profile.id, desktop: profile.desktop_instance_id, generation: entry?.generation,
      revision: status.desktop_catalog_revision, job: status.job.id,
      workspace: status.workspace, projects: new Set(status.projects),
    };
  }

  // The DOM event carries no authority to name a host directory. Only the
  // pending, confirmed native picker command can return it, exactly once.
  async function shareProject(id, token) {
    const ui = view();
    if (!valid(token) || !ui?.isolated || !ui.status || ui.fault || ui.setupProxy) return setup;
    if (blocked() || ui.starting || opening || ui.status.job?.running) return busy;
    const binding = account().device_binding;
    const deadline = now() + 180000; // Leave time for the mount before the native command expires.
    if (!await verify(token) || !valid(token)) return unknown;
    const before = await projectScope(token, binding);
    if (!before || !valid(token) || now() >= deadline) return setup;
    const grant = await reply("accountQueueReply", { requestId: id, state: "projectGrant", reason: "" });
    const workspace = grant?.workspace;
    if (!localFolder(workspace) || !await verify(token) || !valid(token)) return unknown;
    const after = await projectScope(token, binding);
    if (!after || !valid(token) || before.id !== after.id || before.desktop !== after.desktop ||
        before.generation !== after.generation || before.revision !== after.revision ||
        before.job !== after.job || before.workspace !== after.workspace ||
        before.projects.has(workspace) !== after.projects.has(workspace) ||
        now() >= deadline || blocked()) return unknown;
    // Reconnect an existing grant without recreating it if it was revoked.
    // Avoid restarting project plugins if the active directory is unchanged.
    const result = await request("/projects/open", {
      workspace, add: !after.projects.has(workspace), activate: after.workspace !== workspace,
      expected: { workspace: after.workspace, job_id: after.job, desktop_catalog_revision: after.revision },
    });
    const stillCurrent = () => {
      const latest = view();
      return valid(token) && account().device_binding === binding && latest?.isolated === true &&
        !latest.fault && !latest.starting && !blocked() && latest.status?.job?.id === after.job &&
        !latest.status.job.running && [after.workspace, workspace].includes(latest.status.workspace) &&
        latest.status?.desktop_catalog_revision === after.revision;
    };
    if (result?.workspace !== workspace || !stillCurrent()) return unknown;
    // An ordinary status poll also picks up the new grant. A refresh error
    // must not cause the launcher to repeat a successful mutation.
    try { await view().refreshProject?.(result.workspace, stillCurrent); } catch { /* Next poll will refresh. */ }
    return stillCurrent() ? { state: "shared" } : unknown;
  }

  async function handle({ id, op, confirmed, queued }) {
    if (stopped) return op === "activate" || op === "project" ? unknown : { state: "stopped" };
    if (op === "probe" && queued) invalidate();
    if (op === "stop") pending = null;
    const probe = previous;
    previous = null;
    const token = revision;
    if (op === "project") return confirmed && !queued ? shareProject(id, token) : unknown;
    if (!account()) return unknown;
    if (!unlocked(account())) return op === "activate" ? setup : unknown;
    if (op !== "activate" && !view()?.isolated) return unknown;
    if (op !== "activate" && !quiet()) return busy;
    if (!await verify(token) || !valid(token)) return unknown;
    if (op === "activate") return activate(token);
    if (!quiet()) return busy;
    if (op === "probe") {
      const result = await request("/account-queue/probe", {});
      if (!valid(token)) return unknown;
      if (!quiet()) return busy;
      if (result?.state === "idle" || result?.state === "review") {
        if (typeof result.ticket !== "string" || !result.ticket) return unknown;
      } else if (!["busy", "unknown", "stopped"].includes(result?.state)) return unknown;
      previous = { ...result, token, until: now() + 60000 };
      return result;
    }
    if (!probe || probe.token !== token || now() >= probe.until ||
        !["idle", "review", "stopped"].includes(probe.state)) return unknown;
    if (probe.state === "review" && !confirmed) return { state: "review" };
    stopping = true;
    freeze(true);
    try {
      // Even a stopped VM must be rechecked before its window can be closed.
      const result = probe.state === "stopped"
        ? await request("/account-queue/probe", {})
        : await request("/account-queue/stop", { ticket: probe.ticket, confirmed: probe.state === "review" && confirmed });
      if (!valid(token)) return unknown;
      if (result?.state === "stopped") {
        stopped = true;
        return result;
      }
      return ["busy", "unknown", "review"].includes(result?.state) ? result : unknown;
    } finally {
      stopping = false;
      if (!stopped) freeze(false);
    }
  }

  async function command(detail) {
    if (!current() || typeof detail?.id !== "string" ||
        !/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(detail.id) ||
        !["activate", "probe", "stop", "project"].includes(detail.op) || typeof detail.confirmed !== "boolean" ||
        typeof detail.queued !== "boolean") return;
    const { id, op, confirmed, queued } = detail;
    if (seen.has(id)) return;
    seen.add(id);
    if (seen.size > 64) seen.delete(seen.values().next().value);
    let result = busy;
    if (!inFlight) {
      inFlight = id;
      try { result = await handle({ id, op, confirmed, queued }); }
      catch { result = unknown; }
      finally { inFlight = null; }
    } else if (!stopping && (queued || op === "stop")) invalidate();
    if (!current()) return;
    const reason = typeof result.reason === "string" ? result.reason.slice(0, 256) : "";
    await reply("accountQueueReply", { requestId: id, state: result.state, reason });
  }

  return {
    command, invalidate, activity, restore,
    frozen: () => stopping || stopped,
    dispose() { disposed = true; invalidate(); },
  };
}
