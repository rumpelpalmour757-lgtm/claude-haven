import test from "node:test";
import assert from "node:assert/strict";
import { canIdleView, createIdleView, statusPollDelay } from "./idle-view.mjs";

const context = { mode: "local", connection_id: "view", connection: { state: "connected" } };
const files = { uploads: [], downloads: [] };
const quiet = {
  context, unlocked: true, blocked: false, liveTerminals: 0,
  status: { ready: true, vm_running: true, job: { running: false } },
  browser: files, desktopFiles: files, mic: { demand: false, state: "idle" },
};

function fixture() {
  let now = 0;
  const timers = new Set();
  const sample = createIdleView({ clock: {
    now: () => now,
    after(ms, cb) { timers.add(cb); return () => timers.delete(cb); },
  } });
  return (at, eligible = true) => {
    now = at;
    const reduced = sample(eligible);
    assert.equal(timers.size, 0, "local cadence change must settle synchronously");
    return reduced;
  };
}

test("only a confirmed idle local window may reduce polling", () => {
  assert.ok(canIdleView(quiet));
  for (const field of Object.keys(quiet)) assert.equal(canIdleView({ ...quiet, [field]: undefined }), false, field);
  for (const changed of [
    { unlocked: false }, { blocked: true }, { liveTerminals: 1 },
    { mic: { demand: true, state: "idle" } }, { mic: { demand: false, state: "capturing" } },
  ]) assert.equal(canIdleView({ ...quiet, ...changed }), false);
  for (const change of [{ mode: "remote" }, { connection_id: "" }, { client_only: true }, { window_only: true },
    { candidate: {} }, { connection: { state: "connecting" } }]) {
    assert.equal(canIdleView({ ...quiet, context: { ...context, ...change } }), false);
  }
  for (const change of [{ ready: false }, { vm_running: false }, { job: {} }, { job: { running: true } },
    { storage_recovery: { required: true } }, { environment_update_required: true }]) {
    assert.equal(canIdleView({ ...quiet, status: { ...quiet.status, ...change } }), false);
  }
});

test("either transfer source blocks reductions until all operations settle", () => {
  for (const key of ["browser", "desktopFiles"]) {
    const eligible = data => canIdleView({ ...quiet, [key]: { ...files, ...data } });
    assert.ok(!eligible({ uploads: [{}] }));
    assert.ok(!eligible({ uploads: null }));
    for (const state of ["downloading", "saving", "unknown", undefined]) {
      assert.ok(!eligible({ downloads: [{ state: "saved" }, { state }] }));
    }
    assert.ok(eligible({ downloads: [{ state: "saved" }, { state: "failed" }, { state: "canceled" }] }));
  }
  assert.ok(!canIdleView({ ...quiet, browser: { ...files, uploads: [{}] },
    desktopFiles: { ...files, downloads: [{ state: "saving" }] } }));
});

test("continuous idle reduces only the view, activity wakes it and restarts the timer", () => {
  const sample = fixture();
  for (let i = 0; i < 120; i++) assert.equal(sample(i * 1000), false);
  assert.equal(sample(120000), true);
  assert.equal(sample(120001, false), false);
  for (let i = 0; i < 120; i++) assert.equal(sample(121000 + i * 1000), false);
  assert.equal(sample(241000), true);
  assert.equal(sample(242000, null), false);
});

test("late timers and a fresh session cannot inherit a previous idle interval", () => {
  const sample = fixture();
  assert.equal(sample(0), false);
  assert.equal(sample(120000), false);
  for (let i = 1; i < 40; i++) assert.equal(sample(120000 + i * 3000), false);
  assert.equal(sample(240000), true);
  assert.equal(fixture()(240000), false);
  assert.equal(sample(243001), false);
  assert.equal(sample(244001), false);
  assert.equal(sample(3), false);

  // Clock regression directly while reduced must clear reduced state cleanly.
  const regress = fixture();
  for (let i = 0; i <= 120; i++) regress(i * 1000);
  assert.equal(regress(120000), true);
  assert.equal(regress(50000), false);
});

test("wake refresh, job and visible status stay responsive even with an old reduced flag", () => {
  const reduced = { visible: false, running: false, reduced: true };
  assert.equal(statusPollDelay(reduced), 60000);
  assert.equal(statusPollDelay({ ...reduced, reduced: false }), 15000);
  assert.equal(statusPollDelay({ ...reduced, visible: true }), 3000);
  assert.equal(statusPollDelay({ ...reduced, running: true }), 1200);
  assert.equal(statusPollDelay({ ...reduced, refresh: true, running: true }), 0);
});
