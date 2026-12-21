import test from "node:test";
import assert from "node:assert/strict";
import { createToastChannel } from "./toast-channel.mjs";

function fakeTimers() {
  let now = 0;
  let nextId = 1;
  const tasks = new Map();
  return {
    setTimeout(fn, ms) {
      const id = nextId++;
      tasks.set(id, { at: now + ms, fn, canceled: false });
      return id;
    },
    clearTimeout(id) {
      const task = tasks.get(id);
      if (task) {
        task.canceled = true;
        tasks.delete(id);
      }
    },
    advance(ms) {
      now += ms;
      while (true) {
        let ready = null;
        for (const [id, task] of tasks) {
          if (task.at <= now && (!ready || task.at < ready.task.at)) {
            ready = { id, task };
          }
        }
        if (!ready) break;
        tasks.delete(ready.id);
        ready.task.fn();
      }
    },
    pendingCount() {
      return tasks.size;
    },
    peekCallbacks() {
      return [...tasks.values()].map((t) => t.fn);
    },
  };
}

test("consecutive identical upload success toasts 4s apart reset full 4.5s duration without redundant re-render", () => {
  const clock = fakeTimers();
  const channel = createToastChannel(4500, clock);
  const events = [];
  channel.subscribe((snapshot) => events.push(snapshot));

  const msg = "所选文件已交给应用，请在应用中确认上传结果";
  channel.publish(msg, "");
  assert.equal(channel.text, msg);
  assert.equal(events.length, 1);

  clock.advance(4000);
  assert.equal(channel.text, msg);

  // Trigger the exact same success message 4s later.
  channel.publish(msg, "");
  assert.equal(events.length, 1, "identical text+tone does not churn leaf DOM");

  // At t=4.6s (600ms after 2nd trigger), old 4.5s deadline has passed; toast must remain!
  clock.advance(600);
  assert.equal(channel.text, msg, "2nd toast must not be cleared by 1st timer");

  // At t=8.4s (4.4s after 2nd trigger), still visible.
  clock.advance(3800);
  assert.equal(channel.text, msg);

  // At t=8.5s (4.5s after 2nd trigger), cleared cleanly.
  clock.advance(100);
  assert.equal(channel.text, "");
  assert.equal(events.length, 2);
  assert.deepEqual(events[1], { text: "", tone: "" });
});

test("stale timer callback cannot clear a newer toast even if invoked late", () => {
  const callbacks = [];
  const channel = createToastChannel(4500, {
    setTimeout(fn) {
      callbacks.push(fn);
      return callbacks.length;
    },
    clearTimeout() {},
  });

  channel.publish("第一次成功", "");
  assert.equal(callbacks.length, 1);
  channel.publish("第二次成功", "");
  assert.equal(callbacks.length, 2);

  // Simulate an old timer firing anyway.
  callbacks[0]();
  assert.equal(channel.text, "第二次成功");

  // Current timer clears normally.
  callbacks[1]();
  assert.equal(channel.text, "");
});

test("a plain status replaces an error's color as well as its text", () => {
  for (const delay of [150, 1200, 5200]) {
    const clock = fakeTimers();
    const channel = createToastChannel(4500, clock);
    const snapshots = [];
    channel.subscribe(value => snapshots.push(value));
    channel.publish("保存失败", "error");
    clock.advance(delay);
    channel.publish("项目文件已刷新");
    assert.deepEqual(snapshots.at(-1), { text: "项目文件已刷新", tone: "" });
    clock.advance(4499);
    assert.equal(channel.text, "项目文件已刷新");
    clock.advance(1);
    assert.equal(channel.text, "");
  }
});

test("tone update keeps message alive and clearing empty toast is a no-op", () => {
  const clock = fakeTimers();
  const channel = createToastChannel(4500, clock);
  const events = [];
  channel.subscribe((snapshot) => events.push(snapshot));

  channel.publish("", "");
  assert.equal(events.length, 0);

  channel.publish("保存失败");
  clock.advance(3000);
  channel.publish(channel.text, "error");
  assert.equal(channel.text, "保存失败");
  assert.equal(channel.tone, "error");

  clock.advance(4000);
  assert.equal(channel.text, "保存失败");
  clock.advance(500);
  assert.equal(channel.text, "");
  channel.dispose();
  assert.equal(clock.pendingCount(), 0);
});
