// R3 independent sleep/wake regression tests for the idle controller and the
// idle view. Source: the idle-check review (P1 sampling gaps, P2 rebuilds and
// stale replies, P3 abandoned pauses, caller conditions C1, C2, C3, C4, C7).
// The review's own 20 policy tests already live in ui/src/idle/regression.test.mjs.
// These tests drive the controller and the view with a fake clock and fake timers.
// Fictitious data only. No machine, VM or account access.
// Run: cd ui && node --test src/r3-hist-idle.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { createController } from "./idle/controller.mjs";
import { createIdleView } from "./idle-view.mjs";
import { IDLE_MS, LIMIT_MS, MAX_GAP_MS } from "./idle/policy.mjs";

const HOUR = 3600000;
const QUIET = () => ({ visible: false, requests: 0, writes: 0, transfers: 0, streaming: false, dirty: false, busy: false });
const GATE = () => ({ gateClosed: true, pendingWork: false, data: QUIET() });

function fakeClock(start = 0) {
  let now = start, nextId = 1;
  const timers = new Map();
  const clock = {
    now: () => now,
    after(ms, fn) {
      const id = nextId++;
      timers.set(id, { at: now + ms, fn });
      return () => timers.delete(id);
    },
  };
  // Move the clock to t and fire every timer that falls due on the way, in order.
  function advance(t) {
    for (;;) {
      let due = null;
      for (const [id, x] of timers) if (x.at <= t && (!due || x.at < due[1].at)) due = [id, x];
      if (!due) break;
      timers.delete(due[0]);
      now = Math.max(now, due[1].at);
      due[1].fn();
    }
    now = t;
  }
  return { clock, advance, timers, set: t => { now = t; } };
}

function controllerAt(start = 0, verified = true) {
  const f = fakeClock(start);
  const c = createController({ clock: f.clock });
  if (verified) c.review.confirm(c.review.begin(), { phase: "active", settled: true, pendingWork: false });
  return { c, f };
}

function quietEach(c, f, from, to, every = 1000) {
  let v;
  for (let t = from; t <= to; t += every) {
    f.advance(t);
    v = c.input.sample(QUIET());
  }
  return v;
}

function toPauseOffer(start = 0) {
  const { c, f } = controllerAt(start);
  const v = quietEach(c, f, start, start + IDLE_MS);
  assert.equal(v.available, "pause", "precondition: 120 s of 1 s quiet samples offers a pause");
  return { c, f };
}

function toPaused(start = 0) {
  const { c, f } = toPauseOffer(start);
  const action = c.executor.claim(GATE());
  assert.equal(action?.op, "pause");
  assert.equal(c.executor.complete({ ...action, ok: true }).phase, "paused");
  return { c, f };
}

// ---------- P1: a hole in sampling is not idle ----------

test("R3-I1 a 1 h hole in sampling while active (host asleep or loop blocked) is not counted as idle", () => {
  const { c, f } = controllerAt();
  quietEach(c, f, 0, 60000);
  f.advance(60000 + HOUR);
  const woke = c.input.sample(QUIET());
  assert.equal(woke.available, null, "first quiet sample after the hole must not offer a pause");
  assert.equal(woke.phase, "active");
  const before = quietEach(c, f, 60000 + HOUR + 1000, 60000 + HOUR + IDLE_MS - 1000);
  assert.equal(before.available, null, "less than 120 s observed since the hole");
  assert.equal(quietEach(c, f, 60000 + HOUR + IDLE_MS, 60000 + HOUR + IDLE_MS).available, "pause");
});

test("R3-I2 gap boundary: exactly 3 s keeps the idle interval, 3 s + 1 ms restarts it", () => {
  {
    const { c, f } = controllerAt();
    quietEach(c, f, 0, 60000);
    quietEach(c, f, 60000 + MAX_GAP_MS, 60000 + MAX_GAP_MS);
    assert.equal(quietEach(c, f, 64000, IDLE_MS).available, "pause", "a 3000 ms gap is tolerated");
  }
  {
    const { c, f } = controllerAt();
    quietEach(c, f, 0, 60000);
    quietEach(c, f, 60000 + MAX_GAP_MS + 1, 60000 + MAX_GAP_MS + 1);
    assert.equal(quietEach(c, f, 64001, IDLE_MS + 1).available, null, "a 3001 ms gap restarts the interval");
    assert.equal(quietEach(c, f, IDLE_MS + 1001, 60000 + MAX_GAP_MS + 1 + IDLE_MS).available, "pause");
  }
});

test("R3-I3 unrecognised busy signals keep the controller awake (fail closed, C3)", () => {
  const { c, f } = controllerAt();
  for (let t = 0; t <= 3 * IDLE_MS; t += 1000) {
    f.advance(t);
    const v = c.input.sample({ ...QUIET(), audio: true });
    assert.equal(v.available, null, `extra field must count as busy at ${t}`);
  }
  for (let t = 3 * IDLE_MS + 1000; t <= 5 * IDLE_MS; t += 1000) {
    f.advance(t);
    const v = c.input.sample({ ...QUIET(), writes: "0" });
    assert.equal(v.available, null, `string "0" must count as busy at ${t}`);
  }
});

// ---------- Sleep while paused, and wake ----------

test("R3-I4 a long sleep while paused keeps it paused, and the first work after wake resumes once", () => {
  const { c, f } = toPaused();
  f.advance(IDLE_MS + HOUR);
  assert.equal(c.input.sample(QUIET()).phase, "paused", "quiet samples after wake do not change a confirmed pause");
  const r = c.input.request();
  assert.equal(r.available, "resume");
  assert.equal(c.input.request().available, "resume", "a second request does not stack a second resume");
  const wake = c.executor.claim();
  assert.equal(wake?.op, "resume");
  assert.equal(c.executor.claim(), null, "one resume only");
  assert.equal(c.executor.complete({ ...wake, ok: true }).canRun, true);
});

// ---------- P2: rebuilds and replies from another instance ----------

test("R3-I5 a rebuilt controller starts unknown and holds work until a person verifies", () => {
  const { c } = controllerAt(0, false);
  const start = c.input.status();
  assert.equal(start.phase, "unknown");
  assert.equal(start.canRun, false);
  const r = c.input.request();
  assert.equal(r.available, null, "no automatic action while unknown");
  assert.equal(r.waiting, true, "work that arrived while unknown is remembered");
  const ticket = c.review.begin();
  const v = c.review.confirm(ticket, { phase: "paused", settled: true, pendingWork: false });
  assert.equal(v.available, "resume", "verified paused with remembered work offers one resume");
});

test("R3-I6 verification needs the live ticket: forged, unsettled or reused tickets change nothing (C7)", () => {
  const { c } = controllerAt(0, false);
  const ticket = c.review.begin();
  assert.equal(c.review.confirm({ ...ticket }, { phase: "active", settled: true, pendingWork: false }).phase, "unknown");
  assert.equal(c.review.confirm(ticket, { phase: "active", settled: false, pendingWork: false }).phase, "unknown");
  assert.equal(c.review.confirm(ticket, { phase: "active", settled: true }).phase, "unknown", "pendingWork must be stated");
  assert.equal(c.review.confirm(ticket, { phase: "active", settled: true, pendingWork: false }).phase, "active");
  assert.equal(c.review.confirm(ticket, { phase: "paused", settled: true, pendingWork: true }).phase, "active", "a used ticket is spent");
  assert.equal(c.review.begin(), null, "no ticket outside unknown");
});

test("R3-I7 a reply carrying another instance's action cannot complete this instance's action", () => {
  const A = toPauseOffer(), B = toPauseOffer();
  const a = A.c.executor.claim(GATE());
  const b = B.c.executor.claim(GATE());
  assert.equal(a.id, b.id, "precondition: same sequence number in both instances");
  assert.notEqual(a.epoch, b.epoch);
  assert.equal(B.c.executor.complete({ ...a, ok: true }).phase, "pausing", "A's reply is not B's");
  assert.equal(B.c.executor.complete({ ...b, op: "resume", ok: true }).phase, "pausing", "wrong op is ignored");
  assert.equal(B.c.executor.complete({ ...b, ok: true }).phase, "paused");
});

// ---------- P3 and C4: executor re-check ----------

test("R3-I8 the executor re-check abandons the pause and the controller stays usable (P3, C4)", () => {
  for (const check of [
    { gateClosed: false, pendingWork: false, data: QUIET() },
    { gateClosed: true, pendingWork: true, data: QUIET() },
    { gateClosed: true, pendingWork: false, data: { ...QUIET(), writes: 1 } },
    {},
  ]) {
    const { c, f } = toPauseOffer();
    assert.equal(c.executor.claim(check), null, JSON.stringify(check));
    const v = c.input.status();
    assert.equal(v.phase, "active", "an abandoned local proposal returns to active, not unknown");
    assert.equal(v.available, null);
    assert.equal(quietEach(c, f, IDLE_MS + 1000, 2 * IDLE_MS).available, null, "the old interval is not reused");
    assert.equal(quietEach(c, f, 2 * IDLE_MS + 1000, 2 * IDLE_MS + 1000).available, "pause", "a new full interval offers again");
  }
});

test("R3-I9 work that arrives while a pause is only offered cancels the offer", () => {
  const { c } = toPauseOffer();
  const v = c.input.request();
  assert.equal(v.phase, "active");
  assert.equal(v.available, null);
  assert.equal(c.executor.claim(GATE()), null);
});

test("R3-I10 a pause offer that was never handed off and then aged past the 10 s limit (sleep or slow executor) returns to active, not unknown", () => {
  // Nothing was sent to any executor, so nothing can have happened to the system.
  // The controller's own rule for unsent proposals is to abandon them locally.
  for (const later of [MAX_GAP_MS + 1, LIMIT_MS - 1, LIMIT_MS, HOUR]) {
    const { c, f } = toPauseOffer();
    f.advance(IDLE_MS + later);
    assert.equal(c.executor.claim(GATE()), null, `stale offer is not executed after ${later} ms`);
    assert.equal(c.input.status().phase, "active", `unsent offer aged ${later} ms must not need a person`);
  }
});

// ---------- C2: deadlines run on a timer, and late replies after sleep ----------

test("R3-I11 a handed-off pause with no reply becomes unknown on the timer alone, with no retry (C2)", () => {
  const { c, f } = toPauseOffer();
  const action = c.executor.claim(GATE());
  f.advance(IDLE_MS + LIMIT_MS - 1);
  assert.equal(c.input.status().phase, "pausing", "9999 ms is still inside the limit");
  f.advance(IDLE_MS + LIMIT_MS);
  assert.equal(c.input.status().phase, "unknown");
  assert.equal(c.executor.claim(GATE()), null, "no automatic retry");
  assert.equal(c.executor.complete({ ...action, ok: true }).phase, "unknown", "a late reply cannot settle it");
  assert.equal(c.input.request().waiting, true, "work is remembered for the person who verifies");
});

test("R3-I12 sleeping through the reply window after a handed-off pause needs a person, and work is kept", () => {
  const { c, f } = toPauseOffer();
  const action = c.executor.claim(GATE());
  f.advance(IDLE_MS + HOUR);
  c.input.request();
  const v = c.executor.complete({ ...action, ok: true });
  assert.equal(v.phase, "unknown");
  assert.equal(v.waiting, true);
  const ticket = c.review.begin();
  assert.equal(c.review.confirm(ticket, { phase: "paused", settled: true, pendingWork: false }).available, "resume");
});

test("R3-I13 a handed-off cancellation is not trusted locally (stricter than the review's model)", () => {
  const { c } = toPauseOffer();
  const action = c.executor.claim(GATE());
  assert.equal(c.executor.complete({ ...action, ok: false, aborted: true }).phase, "unknown");
});

// ---------- C1: clock faults ----------

test("R3-I14 clock faults stop in unknown: a throwing clock, a fractional time, a clock that runs backwards", () => {
  for (const bad of [
    () => { throw new Error("clock"); },
    () => 1.5,
    () => -1,
  ]) {
    let broken = false;
    const f = fakeClock(1000);
    const clock = { now: () => (broken ? bad() : f.clock.now()), after: f.clock.after };
    const c = createController({ clock });
    c.review.confirm(c.review.begin(), { phase: "active", settled: true, pendingWork: false });
    c.input.sample(QUIET());
    broken = true;
    assert.equal(c.input.sample(QUIET()).phase, "unknown", String(bad));
  }
});

// ---------- The idle view used by the workbench window ----------

function view(start = 0) {
  const f = fakeClock(start);
  const sample = createIdleView({ clock: f.clock });
  return { f, tick: (t, eligible = true) => { f.advance(t); const r = sample(eligible); assert.equal(f.timers.size, 0, "no timer may stay armed"); return r; } };
}

test("R3-I15 idle view: a system sleep while active does not reduce polling on wake", () => {
  const { tick } = view();
  for (let t = 0; t <= 60000; t += 1000) assert.equal(tick(t), false);
  const w = 60000 + HOUR;
  assert.equal(tick(w), false, "first tick after wake");
  for (let t = w + 1000; t < w + IDLE_MS; t += 1000) assert.equal(tick(t), false, `t=${t - w}`);
  assert.equal(tick(w + IDLE_MS), true, "reduces only after a fresh 120 s");
});

test("R3-I16 idle view: waking while reduced restores normal polling on the first tick", () => {
  for (const sleep of [MAX_GAP_MS + 1, 60000, HOUR]) {
    const { tick } = view();
    for (let t = 0; t < IDLE_MS; t += 1000) tick(t);
    assert.equal(tick(IDLE_MS), true);
    assert.equal(tick(IDLE_MS + sleep), false, `first tick after a ${sleep} ms gap`);
    assert.equal(tick(IDLE_MS + sleep + 1000), false, "no immediate re-reduction");
  }
});

// Small deterministic generator, no Math.random.
function rng(seed) {
  let s = seed >>> 0;
  return () => {
    s ^= s << 13; s >>>= 0; s ^= s >>> 17; s ^= s << 5; s >>>= 0;
    return s / 4294967296;
  };
}

test("R3-I17 idle view property: 300 seeded streams with sleeps, throttled timers and activity", () => {
  let reductions = 0, wakes = 0;
  for (let seed = 1; seed <= 300; seed++) {
    const r = rng(seed * 7919);
    const { tick } = view();
    let t = 0, lastBreak = 0, reduced = false, prev = 0;
    for (let i = 0; i < 1500; i++) {
      const p = r();
      let gap = 1000;
      if (p < 0.002) gap = 4000 + Math.floor(r() * 2 * HOUR);          // sleep or suspended timers
      else if (p < 0.012) gap = 1000 + Math.floor(r() * 4001);        // jitter up to 5 s
      else if (p < 0.015) gap = 60000;                                 // background timer throttling
      t += gap;
      const eligible = r() > 0.003;
      const res = tick(t, eligible);
      const ctx = `seed=${seed} i=${i} t=${t}`;
      if (!eligible) { assert.equal(res, false, `ineligible tick must not reduce ${ctx}`); lastBreak = t; }
      if (t - prev > MAX_GAP_MS) {
        assert.equal(res, false, `tick after a gap must not be reduced ${ctx}`);
        if (reduced) wakes++;
        lastBreak = t;
      }
      if (res) {
        assert.ok(t - lastBreak >= IDLE_MS, `reduced without 120 s of continuous eligible ticks ${ctx}`);
        if (!reduced) reductions++;
      }
      reduced = res;
      prev = t;
    }
  }
  assert.ok(reductions > 100, `streams must exercise reductions (got ${reductions})`);
  assert.ok(wakes > 10, `streams must exercise wake from reduced (got ${wakes})`);
});
