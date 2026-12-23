import test from "node:test";
import assert from "node:assert/strict";
import { OwnershipRegistry } from "./browser-ownership.mjs";

test("wave11 ownership: foreign claim conflicts, same owner idempotent, tombstone blocks reuse", () => {
  const r = new OwnershipRegistry({ tombstoneCap: 2 });
  const t = r.claim("ctx-1", "profile:a", { kind: "context" });
  assert.equal(r.claim("ctx-1", "profile:a", { kind: "context" }).generation, t.generation);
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

test("wave13 adopt stealFrom transfers agent:normal but claim still conflicts and tombstone vetoes", () => {
  const r = new OwnershipRegistry();
  r.claim("tab-1", "agent:normal");
  assert.throws(() => r.claim("tab-1", "profile:a"), /duplicate/);
  assert.ok(r.adopt("tab-1", "login:x", { stealFrom: ["agent:normal"] }));
  assert.equal(r.ownerOf("tab-1"), "login:x");
  r.claim("tab-2", "agent:split", { hidden: true });
  assert.equal(r.adopt("tab-2", "login:x", { stealFrom: ["agent:normal"] }), null);
  const t = r.claim("tab-3", "agent:normal"); r.release(t);
  assert.equal(r.adopt("tab-3", "login:x", { stealFrom: ["agent:normal"] }), null);
});

test("wave18 ownership: same owner kind mismatch conflicts (target==context)", () => {
  const r = new OwnershipRegistry();
  r.claim("id-1", "profile:a", { kind: "context" });
  assert.throws(() => r.claim("id-1", "profile:a", { kind: "target" }), /duplicate/);
  assert.ok(r.claim("id-1", "profile:a", { kind: "context" }));
});
