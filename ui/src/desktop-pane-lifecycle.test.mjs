import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { runInNewContext } from "node:vm";
import { desktopInputChannel } from "./desktop-input-channel.mjs";
import { accountTextInput } from "./desktop-text-input.mjs";
import { guestKeys } from "./guest-keys.mjs";

test("a late disconnect leaves the replacement desktop's keyboard and sizing attached", async () => {
  // Run the pane's connection effect with shared refs, like React after a
  // generation change. The old transport closes only after the next connect.
  const source = readFileSync(new URL("./account-desktops.jsx", import.meta.url), "utf8").replaceAll("\r\n", "\n");
  const pane = source.indexOf("export function DesktopPane(");
  const start = source.indexOf("  useEffect(() => {\n    if (!screenVisible) return;", pane);
  const end = source.indexOf("  }, [account.id, account.generation, screenVisible", start);
  assert.ok(pane >= 0 && start > pane && end > start);
  const noop = () => {};
  const disposable = () => ({ disposed: false, dispose() { this.disposed = true; } });
  const rfb = {}, input = {}, sizingRef = {};
  class Viewer extends EventTarget {
    sent = [];
    sendKey(key, _code, down) { this.sent.push([key, down]); }
    focus() {}
    disconnect() {} // Simulate the asynchronous WebSocket close below.
  }
  let cleanup;
  const mount = async () => {
    runInNewContext(source.slice(start, end) + "  });", {
      rfb, input, sizingRef, box: { current: {} }, current: { current: { visible: true } },
      failures: { current: 0 }, screenVisible: true, instancePath: "fixture",
      useEffect(fn) { cleanup = fn(); },
      setConnected: noop, setMessage: noop, setSizeError: noop, setTimeout: noop, clearTimeout: noop,
      api: async () => ({ native_input: true }), paceLocalViewer: noop, RFB: Viewer,
      runtimeSocketURL: noop, guestKeys, followDisplaySize: disposable,
      installRemoteInput: (_viewer, _container, options) => ({ ...disposable(), type: options.insertText }),
      desktopInputChannel, accountTextInput, claudeDesktop: true, inputLabel: "fixture",
      document: { activeElement: null },
    });
    await new Promise(resolve => setImmediate(resolve));
    const client = rfb.current;
    client.dispatchEvent(new Event("connect"));
    return client;
  };
  const first = await mount();
  const oldInput = input.current;
  cleanup();
  assert.ok(oldInput.disposed);
  const second = await mount();
  try {
    const keyboard = input.current, sizing = sizingRef.current;
    first.dispatchEvent(new Event("disconnect"));
    assert.equal(input.current, keyboard);
    assert.equal(sizingRef.current, sizing);
    assert.ok(!keyboard.disposed && !sizing.disposed);
    await input.current.type("A");
    assert.deepEqual(first.sent, []);
    assert.deepEqual(second.sent, [[65, true], [65, false]]);

    second.dispatchEvent(new Event("disconnect"));
    assert.ok(keyboard.disposed && sizing.disposed);
    assert.equal(input.current, null);
    assert.equal(sizingRef.current, null);
  } finally { cleanup(); }
});
