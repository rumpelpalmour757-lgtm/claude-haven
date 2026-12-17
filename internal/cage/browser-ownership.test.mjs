import test from "node:test";
import assert from "node:assert/strict";
import { OwnershipRegistry } from "./browser-ownership.mjs";

test("wave11 ownership: foreign claim conflicts, same owner idempotent, tombstone blocks reuse", () => {
  const r = new OwnershipRegistry({ tombstoneCap: 2 });
  const t = r.claim("ctx-1", "profile:a", { kind: "context" });
  assert.equal(r.claim("ctx-1", "profile:a").generation, t.generation);
  assert.throws(() => r.claim("ctx-1", "login:x"), /duplicate/);
  assert.equal(r.adopt("ctx-1", "private"), null);
  assert.equal(r.release({ id: "ctx-1", owner: "login:x", generation: t.generation }), false);
  assert.equal(r.release(t), true);
  assert.throws(() => r.claim("ctx-1", "private"), /duplicate/);
  const h = r.claim("ctx-2", "audit:1", { hidden: true });
  assert.equal(r.isHidden("ctx-2"), true);
  r.release(h, { tombstone: false });
  assert.equal(r.isHidden("ctx-2"), false);
});
