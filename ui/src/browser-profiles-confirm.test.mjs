import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

test("BrowserProfilesPanel passes body and confirm keys expected by main confirm dialog", () => {
  const src = readFileSync(new URL("./browser-profiles.jsx", import.meta.url), "utf8");
  const main = readFileSync(new URL("./main.jsx", import.meta.url), "utf8");

  const confirmCalls = [...src.matchAll(/onConfirm\?\.\(\{([\s\S]*?)\}\)/g)].map(m => m[1]);
  assert.ok(confirmCalls.length >= 2, "expected rotate and delete onConfirm calls");
  for (const call of confirmCalls) {
    assert.match(call, /\bbody\s*:/, `missing body in onConfirm payload:\n${call}`);
    assert.match(call, /\bconfirm\s*:/, `missing confirm in onConfirm payload:\n${call}`);
    assert.doesNotMatch(call, /\bmessage\s*:/, `unexpected message key:\n${call}`);
    assert.doesNotMatch(call, /\bconfirmLabel\s*:/, `unexpected confirmLabel key:\n${call}`);
  }
  assert.match(main, /dialog\.body\s*\?\?\s*dialog\.message/);
  assert.match(main, /dialog\.confirm\s*\?\?\s*dialog\.confirmLabel/);
});
