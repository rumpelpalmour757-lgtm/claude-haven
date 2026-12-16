import assert from "node:assert/strict";
import test from "node:test";
import { lockAccount } from "./account-lock.mjs";

const harness = ({ request, reconcile }) => {
  const steps = [];
  const run = lockAccount({
    cover: () => steps.push("cover"),
    request: async () => { steps.push("request"); return request(); },
    reconcile: async () => { steps.push("reconcile"); return reconcile(); },
  });
  return { steps, run };
};

test("the workspace is covered before the lock request is sent", async () => {
  const { steps, run } = harness({ request: () => ({ unlocked: false }), reconcile: () => assert.fail("no reconcile on success") });
  assert.deepEqual(await run, { unlocked: false });
  assert.deepEqual(steps, ["cover", "request"]);
});

test("a failed save keeps the workspace covered and reads the actual state", async () => {
  const { steps, run } = harness({ request: () => { throw new Error("保存失败"); }, reconcile: () => ({ unlocked: false }) });
  await assert.rejects(run, /保存失败/);
  assert.deepEqual(steps, ["cover", "request", "reconcile"]);
});

test("a failed save while offline keeps the workspace covered", async () => {
  const { steps, run } = harness({
    request: () => { throw new Error("网络中断"); },
    reconcile: () => { throw new Error("offline"); },
  });
  await assert.rejects(run, /网络中断/);
  assert.deepEqual(steps, ["cover", "request", "reconcile"]);
});
