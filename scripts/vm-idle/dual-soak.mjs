// Linux guests, offline acceptance. Each guest writes both a RAM file and
// its own raw device. Only the aggregate measurements leave the runner.
import assert from "node:assert/strict";
import {createHash} from "node:crypto";
import {readFile, writeFile} from "node:fs/promises";
import {join, resolve} from "node:path";
import {pathToFileURL} from "node:url";
import {run} from "./qemu.mjs";

export const REQUIRED_MS = 30 * 60_000;
// At two records per second, a full day needs well over a MiB.
const DEVICE_SIZE = 16 * 1024 * 1024;

export function diskFor(slot, continueWork) {
  const header = Buffer.from("HAVEN-" + slot + "\n");
  return {
    slot, continueWork,
    async prepare(tmp) {
      const contents = Buffer.alloc(DEVICE_SIZE);
      header.copy(contents);
      await writeFile(join(tmp, "work.raw"), contents, {flag:"wx", mode:0o600});
    },
    async verify(tmp, bytes, expected) {
      const data = await readFile(join(tmp, "work.raw"));
      assert.equal(data.length, DEVICE_SIZE, "Unexpected disk size");
      assert.ok(data.subarray(0, header.length).equals(header), "Wrong guest disk marker");
      assert.ok(bytes > 0 && bytes + header.length < DEVICE_SIZE, "Invalid guest log size");
      const end = header.length + bytes;
      const digest = createHash("sha256").update(data.subarray(header.length, end)).digest("hex");
      assert.equal(digest, expected, "Guest disk and observed writes differ");
      assert.ok(data.subarray(end).every(byte => byte === 0), "Unexpected trailing disk writes");
    },
  };
}

// Wait for the slower guest. Do not count boot skew or post-wake samples
// towards the interval for which both machines must be doing useful work.
export async function dualSoak(boot, requiredMs = REQUIRED_MS) {
  assert.ok(Number.isSafeInteger(requiredMs) && requiredMs > 0 && requiredMs <= 86_400_000);
  const samples = [{slot:"A"}, {slot:"B"}];
  const [a, b] = samples;
  const overlap = () => !a.id || !b.id ? 0 :
    Math.floor(Math.min(a.last,b.last) - Math.max(a.first,b.first));
  let failure;
  const checkpoints = [];
  const continueWork = () => {
    if (failure) throw failure;
    const elapsed = overlap();
    if (elapsed >= (checkpoints.length + 1) * 30_000) {
      checkpoints.push({elapsedMs:elapsed, writesA:a.writes, writesB:b.writes});
      if (checkpoints.length % 10 === 0) console.log("Busy", checkpoints.at(-1));
    }
    return elapsed < requiredMs;
  };
  const outcomes = await Promise.allSettled(samples.map(async sample => {
    try {
      const result = await boot((id, at) => {
        sample.id ??= id;
        sample.first ??= at;
        sample.last = at;
        sample.writes = (sample.writes ?? 0) + 1;
      }, diskFor(sample.slot, continueWork));
      assert.equal(result?.diskSlot, sample.slot, "Missing disk verification");
      assert.ok(result.verifiedGuestDisk && result.verifiedGuestFile, "Missing readback");
      return result;
    } catch (e) {
      failure ??= e;
      throw e;
    }
  }));
  if (failure) throw failure;
  assert.ok(a.id && b.id && a.id !== b.id, "Missing independent guest boot identifiers");
  const simultaneousBusyMs = overlap();
  assert.ok(simultaneousBusyMs >= requiredMs, "Insufficient simultaneous guest writes");
  return {...outcomes[0].value, peer:outcomes[1].value, simultaneousBusyMs, checkpoints};
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const [directory, report] = process.argv.slice(2);
  assert.ok(directory && report && process.platform === "linux",
    "Usage on Linux: node dual-soak.mjs IMAGE_DIRECTORY REPORT_JSON_PATH");
  const result = await dualSoak((observe, disk) =>
    run(resolve(directory), "qemu-system-x86_64", observe, disk));
  const summary = {commit:process.env.GITHUB_SHA, host:process.platform, arch:process.arch,
    accelerator:"tcg", guest:"linux-x86_64", network:false, ...result};
  console.log("SOAK", JSON.stringify(summary));
  await writeFile(report, JSON.stringify(summary, null, 2) + "\n", {flag:"wx"});
}
