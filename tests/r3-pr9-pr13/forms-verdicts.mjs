// R3 #13 / PR #19 independent check (test branch only, not for merging).
//
// Reads the JSON files render-forms.mjs wrote and judges each scenario against
// the expected behaviour. A failure means the problem is still there; a missing
// file or a scenario that stopped early is reported as not run, never as a pass.
//
// Usage: node forms-verdicts.mjs <dir> <prefix>
//   reads <dir>/<prefix>-<scenario>.json for every scenario below
import { readFileSync, existsSync } from "node:fs";
import { join } from "node:path";

const [dir, prefix] = process.argv.slice(2);
if (!dir || !prefix) {
  console.error("usage: node forms-verdicts.mjs <dir> <prefix>");
  process.exit(2);
}

const filled = (step) => (step?.fields || []).some((f) => f.filled);
const boundaryErrors = (r) => r.errors.filter((e) => /boundary|uncaught/.test(e));
const last = (r) => r.steps.at(-1);

const checks = {
  "switch-login": (r) => [
    [r.steps.length === 2, "both steps recorded"],
    [filled(r.steps[0]), "A's password was typed"],
    [!filled(last(r)), "after B's status no field still holds A's input"],
  ],
  "switch-recovery": (r) => [
    [r.steps.length === 2, "both steps recorded"],
    [r.steps[0].recoveryForm && filled(r.steps[0]), "A's recovery form was filled"],
    [!filled(last(r)), "after B's status no field still holds A's recovery input"],
  ],
  "renew-401": (r) => [
    [r.steps.length === 2, "both steps recorded"],
    [!last(r).boundary && boundaryErrors(r).length === 0, "the 401 does not crash into the error page"],
    [r.bridgeCalls.includes("refreshSession"), "a session renewal was tried"],
    [/会话已失效/.test(last(r).text), "the page says the session ended"],
    [!filled(last(r)), "no recovery input stays on screen"],
  ],
  "plain-401": (r) => [
    [r.steps.length === 2, "both steps recorded"],
    [!last(r).boundary && boundaryErrors(r).length === 0, "the 401 does not crash into the error page"],
    [/会话已失效/.test(last(r).text), "the page says the session ended"],
    [!filled(last(r)), "no recovery input stays on screen"],
  ],
  "single-423": (r) => [
    [r.steps.length === 2, "both steps recorded"],
    [!last(r).boundary && boundaryErrors(r).length === 0, "no crash"],
    [last(r).recoveryForm && filled(last(r)), "one 423 for the same account keeps the recovery form and its input"],
  ],
  "lock-401": (r) => [
    [r.steps.length === 2, "both steps recorded"],
    [!last(r).boundary && boundaryErrors(r).length === 0, "no crash"],
    [/会话已失效/.test(last(r).text), "the page says the session ended"],
  ],
  "same-login": (r) => [
    [r.steps.length === 2, "both steps recorded"],
    [(last(r).reads || 0) >= 2, "at least two more status reads happened"],
    [last(r).loginForm && filled(last(r)), "routine reads for the same account keep the typed password"],
  ],
  "same-recovery": (r) => [
    [r.steps.length === 2, "both steps recorded"],
    [(last(r).reads || 0) >= 2, "at least two more status reads happened"],
    [last(r).recoveryForm && filled(last(r)), "routine reads for the same account keep the recovery form and its input"],
  ],
  "switch-back-login": (r) => [
    [r.steps.length === 3, "all steps recorded"],
    [!filled(r.steps[1]), "B's screen does not hold A's input"],
    [!filled(last(r)), "A's earlier input does not come back after the switch back"],
  ],
  "offline-login": (r) => [
    [r.steps.length === 3, "all steps recorded"],
    [!r.steps.some((s) => s.boundary) && boundaryErrors(r).length === 0, "no crash while offline"],
    [!/R3 工作台/.test(r.steps[1].text) && !/R3 工作台/.test(last(r).text), "the workspace never shows"],
    [last(r).loginForm && filled(last(r)), "a lost connection for the same account keeps the typed password"],
  ],
  "423-then-switch": (r) => [
    [r.steps.length === 2, "both steps recorded"],
    [!last(r).boundary && boundaryErrors(r).length === 0, "no crash"],
    [!filled(last(r)), "after the 423 and B's status no field holds A's input"],
  ],
};

let failed = 0;
let notRun = 0;
for (const [scenario, check] of Object.entries(checks)) {
  const path = join(dir, `${prefix}-${scenario}.json`);
  if (!existsSync(path)) { notRun++; console.log(`NOT RUN  ${scenario}: no result file`); continue; }
  const r = JSON.parse(readFileSync(path, "utf8"));
  if (r.problems.length) { notRun++; console.log(`NOT RUN  ${scenario}: ${r.problems.join("; ")}`); continue; }
  const misses = check(r).filter(([ok]) => !ok).map(([, what]) => what);
  if (misses.length) { failed++; console.log(`FAIL     ${scenario}: ${misses.join("; ")}`); }
  else console.log(`PASS     ${scenario}`);
}
const total = Object.keys(checks).length;
console.log(`# scenarios ${total} pass ${total - failed - notRun} fail ${failed} not-run ${notRun}`);
process.exit(failed || notRun ? 1 : 0);
