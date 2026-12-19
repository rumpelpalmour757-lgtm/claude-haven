import {test} from "node:test";
import assert from "node:assert/strict";
import {PassThrough} from "node:stream";
import {bounded, monitor, parseBeat, exercisePair} from "./qemu.mjs";
import {exercise} from "./exercise.mjs";

function fixture(reply) {
  const input = new PassThrough(), output = new PassThrough();
  const qmp = monitor(input, output);
  output.on("data", data => {
    const {execute, id} = JSON.parse(data);
    input.write('{"event":"TEST"}\r\n');
    input.write(JSON.stringify(reply({execute, id})) + "\r\n");
  });
  input.write('{"QMP":{}}\r\n');
  return qmp;
}

test("QMP checks IDs and consumes events interleaved with replies", async () => {
  let state = "running";
  const qmp = fixture(({execute, id}) => {
    if (execute === "stop") state = "paused";
    if (execute === "cont") state = "running";
    return {id, return:execute === "query-status" ? {status:state} : {}};
  });
  await qmp.start();
  await qmp.pause();
  assert.equal(await qmp.status(), "paused");
  await qmp.resume();
  assert.equal(await qmp.status(), "running");
});

test("reject errors, stale replies, and hung operations", async () => {
  await assert.rejects(fixture(({id}) => ({id, error:{}})).start(), /request failed/);
  await assert.rejects(fixture(() => ({id:0, return:{}})).start(), /response ID/);
  await assert.rejects(bounded(new Promise(() => {}), 5, "test"), /timed out/);
});

test("parse only the full guest heartbeat", () => {
  const boot = "00000000-0000-0000-0000-000000000001";
  const line = "BEAT " + boot + " 2 1 busy";
  assert.deepEqual(parseBeat(line), {boot, pid:2, seq:1, mode:"busy"});
  assert.equal(parseBeat("log " + line), null);
  assert.equal(parseBeat(line + "x"), null);
});

for (const [name, change, pattern] of [
  ["boot replaced", {boot:"other"}, /rebooted/],
  ["worker replaced", {pid:27}, /worker restarted/],
  ["sequence skipped", {seq:3}, /lost or repeated/],
  ["sequence repeated", {seq:1}, /lost or repeated/],
  ["unauthorized idle", {mode:"quiet"}, /changed mode/],
]) {
  test("reject " + name, async () => {
    const first = {boot:"guest", pid:2, seq:1, mode:"busy"};
    const guest = {check(){}, onBeat(callback){
      callback(first);
      callback({...first, seq:2, ...change});
    }};
    await assert.rejects(exercise(guest), pattern);
  });
}

test("dual acceptance requires overlapping activity and distinct guest boots", async () => {
  const pair = (offset, duplicate = false) => {
    let index = 0;
    return exercisePair(async record => {
      const i = index++, id = duplicate ? "same" : "vm" + i;
      record(id, i * offset);
      record(id, i * offset + 61000);
      record(id, i * offset + 260000); // post-wake cannot inflate the overlap
      return {worker:i};
    });
  };
  assert.deepEqual(await pair(1000), {worker:0, peer:{worker:1}, simultaneousBusyMs:60000});
  await assert.rejects(pair(1000,true), /independent guest/);
  await assert.rejects(pair(32000), /simultaneous guest/);
  await assert.rejects(exercisePair(async () => { throw new Error("missing VM"); }), /missing VM/);
});
