// First-heartbeat diagnostic only. Never count as a load test.
import assert from "node:assert/strict";
import {resolve} from "node:path";
import {setTimeout as sleep} from "node:timers/promises";
import {run} from "./qemu.mjs";
import {stage} from "./scale.mjs";

const [folder, binary] = process.argv.slice(2);
assert.ok(process.env.HAVEN_BOOT_PROBE === "1" && process.platform === "win32");
let failures = 0;
for (let i = 1; i <= 6; i++) {
  const trial = await stage(5, "cold", (visit, onExit) =>
    run(resolve(folder), resolve(binary), undefined, undefined, visit, onExit), async () => ({}), async slots => {
      for (const slot of slots) {
        slot.latency.push(await slot.link.probe());
        slot.writesDuringSample = slot.link.last().seq;
      }
      await sleep(600);
      return {samples:[]};
    });
  console.log("BOOT PROBE", i, JSON.stringify(trial.diagnostics));
  if (!trial.passed) failures++;
}
assert.equal(failures, 0, "Five-way boot failures");
