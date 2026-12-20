import {test} from "node:test";
import assert from "node:assert/strict";
import {mkdtemp, open, rm} from "node:fs/promises";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {createHash} from "node:crypto";
import {diskFor, dualSoak} from "./dual-soak.mjs";
import {validate} from "./windows-soak.mjs";

test("day-long disk readback can hold two busy writes per second", async t => {
  const dir = await mkdtemp(join(tmpdir(), "long-"));
  t.after(() => rm(dir, {recursive:true, force:true}));
  const disk = diskFor("A");
  await disk.prepare(dir);
  const data = Buffer.alloc(172810 * 54, 97);
  const fd = await open(join(dir, "work.raw"), "r+");
  try { await fd.write(data, 0, data.length, Buffer.byteLength("HAVEN-A\n")); }
  finally { await fd.close(); }
  await disk.verify(dir, data.length, createHash("sha256").update(data).digest("hex"));
});

test("single same-boot day cannot be substituted with a short segment", async () => {
  const workers = [];
  const result = await dualSoak(async (record,disk) => {
    workers.push(t => record(disk.slot, t));
    if (workers.length === 2) {
      for (let i=0; i<=2880; i++) {
        workers.forEach(fn => fn(i * 30000));
        assert.equal(disk.continueWork(), i < 2880);
      }
    }
    return {diskSlot:disk.slot, verifiedGuestDisk:true, verifiedGuestFile:true,
      sameBoot:true, sameWorker:true, continuousSequence:true, postWakeWrites:5,
      verifiedWrites:172806, writes:172800, maxBusyGapMs:501};
  }, 86_400_000);
  validate(result, 1440);
  assert.throws(() => validate({...result, simultaneousBusyMs:86399999},1440));
  assert.throws(() => validate({...result, checkpoints:result.checkpoints.slice(1)},1440));
  for (const invalid of [{sameWorker:false}, {maxBusyGapMs:3001}, {verifiedGuestDisk:false}, {postWakeWrites:4}]) {
    assert.throws(() => validate({...result, peer:{...result.peer,...invalid}},1440));
  }
  await assert.rejects(dualSoak(async () => {}, 0));
});
