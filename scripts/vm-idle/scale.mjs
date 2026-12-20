// Offline acceptance only. Linux guests use the project's Windows x64 QEMU
// build. Report the command round trip separately from UI/input latency.
import assert from "node:assert/strict";
import {execFile} from "node:child_process";
import {createHash} from "node:crypto";
import {readFile, writeFile} from "node:fs/promises";
import {cpus, release, totalmem} from "node:os";
import {resolve} from "node:path";
import {setTimeout as sleep} from "node:timers/promises";
import {fileURLToPath, pathToFileURL} from "node:url";
import {promisify} from "node:util";
import {MAX_GAP_MS} from "../../ui/src/idle/policy.mjs";
import {run, bounded} from "./qemu.mjs";

const hash = bytes => createHash("sha256").update(bytes).digest("hex");
const probeDigest = hash(Buffer.alloc(256 * 1024));
const round = n => Math.round(n * 100) / 100;
const mib = n => round(n / 1048576);
const sizes = [1, 2, 3, 5];
const script = fileURLToPath(new URL("./scale-sampler.ps1", import.meta.url));

export function distribution(data) {
  const sorted = [...data].sort((a,b) => a - b);
  assert.ok(sorted.length && sorted.every(n => Number.isFinite(n) && n >= 0));
  const pick = p => round(sorted[Math.ceil(p * sorted.length) - 1]);
  return {n:sorted.length, p50:pick(0.50), p95:pick(0.95), max:pick(1)};
}

export function summarize(samples, guests, cores) {
  assert.ok(Number.isInteger(cores) && cores > 0);
  assert.equal(samples.length, 31);
  const pct = [];
  for (const [i, s] of samples.entries()) {
    assert.equal(s.guests, guests);
    assert.ok([s.ms,s.cpuMs,s.workingBytes,s.privateBytes].every(Number.isFinite));
    assert.ok(s.ms >= 0 && s.cpuMs >= 0 && s.workingBytes > 0 && s.privateBytes > 0);
    if (i === 0) continue;
    const prev = samples[i - 1];
    assert.ok(s.ms > prev.ms && s.cpuMs >= prev.cpuMs);
    pct.push(100 * (s.cpuMs - prev.cpuMs) / (s.ms - prev.ms) / cores);
  }
  const last = samples.at(-1);
  const elapsedMs = last.ms - samples[0].ms;
  assert.ok(elapsedMs >= 29500, "Short CPU sample interval");
  const coreEquivalents = (last.cpuMs - samples[0].cpuMs) / elapsedMs;
  return {
    elapsedMs, avgCpuCores:round(coreEquivalents), avgHostCpuPct:round(coreEquivalents * 100 / cores),
    cpuPct:distribution(pct),
    workingSetMiB:distribution(samples.map(s => mib(s.workingBytes))),
    privateCommitMiB:distribution(samples.map(s => mib(s.privateBytes))),
  };
}

export function checkGroup(slots, count) {
  assert.equal(slots.length, count);
  for (const field of ["boot","hostPid"]) {
    const ids = slots.map(s => s[field]);
    assert.ok(ids.every(Boolean));
    assert.equal(new Set(ids).size, count, "Guests must be independent");
  }
}

async function collect(pids) {
  const {stdout} = await promisify(execFile)("pwsh.exe", [
    "-NoProfile","-NonInteractive","-File",script,"-ProcessList",pids.join(","),
  ], {windowsHide:true,timeout:65000});
  return stdout.trim().split(/\r?\n/).map(s => JSON.parse(s));
}

async function memory() {
  const {stdout} = await promisify(execFile)("pwsh.exe", [
    "-NoProfile","-NonInteractive","-File",script,"-Memory",
  ], {windowsHide:true,timeout:15000});
  return JSON.parse(stdout);
}

export function channel(vm, index, now = () => performance.now()) {
  let previous, pending, failure, id = 0, worstGap = 0;
  function check() {
    vm.check();
    if (failure) throw failure;
    if (previous && now() - previous.at > MAX_GAP_MS) throw new Error("Guest heartbeat stopped");
  }
  vm.onBeat(({boot,pid,seq,mode}) => {
    if (failure) return;
    const at = now();
    if (!boot || !Number.isSafeInteger(pid) || pid <= 0 || mode !== "busy" ||
        seq !== (previous?.seq ?? 0) + 1 ||
        (previous && (boot !== previous.boot || pid !== previous.pid))) {
      failure = new Error("Guest restart or discontinuous writes");
      return;
    }
    if (previous) worstGap = Math.max(worstGap, at - previous.at);
    previous = {at,boot,pid,seq};
  });
  vm.onProbe(line => {
    if (!pending || line !== pending.expected) {
      failure = new Error("Wrong guest response, digest or sequence");
      pending?.reject(failure);
    } else {
      pending.resolve(now() - pending.start);
    }
    pending = undefined;
  });
  async function probe() {
    check();
    assert.ok(!pending);
    const tag = "probe-" + index + "-" + (++id);
    const d = Promise.withResolvers();
    pending = {...d, start:now(), expected:"PROBE " + tag + " " + probeDigest};
    vm.mode(tag);
    return bounded(d.promise, 8000, "Guest probe");
  }
  return {check, probe, last:() => previous, worstGap:() => worstGap};
}

async function sampleGroup(slots, count) {
  checkGroup(slots, count);
  await Promise.all(slots.map(s => s.link.probe())); // populate guest data once
  let finished = false;
  const meter = collect(slots.map(s => s.hostPid)).finally(() => { finished = true; });
  const workers = slots.map(async s => {
    const before = s.link.last().seq;
    do {
      const start = performance.now();
      s.latency.push(await s.link.probe());
      await sleep(Math.max(0, 250 - (performance.now() - start)));
    } while (!finished);
    s.link.check();
    s.writesDuringSample = s.link.last().seq - before;
    assert.ok(s.writesDuringSample > 0 && s.latency.length >= 20, "Insufficient activity");
  });
  const [samples] = await Promise.all([meter, ...workers]);
  return {samples, ...summarize(samples, count, cpus().length)};
}

// Restrict CI diagnostics to known errors and numerical counters. No process
// names, identifiers, paths, command output or raw serial lines are exported.
function reason(error) {
  if (/^E[A-Z_]+$/.test(error.code)) return error.code;
  if (/^(?:Guest |A guest |QMP |Serial |Test guest |Wrong guest |In-guest |Unexpected |Insufficient |Short CPU |Reading back )[A-Za-z -]+$/.test(error.message)) return error.message;
  return "Scale check failed";
}

export async function stage(count, launch, boot, snapshot = memory, measure = sampleGroup) {
  const ready = Promise.withResolvers();
  const slots = Array.from({length:count}, (_,i) => ({
    latency:[], gate:Promise.withResolvers(), trace:{slot:i+1},
  }));
  const diagnostics = {slots:slots.map(s => s.trace)};
  // Even an early spawn failure can precede the first ready worker.
  ready.promise.catch(() => {});
  let arrived = 0, running = 0, failed, memoryCheck;
  const groupStart = performance.now();
  slots[0].gate.resolve();
  const tasks = slots.map(async (slot, index) => {
    if (launch === "staggered") await slot.gate.promise;
    if (failed) return;
    const started = performance.now();
    const trace = slot.trace;
    trace.startMs = round(started - groupStart);
    try {
      return await boot(async vm => {
        slot.hostPid = vm.hostPid;
        trace.qmpReadyMs = round(performance.now() - started);
        const link = slot.link = channel(vm, index);
        await vm.start();
        trace.resumedMs = round(performance.now() - started);
        if (++running === count) {
          memoryCheck = snapshot().then(stats => { diagnostics.afterResume = stats; },
            () => { diagnostics.memoryError = true; });
        }
        while (!link.last()) {
          link.check();
          if (performance.now() - started > 180000) throw new Error("Guest boot timed out");
          await sleep(50);
        }
        slot.boot = link.last().boot;
        slot.firstBeatMs = trace.firstBeatMs = round(link.last().at - started);
        assert.equal(await vm.status(), "running");
        trace.running = true;
        slots[index+1]?.gate.resolve();
        if (++arrived === count) {
          await memoryCheck;
          ready.resolve(measure(slots,count));
        }
        await ready.promise;
        link.check();
        return {slot:index + 1, firstBeatMs:slot.firstBeatMs, writesDuringSample:slot.writesDuringSample,
          maxGapMs:round(link.worstGap()), probeMs:distribution(slot.latency)};
      }, exit => { trace.unexpectedExit = exit; });
    } catch (error) {
      trace.failedMs = round(performance.now() - started);
      trace.error = reason(error);
      if (!failed) {
        failed = error;
        diagnostics.failedSlot = index + 1;
        ready.reject(error);
        for (const s of slots) s.gate.resolve();
      }
      throw error;
    }
  });
  const results = await Promise.allSettled(tasks);
  await memoryCheck;
  if (failed) return {count, launch, passed:false, error:reason(failed), diagnostics};
  const {samples,...resources} = await ready.promise;
  const guests = results.map(r => r.value);
  const passed = guests.every(g => g.verifiedGuestFile && g.maxGapMs <= MAX_GAP_MS);
  return {count, launch, passed, diagnostics, ...resources, guests, samples,
    ...(!passed ? {error:"A guest missed the heartbeat bound or lost writes"} : {}),
    firstBeatMs:distribution(slots.map(s => s.firstBeatMs)),
    probeMs:distribution(slots.flatMap(s => s.latency))};
}

// Keep the simultaneous cold-start result independent of a second five-VM
// run. Both must pass the exact same overlap, activity and readback checks.
export async function sweep(execute, record, coldRepeats = 1) {
  assert.ok([1,4].includes(coldRepeats));
  let passed = true;
  for (const [count, launch] of [...sizes.map(n => [n,"cold"]), ...Array.from({length:coldRepeats-1}, () => [5,"cold"]), [5,"staggered"]]) {
    let stageResult;
    try {
      stageResult = await execute(count, launch);
    } catch (error) {
      stageResult = {count, launch, passed:false, error:reason(error)};
    }
    if (!stageResult.passed) passed = false;
    await record(stageResult);
  }
  return passed;
}

async function main([directory, executable, report, ...extra]) {
  assert.equal(process.platform, "win32");
  assert.ok(directory && executable && report && !extra.length);
  const binary = resolve(executable);
  const coldRepeats = Number(process.env.HAVEN_REPEAT_COLD ?? 1);
  assert.ok([1,4].includes(coldRepeats));
  assert.equal(process.env.HAVEN_VERIFY_WHPX, "1");
  const result = {cpuModel:process.env.HAVEN_TEST_CPU, commit:process.env.GITHUB_SHA, runtimeCommit:process.env.HAVEN_QA_BUILD,
    host:process.platform, release:release(), logicalCpus:cpus().length, totalMiB:mib(totalmem()),
    qemuSha256:hash(await readFile(binary)), baseline:await memory().catch(() => null),
    guest:"Linux x64, 512 MiB, 1 vCPU, WHPX, Q35, kernel-irqchip=off, no NIC, no shared disk",
    load:"2 guest file writes/s and up to 4 serial request + 256 KiB SHA-256 replies/s per guest",
    stageSizes:[...sizes,...Array(coldRepeats).fill(5)], stages:[]};
  console.log("SCALE-HOST", JSON.stringify(result));
  const passed = await sweep((count, launch) => {
    console.log("Starting offline guest group", count, launch);
    return stage(count, launch, (visit, onExit) =>
      run(resolve(directory), binary, undefined, undefined, visit, onExit, "whpx-scale"));
  }, async ({samples,...summary}) => {
    console.log("SCALE", JSON.stringify(summary));
    result.stages.push({...summary,samples});
    await writeFile(report, JSON.stringify(result,null,2) + "\n");
  }, coldRepeats);
  assert.ok(passed, "One or more required guest groups failed");
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  main(process.argv.slice(2)).catch(error => { console.error(error.message); process.exitCode = 1; });
}
