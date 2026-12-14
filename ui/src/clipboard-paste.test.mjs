import test from "node:test";
import assert from "node:assert/strict";
import { readClipboardContent } from "./image-transfer.js";

test("an explicit direct paste rejects native protected data, including mixed responses", async t => {
  const saved = globalThis.window;
  t.after(() => {
    if (saved === undefined) delete globalThis.window;
    else globalThis.window = saved;
  });
  let content;
  const calls = [];
  globalThis.window = { cageNativeBridge: { postMessage: async request => {
    calls.push(request);
    return content;
  } } };
  for (content of [{ revision: 4, sensitive: true }, { revision: 5, sensitive: true, text: "fixture-secret" }]) {
    await assert.rejects(readClipboardContent(), /仅供本机/);
  }
  content = { text: "public fixture" };
  assert.deepEqual(await readClipboardContent(), content);
  assert.equal(calls.length, 3);
  assert.ok(calls.every(c => c.action === "clipboardReadContent" && c.explicit === true));
});
