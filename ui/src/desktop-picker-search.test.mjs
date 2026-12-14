import { test } from "node:test";
import assert from "node:assert/strict";
import { matchRows } from "./desktop-picker/match.mjs";
import { createModel } from "./desktop-picker/model.mjs";

const sampleRows = Object.freeze([
  Object.freeze({ id: "item-01", code: "01", label: "沿海观测", detail: "北区 · 24 条记录" }),
  Object.freeze({ id: "item-02", code: "02", label: "<b>示例</b> & [测试].*", detail: "特殊符号" }),
  Object.freeze({ id: "item-03", code: "03", label: "沿海观测", detail: "南区 · 31 条记录" }),
  Object.freeze({ id: "item-04", code: "04", label: "旧城街道", detail: "东区 · 8 条记录", disabled: true }),
  Object.freeze({ id: "item-05", code: "05", label: "Field Notes", detail: "Lab 99" })
]);

test("matchRows handles empty, whitespace, null, undefined, and non-array inputs safely", () => {
  for (const q of ["", "   ", "\t\n ", null, undefined]) {
    const out = matchRows(sampleRows, q);
    assert.deepEqual(out.map(r => r.id), sampleRows.map(r => r.id));
    out.forEach((row, idx) => assert.equal(row, sampleRows[idx]));
  }
  assert.deepEqual(matchRows(null, "01"), []);
  assert.deepEqual(matchRows(undefined, "01"), []);
});

test("matchRows matches literal special characters and HTML text without regex or id/detail leakage", () => {
  assert.deepEqual(matchRows(sampleRows, "<b>").map(r => r.id), ["item-02"]);
  assert.deepEqual(matchRows(sampleRows, "[测试].*").map(r => r.id), ["item-02"]);
  assert.deepEqual(matchRows(sampleRows, ".*").map(r => r.id), ["item-02"]);
  assert.deepEqual(matchRows(sampleRows, "(").map(r => r.id), []);
  assert.deepEqual(matchRows(sampleRows, "\\").map(r => r.id), []);
  // detail and id must not match
  assert.deepEqual(matchRows(sampleRows, "item-01"), []);
  assert.deepEqual(matchRows(sampleRows, "南区"), []);
  assert.deepEqual(matchRows(sampleRows, "Lab 99"), []);
});

test("matchRows preserves duplicate labels, order, object identity, and disabled rows", () => {
  const dup = matchRows(sampleRows, "  沿海观测 ");
  assert.deepEqual(dup.map(r => r.id), ["item-01", "item-03"]);
  assert.equal(dup[0], sampleRows[0]);
  assert.equal(dup[1], sampleRows[2]);

  const disabled = matchRows(sampleRows, "04");
  assert.equal(disabled.length, 1);
  assert.equal(disabled[0], sampleRows[3]);
  assert.equal(disabled[0].disabled, true);
});

test("matchRows does not match across code and label boundary and handles missing code", () => {
  const rows = Object.freeze([
    Object.freeze({ id: "a", code: "12", label: "34Alpha" }),
    Object.freeze({ id: "b", label: "NoCodeItem" })
  ]);
  assert.deepEqual(matchRows(rows, "23"), []);
  assert.deepEqual(matchRows(rows, "nocode").map(r => r.id), ["b"]);
});

test("filtering hides choice without mutating model state or auto-selecting visible rows", async () => {
  const m = createModel({
    read: async () => ({ rows: sampleRows, current: "item-01" }),
    open: async id => ({ rows: sampleRows, current: id })
  });
  await m.refresh();
  assert.equal(m.select("item-03"), true);
  const filtered = matchRows(m.get().rows, "field");
  assert.deepEqual(filtered.map(r => r.id), ["item-05"]);
  // Selected item is hidden from filtered results; model choice stays item-03 and current stays item-01
  assert.equal(filtered.some(r => r.id === m.get().choice), false);
  assert.equal(m.get().choice, "item-03");
  assert.equal(m.get().current, "item-01");
});

test("duplicate-label open failure preserves selection and current until explicit retry confirms", async () => {
  let attempts = 0;
  const m = createModel({
    read: async () => ({ rows: sampleRows, current: "item-01" }),
    open: async id => {
      attempts++;
      if (attempts === 1) throw Error("network");
      if (attempts === 2) return { rows: sampleRows, current: "item-01" }; // mismatched confirmation
      return { rows: sampleRows, current: id };
    }
  });
  await m.refresh();
  assert.equal(m.select("item-03"), true);
  assert.equal(await m.open(), false);
  assert.equal(m.get().problem, "open");
  assert.equal(m.get().current, "item-01");
  assert.equal(m.get().choice, "item-03");
  // Mismatched confirmation must also be rejected
  assert.equal(await m.open(), false);
  assert.equal(m.get().problem, "open");
  assert.equal(m.get().current, "item-01");
  assert.equal(m.get().choice, "item-03");
  // Third explicit retry returns matching confirmation
  assert.equal(await m.open(), true);
  assert.equal(m.get().problem, "");
  assert.equal(m.get().current, "item-03");
  assert.equal(m.get().choice, null);
});
