import test from "node:test";
import assert from "node:assert/strict";
import { OpeningGate } from "./browser-opening-gate.mjs";

test("wave29: tabs created during opening drain once when gate closes", () => {
  const gate = new OpeningGate();
  gate.begin();
  gate.defer("dup");
  gate.defer("dup");
  gate.defer("gone");
  gate.forget("gone");
  assert.equal(gate.active, true);
  gate.begin();
  assert.deepEqual(gate.end(), []);
  assert.deepEqual(gate.end(), ["dup"]);
  assert.equal(gate.active, false);
  assert.deepEqual(gate.end(), []);
});
