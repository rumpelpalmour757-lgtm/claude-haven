import assert from "node:assert/strict";
import {createHash} from "node:crypto";
import {PassThrough} from "node:stream";
import {test} from "node:test";
import {machineFor, guestCommandLine, serialLines} from "./qemu.mjs";
import {channel, checkGroup, distribution, summarize, stage, sweep} from "./scale.mjs";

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

test("failed cold group is retained and cannot be hidden by a staggered pass", async () => {
  const recorded = [];
  assert.equal(await sweep(async (count,launch) => {
    if (count === 5 && launch === "cold") throw new Error("private stderr text");
    return {count,launch,passed:true};
  }, row => recorded.push(row)), false);
  assert.deepEqual(recorded.map(r => [r.count,r.launch,r.passed]), [
    [1,"cold",true],[2,"cold",true],[3,"cold",true],[5,"cold",false],[5,"staggered",true],
  ]);
  assert.equal(recorded[3].error,"Scale check failed");
});

test("both five-VM launch modes hold every guest for the same full measurement", async () => {
  for (const launch of ["cold","staggered"]) {
    let active = 0, resumed = 0;
    const events = [];
    const result = await stage(5,launch,async visit => {
      const n = ++active;
      events.push("spawn"+n);
      try {
        const guest = await visit({
          hostPid:n, onBeat(fn) { this.beat=fn; }, onProbe() {}, check() {},
          async start() {
            await Promise.resolve();
            this.beat({boot:String(n),pid:1,seq:1,mode:"busy"});
            resumed++;
          },
          async status() { events.push("ready"+n); return "running"; },
        });
        return {...guest, verifiedGuestFile:true};
      } finally { active--; }
    }, async () => ({commitLimitMiB:8192}), async (slots,count) => {
      assert.equal(active,5);
      assert.equal(resumed,5);
      checkGroup(slots,count);
      for (const slot of slots) slot.latency.push(12);
      return {samples:[]};
    });
    assert.equal(active,0);
    assert.equal(result.passed,true);
    assert.equal(result.diagnostics.afterResume.commitLimitMiB,8192);
    assert.equal(events[1],launch === "staggered" ? "ready1" : "spawn2");
  }
});

test("a failed staggered launch releases waiting peers without launching more", async () => {
  let starts=0;
  const result = await stage(5,"staggered",async (_visit, onExit) => {
    ++starts;
    onExit({code:1,signal:null});
    throw Object.assign(new Error("private stderr text"), {code:"ECONNRESET"});
  });
  assert.equal(result.passed,false);
  assert.equal(starts,1);
  assert.equal(result.error,"ECONNRESET");
  assert.equal(result.diagnostics.slots[0].unexpectedExit.code,1);
});

test("repeat cold five-VM boots on the same host without masking failures", async () => {
  const order = [];
  const passed = await sweep(async (count, launch) => {
    order.push([count,launch]);
    return {passed:order.length !== 5};
  }, async () => {}, 4);
  assert.equal(passed,false);
  assert.deepEqual(order,[[1,"cold"],[2,"cold"],[3,"cold"],[5,"cold"],[5,"cold"],[5,"cold"],[5,"cold"],[5,"staggered"]]);
});

test("only the single-core diskless scale guest changes the interrupt path", () => {
  const original = "console=ttyS0,115200 quiet panic=-1 rdinit=/init";
  assert.equal(guestCommandLine(), original);
  assert.equal(guestCommandLine(undefined, {}), original);
  assert.equal(guestCommandLine("diskless-scale"), original + " noapic");
  assert.throws(() => guestCommandLine("diskless-scale", {}));
  assert.throws(() => guestCommandLine("unrecognized"));
});

test("the Windows hardware probe uses Q35 without changing timer selection", () => {
  assert.equal(guestCommandLine("whpx-scale"), guestCommandLine());
  assert.deepEqual(machineFor("whpx-scale", "qemu64,+ssse3,+sse4.1"), ["-machine", "q35,accel=whpx,kernel-irqchip=off", "-cpu", "qemu64,+ssse3,+sse4.1"]);
  assert.throws(() => machineFor("whpx-scale", "qemu64,other"));
  assert.throws(() => machineFor("whpx-scale", undefined));
  assert.deepEqual(machineFor(), ["-machine", "pc,accel=tcg"]);
});
