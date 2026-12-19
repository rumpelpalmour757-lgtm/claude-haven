import assert from "node:assert/strict";
import {createHash} from "node:crypto";
import {mkdtemp, readFile, rm, writeFile} from "node:fs/promises";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {test} from "node:test";
import {diskFor, dualSoak, REQUIRED_MS} from "./dual-soak.mjs";

test("readback rejects the peer drive, corrupt records, incomplete or extra writes", async t => {
  const dir = await mkdtemp(join(tmpdir(), "disk-check-"));
  t.after(() => rm(dir, {recursive:true, force:true}));
  const disk = diskFor("A");
  await disk.prepare(dir);
  await assert.rejects(disk.prepare(dir), /EEXIST/);
  const path = join(dir, "work.raw");
  const raw = await readFile(path);
  const payload = Buffer.from("test 1 1\ntest 1 2\n");
  const hash = createHash("sha256").update(payload).digest("hex");
  const verify = () => disk.verify(dir, payload.length, hash);
  await assert.rejects(verify(), /observed writes/);
  payload.copy(raw, raw.indexOf(10) + 1);
  await writeFile(path, raw);
  await verify();
  await assert.rejects(diskFor("B").verify(dir, payload.length, hash), /marker/);
  raw[raw.length-1] = 1;
  await writeFile(path, raw);
  await assert.rejects(verify(), /trailing/);
  raw[9] ^= 1;
  await writeFile(path, raw);
  await assert.rejects(verify(), /observed writes/);
  await writeFile(path, raw.subarray(0, -1));
  await assert.rejects(verify(), /disk size/);
});

test("soak only counts simultaneous initial work, despite skewed starts", async () => {
  assert.equal(REQUIRED_MS, 1_800_000);
  const pair = (duration, same = false) => {
    let index = 0;
    return dualSoak(async (record, disk) => {
      const i = index++, id = same ? "same" : "guest"+i;
      record(id, 1000*i);
      assert.equal(disk.continueWork(), true);
      record(id, 1000*i + duration);
      if (i) assert.equal(disk.continueWork(), duration < REQUIRED_MS + 1000);
      return {diskSlot:disk.slot, verifiedGuestFile:true, verifiedGuestDisk:true};
    });
  };
  const result = await pair(REQUIRED_MS + 1000);
  assert.equal(result.simultaneousBusyMs, REQUIRED_MS);
  assert.equal(result.diskSlot, "A");
  assert.equal(result.peer.diskSlot, "B");
  await assert.rejects(pair(REQUIRED_MS + 999), /Insufficient simultaneous/);
  await assert.rejects(pair(REQUIRED_MS + 1000, true), /independent guest/);
  await assert.rejects(dualSoak(async () => ({})), /Missing disk verification/);
  await assert.rejects(dualSoak(async () => { throw new Error("Lost guest"); }), /Lost guest/);
});

test("the full interval contains sixty independent 30-second checkpoints", async () => {
  let advance;
  const gate = new Promise(resolve => { advance = resolve; });
  const running = [];
  const outcome = await dualSoak(async (record, disk) => {
    running.push(at => record(disk.slot, at));
    if (running.length === 2) {
      for (let at = 0; at <= REQUIRED_MS; at += 500) {
        running.forEach(next => next(at));
        assert.equal(disk.continueWork(), at < REQUIRED_MS);
      }
      advance();
    }
    await gate;
    return {diskSlot:disk.slot, verifiedGuestFile:true, verifiedGuestDisk:true};
  });
  assert.equal(outcome.checkpoints.length, 60);
  assert.deepEqual(outcome.checkpoints[0], {elapsedMs:30000, writesA:61, writesB:61});
  assert.deepEqual(outcome.checkpoints.at(-1), {elapsedMs:1800000, writesA:3601, writesB:3601});
});
