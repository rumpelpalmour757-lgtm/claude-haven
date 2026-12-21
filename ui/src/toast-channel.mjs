// Isolated status-bar toast channel. Manages auto-clear timing per publication
// sequence so repeated identical messages reset their full display duration,
// stale timers can never clear a newer toast, and updates only re-render the
// leaf StatusFeedback subscriber rather than the root App tree.
export function createToastChannel(duration = 4500, timers = {}) {
  const schedule = timers.setTimeout || ((fn, ms) => setTimeout(fn, ms));
  const cancel = timers.clearTimeout || ((id) => clearTimeout(id));
  const listeners = new Set();
  let text = "";
  let tone = "";
  let seq = 0;
  let timer = null;

  const clearTimer = () => {
    if (timer !== null) {
      cancel(timer);
      timer = null;
    }
  };

  const emit = () => {
    const snapshot = { text, tone };
    for (const fn of listeners) fn(snapshot);
  };

  const clearIf = (expectedSeq) => {
    if (expectedSeq !== seq) return;
    timer = null;
    if (text === "" && tone === "") return;
    seq += 1;
    text = "";
    tone = "";
    emit();
  };

  const publish = (nextText, nextTone) => {
    const resolvedText = nextText ?? "";
    const resolvedTone = nextTone !== undefined ? nextTone : tone;
    clearTimer();
    if (!resolvedText) {
      seq += 1;
      if (text === "" && resolvedTone === tone) return;
      text = "";
      tone = resolvedTone;
      emit();
      return;
    }
    const changed = resolvedText !== text || resolvedTone !== tone;
    seq += 1;
    const activeSeq = seq;
    text = resolvedText;
    tone = resolvedTone;
    timer = schedule(() => clearIf(activeSeq), duration);
    if (changed) emit();
  };

  return {
    get text() { return text; },
    get tone() { return tone; },
    publish,
    subscribe(fn) {
      listeners.add(fn);
      return () => { listeners.delete(fn); };
    },
    dispose() {
      seq += 1;
      clearTimer();
      listeners.clear();
    },
  };
}
