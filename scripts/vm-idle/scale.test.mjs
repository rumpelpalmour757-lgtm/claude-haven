import assert from "node:assert/strict";
import {createHash} from "node:crypto";
import {PassThrough} from "node:stream";
import {test} from "node:test";
import {serialLines} from "./qemu.mjs";
import {channel, checkGroup, distribution, summarize} from "./scale.mjs";

test("serial reset is reported to the guest monitor without crashing readline", async () => {
  const socket = new PassThrough();
  const reset = Object.assign(new Error("fixture reset"), {code:"ECONNRESET"});
  const lines = [], failures = [];
  const reader = serialLines(socket, err => failures.push(err));
  reader.on("line", s => lines.push(s));
  const closed = new Promise(resolve => socket.once("close", resolve));
  socket.write("first\npartial");
  socket.destroy(reset);
  await closed;
  reader.close();
  assert.deepEqual(lines, ["first"]);
  assert.deepEqual(failures, [reset]);
});

test("CPU uses the exact wall interval and memory uses the total working set", () => {
  const samples = Array.from({length:31}, (_, i) => ({ms:500 + i*1000, guests:3, cpuMs:60 + i*1500,
    workingBytes:300*1048576, privateBytes:475*1048576}));
  const result = summarize(samples,3,4);
  assert.equal(result.avgCpuCores,1.5);
  assert.equal(result.avgHostCpuPct,37.5);
  assert.equal(result.workingSetMiB.p50,300);
  assert.equal(result.privateCommitMiB.max,475);
  assert.throws(() => summarize(samples.slice(1),3,4));
  assert.throws(() => summarize(samples,2,4));
  samples[10].cpuMs = 0;
  assert.throws(() => summarize(samples,3,4));
  assert.deepEqual(distribution([4,5,1,8,3]),{n:5,p50:4,p95:8,max:8});
});

test("every guest needs a distinct boot and host process", () => {
  const a = {boot:"a",hostPid:7}, b = {boot:"b",hostPid:8};
  checkGroup([a,b],2);
  assert.throws(() => checkGroup([a,b],3));
  assert.throws(() => checkGroup([a,{...b,boot:a.boot}],2));
  assert.throws(() => checkGroup([a,{...b,hostPid:a.hostPid}],2));
});

function fixture() {
  let now = 10;
  const digest = createHash("sha256").update(Buffer.alloc(262144)).digest("hex");
  const vm = {
    check() {},
    onBeat(fn) { this.beat = fn; },
    onProbe(fn) { this.reply = fn; },
    mode(tag) { now += 22; this.reply("PROBE " + tag + " " + digest); },
  };
  const link = channel(vm, 2, () => now);
  return {vm,link};
}

test("probe must return the current guest tag and the digest of the expected payload", async () => {
  const {vm,link} = fixture();
  assert.equal(await link.probe(),22);
  vm.mode = () => vm.reply("PROBE probe-1-2 wrong");
  await assert.rejects(link.probe(), /Wrong guest/);
  assert.throws(link.check, /Wrong guest/);
});

test("lost heartbeat, duplicated write or guest restart aborts the sample", () => {
  const beat = {boot:"one",pid:2,seq:1,mode:"busy"};
  for (const patch of [{boot:"two"},{pid:9},{seq:1},{seq:3},{mode:"quiet"}]) {
    const {vm,link} = fixture();
    vm.beat(beat);
    vm.beat({...beat,seq:2,...patch});
    assert.throws(link.check, /restart or discontinuous/);
  }
});
