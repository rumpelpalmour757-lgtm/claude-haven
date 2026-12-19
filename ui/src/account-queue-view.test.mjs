import test from "node:test";
import assert from "node:assert/strict";
import { accountQueueMonitor, accountQueueView, renewAccountRow } from "./account-queue-view.mjs";

const active = { phase: "active", active: "Work", pending: "", message: "", canCancel: false };
const waiting = { ...active, phase: "waiting", pending: "Personal", canCancel: true };

test("queue status contains only native display data and explicit cancellation permission", () => {
  assert.deepEqual(accountQueueView({ ...waiting, id: "not-a-handle", directory: "/private" }), waiting);
  for (const phase of ["idle", "starting", "active", "waiting", "review", "stopping", "failed"])
    assert.equal(accountQueueView({ ...active, phase }).phase, phase);
  for (const value of [null, {}, true, { phase: "other" }])
    assert.equal(accountQueueView(value), null);
  assert.equal(accountQueueView({ ...waiting, canCancel: "true" }).canCancel, false);
  assert.equal(accountQueueView({ ...waiting, pending: null }).canCancel, false);
  assert.equal(accountQueueView({ ...waiting, active: {} }).active, "");
});

function fixture(read) {
  const timeouts = new Map();
  const published = [];
  let local = true;
  const monitor = accountQueueMonitor({
    read, current: () => local, publish: item => published.push(item),
    schedule: (fn, delay) => {
      assert.equal(delay, 2000);
      assert.equal(timeouts.size, 0);
      timeouts.set(fn, delay);
      return fn;
    },
    clear: key => timeouts.delete(key),
  });
  return {
    monitor, timeouts, published, disconnect() { local = false; },
    tick() {
      const [fn] = timeouts.keys();
      timeouts.delete(fn);
      return fn();
    },
  };
}

test("a stale poll cannot reinstate a cancelled request or create duplicate timers", async () => {
  const first = Promise.withResolvers();
  const { monitor, timeouts, published, tick } = fixture(() => first.promise);
  const stale = monitor.resume();
  assert.equal(timeouts.size, 0);
  monitor.pause();
  monitor.resume(active);
  first.resolve(waiting);
  await stale;
  assert.deepEqual(published, [active]);
  assert.equal(timeouts.size, 1);
  await tick();
  assert.deepEqual(published, [active, waiting]);
  monitor.pause();
  assert.equal(timeouts.size, 0);
});

test("unlock loss discards an in-flight status and stops polling", async () => {
  const { monitor, published, timeouts, disconnect } = fixture(async () => waiting);
  const poll = monitor.resume();
  disconnect();
  await poll;
  assert.deepEqual(published, []);
  assert.equal(timeouts.size, 0);
});

test("a bridge error clears stale data and retries only the read", async () => {
  let count = 0;
  const { monitor, published, tick } = fixture(async () => {
    if (++count === 1) throw new Error("private path");
    return active;
  });
  monitor.resume(waiting);
  await tick();
  await tick();
  assert.deepEqual(published, [waiting, null, active]);
  monitor.pause();
});

test("parallel view uses opaque current handles and cannot inherit a legacy pending selection", () => {
  const row = {id: "A", phase: "active"};
  const view = accountQueueView({...waiting, windows: [
    {...row, folder: "/private"}, {id: "A", phase: "starting"}, {id:"B",phase:"stopping"},
    null, {id: "C",phase:"review"}, {id: 3,phase:"active"},
  ]});
  assert.deepEqual(view, {phase:"waiting", message:"", windows:[row, {id:"B", phase:"stopping"}]});
});

test("a pin needs explicit support and never comes from a truthy string", () => {
  const view = accountQueueView({phase:"idle", windows:[false, true, "false"].map((keepRunning, i) =>
    ({id:String(i), phase:"active", keepRunning, path:"private"}))});
  assert.deepEqual(view.windows, [
    {id:"0", phase:"active", keepRunning:false}, {id:"1", phase:"active", keepRunning:true}, {id:"2", phase:"active"},
  ]);
});

test("128 hot switches keep the sibling handle, pin state and the original React keys", () => {
  let rows = [{id:"A", name:"Work"}, {id:"B", name:"Personal"}];
  for (let i = 0; i < 128; i++) {
    const n = i % 2, old = rows[n].id, next = "fresh-" + i;
    const status = { phase:"idle", windows:rows.map((row,j) => ({
      id: n === j ? next : row.id, phase:"active", keepRunning:j === 0,
    })) };
    const reply = {next,status};
    for (const invalid of [true, null, {}, {next:old,status}, {next:rows[1-n].id,status},
                           {next,status:{phase:"idle",windows:[]}}])
      assert.equal(renewAccountRow(rows, old, invalid),null);
    const result = renewAccountRow(rows, old, reply);
    assert.equal(result.rows[n].id,next);
    assert.equal(result.rows[n].key,n === 0 ? "A" : "B");
    assert.equal(result.rows[1-n],rows[1-n]);
    assert.equal(result.status.windows[n].keepRunning,n === 0);
    rows = result.rows;
    assert.equal(renewAccountRow(rows,old,reply),null);
  }
});
