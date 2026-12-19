import test from "node:test";
import assert from "node:assert/strict";
import { accountTextInput, desktopTextInput } from "./desktop-text-input.mjs";

function fixture({ active = true, shared = false, available = true } = {}) {
  const keys = [], pastes = [], requests = [];
  const client = {
    sendKey: (...args) => keys.push(args),
    cagePasteText: async text => { pastes.push(text); },
    cageRunInput: action => Promise.resolve().then(() => action(undefined, async text => pastes.push(text))),
  };
  const input = desktopTextInput(client, async value => {
    requests.push(value);
    return { available, context: available ? "field" : undefined };
  }, () => active, () => shared);
  return { input, keys, pastes, requests };
}

test("GTK Russian and Latin typing uses the relay, never per-letter clipboard or dynamic keycodes", async () => {
  for (const shared of [false, true]) {
    const f = fixture({ shared });
    const text = "Привет Ёжик! Gonna need your help. 123";
    for (const char of text) await f.input.insert(char);
    assert.deepEqual(f.requests.filter(v => v.mode === "commit").map(v => v.text), [...text]);
    assert.equal(f.requests.length, text.length * 3);
    assert.deepEqual(f.keys, []);
    assert.deepEqual(f.pastes, []);
  }
});

test("hidden desktop cannot send ordinary committed input", async () => {
  const f = fixture({ active: false });
  await assert.rejects(f.input.insert("я"), /失去焦点/);
  assert.deepEqual(f.requests, []);
  assert.deepEqual(f.keys, []);
});

test("legacy guest without bridge retains paste fallback", async () => {
  const f = fixture({ available: false });
  await f.input.insert("Привет");
  assert.deepEqual(f.pastes, ["Привет"]);
  assert.deepEqual(f.requests.map(v => v.mode), ["status"]);
});

test("unavailable bridge never bypasses shared clipboard policy", async () => {
  const f = fixture({ available: false, shared: true });
  await assert.rejects(f.input.insert("я"));
  assert.deepEqual(f.pastes, []);
});

test("account typing never becomes a clipboard transfer, even before the first field is available", async () => {
  const keys = [], pastes = [];
  const client = {
    sendKey: key => keys.push(key),
    cageRunInput: action => action(null, text => pastes.push(text)),
    cagePasteContent: async value => pastes.push(await value),
  };
  const insert = accountTextInput(client, async () => ({ available: false }), () => true);
  await insert("@");
  await insert(".");
  await insert("@.pp", { committed: true });
  assert.equal(String.fromCharCode(...keys), "@.@.pp");
  await assert.rejects(insert("测试@"), /失去焦点/);
  assert.deepEqual(pastes, []);
});

test("IME commit retains context and session validation", async () => {
  const f = fixture();
  await f.input.insert("中国😀", { committed: true });
  assert.deepEqual(f.requests.map(value => value.mode), ["status", "begin", "commit"]);
  assert.equal(f.requests[2].text, "中国😀");
  assert.equal(f.requests[1].session, f.requests[2].session);
  assert.deepEqual(f.keys, []);
});

test("switching windows during a delayed IME begin cannot commit text on another account", async () => {
  let foreground = "a";
  const calls = [];
  const begin = Promise.withResolvers();
  const pending = Promise.withResolvers();
  const forWindow = name => accountTextInput({
    cageRunInput: action => action(),
    sendKey: key => calls.push([name, "key", String.fromCharCode(key)]),
  }, async request => {
    calls.push([name, request.mode, request.text]);
    if (name === "a" && request.mode === "begin") {
      pending.resolve();
      await begin.promise;
    }
    return { available: true, context: name };
  }, () => foreground === name);
  const a = forWindow("a"), b = forWindow("b");
  const first = a("旧窗口");
  await pending.promise;
  foreground = "b";
  begin.resolve();
  await assert.rejects(first, /失去焦点/);
  await assert.rejects(a("stale"), /已切换/);
  await b("B");
  await b("新窗口");
  assert.deepEqual(calls.filter(([,mode]) => mode === "commit" || mode === "key"),
    [["b", "key", "B"], ["b", "commit", "新窗口"]]);
});
