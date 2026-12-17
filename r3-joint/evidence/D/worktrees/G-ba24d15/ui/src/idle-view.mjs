import { createController } from "./idle/controller.mjs";
import { MAX_GAP_MS } from "./idle/policy.mjs";

const settled = new Set(["saved", "failed", "canceled"]);
export function idleConnection(context) {
  return context?.mode === "local" && !context.client_only && !context.window_only &&
    !context.candidate && context.connection?.state === "connected" ? context.connection_id : null;
}

export function canIdleView({ context, unlocked, status, blocked, liveTerminals, browser, desktopFiles, mic }) {
  return Boolean(idleConnection(context)) &&
    unlocked === true && blocked === false && liveTerminals === 0 &&
    status?.ready === true && status.vm_running === true && status.job?.running === false &&
    !status.environment_update_required && !status.storage_recovery?.required &&
    mic?.demand === false && mic.state === "idle" &&
    [browser, desktopFiles].every(files => Array.isArray(files?.uploads) && !files.uploads.length &&
      Array.isArray(files.downloads) && files.downloads.every(item => settled.has(item?.state)));
}

export function statusPollDelay({ visible, running, refresh, reduced }) {
  if (refresh) return 0;
  if (running) return 1200;
  if (visible) return 3000;
  return reduced ? 60000 : 15000;
}

// Only the view's poll cadence is owned here. No guest or host actions.
// Claim, change and confirm run synchronously in one browser event turn.
export function createIdleView({ clock } = {}) {
  if (!globalThis.crypto?.randomUUID) return () => false;
  const { input, executor, review } = createController({ clock });
  review.confirm(review.begin(), { phase: "active", settled: true, pendingWork: false });
  const data = { visible: false, requests: 0, writes: 0, transfers: 0, streaming: false, dirty: false, busy: false };
  let reduced = false, previous;
  return eligible => {
    const now = clock ? clock.now() : Math.floor(performance.now());
    const stale = reduced && (now < previous || now - previous > MAX_GAP_MS);
    previous = now;
    const next = eligible === true && !stale ? input.sample(data) : input.request();
    if (next.available) {
      const action = executor.claim({ gateClosed: true, pendingWork: false, data });
      if (!action) {
        reduced = false;
        return false;
      }
      reduced = action.op === "pause";
      return executor.complete({ ...action, ok: true }).phase === "paused";
    }
    reduced = next.phase === "paused";
    return reduced;
  };
}
