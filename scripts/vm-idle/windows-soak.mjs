// Usage: node scripts/vm-idle/windows-soak.mjs IMAGE_DIR QEMU_EXE MINUTES NEW_REPORT.json
// Run one uninterrupted test. Never join separate CI runs into a single uptime.
import assert from "node:assert/strict";
import {createHash} from "node:crypto";
import {readFile, writeFile} from "node:fs/promises";
import {machine, version} from "node:os";
import {resolve} from "node:path";
import {pathToFileURL} from "node:url";
import {dualSoak} from "./dual-soak.mjs";
import {run} from "./qemu.mjs";
import {MAX_GAP_MS} from "../../ui/src/idle/policy.mjs";

export function validate(result, minutes) {
  assert.ok([3,288,1440].includes(minutes), "Unexpected duration");
  assert.ok(result.simultaneousBusyMs >= minutes * 60_000, "Shorter overlap than requested");
  assert.equal(result.checkpoints.length, minutes * 2, "Missing 30s checkpoints");
  let prev = {elapsedMs:0, writesA:0, writesB:0};
  for (const point of result.checkpoints) {
    assert.ok(point.elapsedMs > prev.elapsedMs && point.writesA > prev.writesA &&
      point.writesB > prev.writesB, "No forward progress");
    prev = point;
  }
  assert.ok(prev.elapsedMs >= minutes * 60_000);
  for (const guest of [result, result.peer]) {
    assert.ok(guest.sameBoot && guest.sameWorker && guest.continuousSequence &&
      guest.verifiedGuestFile && guest.verifiedGuestDisk, "Unverified guest");
    assert.ok(guest.maxBusyGapMs > 0 && guest.maxBusyGapMs <= MAX_GAP_MS, "Heartbeat gap");
    assert.ok(guest.postWakeWrites >= 5 && guest.verifiedWrites >= guest.writes + 5);
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const [image, exe, duration, report, ...rest] = process.argv.slice(2);
  assert.ok(process.platform === "win32" && image && exe && report && !rest.length);
  const minutes = Number(duration);
  assert.ok([3,288,1440].includes(minutes));
  const started = new Date().toISOString();
  const binary = resolve(exe);
  const qemuSha256 = createHash("sha256").update(await readFile(binary)).digest("hex");
  const result = await dualSoak((observe, disk) => run(resolve(image), binary, observe, disk),
    minutes * 60_000);
  validate(result, minutes);
  const meta = {started, finished:new Date().toISOString(), minutes,
    testCommit:process.env.GITHUB_SHA, build:process.env.HAVEN_QA_BUILD,
    os:version(), machine:machine(), runner:process.env.RUNNER_ARCH,
    segment:process.env.HAVEN_SEGMENT, continuous24h:minutes === 1440,
    load:"two offline Linux guests, TCG, no UI, synthetic disk writes", qemuSha256};
  console.log("ENDURANCE", JSON.stringify({...meta, simultaneousBusyMs:result.simultaneousBusyMs,
    checkpoints:result.checkpoints.length, verifiedWrites:[result.verifiedWrites, result.peer.verifiedWrites]}));
  await writeFile(report, JSON.stringify({...meta, ...result}, null, 2) + "\n", {flag:"wx"});
}
