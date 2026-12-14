import test from "node:test";
import assert from "node:assert/strict";
import { desktopSource } from "./desktop-picker/source.mjs";

const base = "/desktop-picker";
const id = "b".repeat(24);
const rows = [{ id: "default", label: "Work", number: 0 }, { id, label: "Work", number: 2 }];
const initial = { rows, revision: "a".repeat(64), last: "default" };
const saved = { rows, revision: "c".repeat(64), last: id };
const job = { id: "1a2b3c4d5e6f", target: id, running: true };
function harness(answers, check = () => {}) {
  const shown = [], calls = [];
  const source = desktopSource({
    async call(...args) { calls.push(args); return answers.shift(); },
    current: () => null, present: row => shown.push(row), delay: async () => {}, tr: x => x, check,
  });
  return { source, calls, shown };
}

test("open uses the exact instance, waits for its own job, and reads the saved result", async () => {
  const { source, calls, shown } = harness([initial, job, { ...job, running: false }, saved]);
  const snapshot = await source.read();
  assert.equal(snapshot.current, null);
  assert.match(snapshot.rows[0].detail, /上次使用/);
  assert.equal(snapshot.rows[1].code, "02");
  assert.equal((await source.open(id)).current, id);
  assert.deepEqual(calls, [[base], [base + "/" + id, { revision: initial.revision }], ["/agent/jobs/" + job.id], [base]]);
  assert.deepEqual(shown, [rows[1]]);
});

test("no presentation after failed, superseded, malformed, or unconfirmed launches", async () => {
  for (const change of [{ error: "failed" }, { canceled: true }, { superseded_by: "other" }, { target: "default" }, { id: "000000000000" }, { running: null }, {}]) {
    const { source, shown } = harness([initial, job, { ...job, running: false, ...change }, initial]);
    await source.read();
    await assert.rejects(source.open(id));
    assert.deepEqual(shown, []);
  }
});

test("closing the window or changing connections stops polling before a second request", async () => {
  let checks = 0;
  const { source, shown, calls } = harness([initial, job], () => { if (++checks === 5) throw Error("disconnected"); });
  await source.read();
  await assert.rejects(source.open(id), /disconnected/);
  assert.equal(calls.length, 2);
  assert.deepEqual(shown, []);
});

test("invalid IDs, duplicates and foreign last selections are rejected before launch", async () => {
  for (const data of [
    { ...initial, rows: [{ ...rows[1], id: "../bad" }] },
    { ...initial, rows: rows.concat(rows[0]) }, { ...initial, last: "f".repeat(24) },
    { ...initial, revision: "" }, { ...initial, rows: [null] },
  ]) {
    const { source, calls } = harness([data]);
    await assert.rejects(source.read());
    await assert.rejects(source.open(id));
    assert.equal(calls.length, 1);
  }
});
