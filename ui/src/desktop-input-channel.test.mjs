import test from "node:test";
import assert from "node:assert/strict";
import { desktopInputChannel } from "./desktop-input-channel.mjs";

function fixture() {
  const sockets = [];
  const channel = desktopInputChannel(() => {
    const socket = new EventTarget();
    socket.readyState = 0;
    socket.sent = [];
    socket.send = value => socket.sent.push(new TextDecoder().decode(value));
    socket.close = () => { socket.readyState = 3; socket.dispatchEvent(new Event("close")); };
    sockets.push(socket);
    return socket;
  });
  const open = socket => { socket.readyState = 1; socket.dispatchEvent(new Event("open")); };
  const data = (socket, text) => {
    const event = new Event("message");
    event.data = typeof text === "string" ? new TextEncoder().encode(text).buffer : text;
    socket.dispatchEvent(event);
  };
  return { channel, sockets, open, data };
}

test("input channel keeps requests ordered across split response frames", async () => {
  const f = fixture();
  try {
    const first = f.channel.request({ mode: "status" });
    const second = f.channel.request({ mode: "begin", session: "a".repeat(32) });
    f.open(f.sockets[0]);
    assert.equal(f.sockets[0].sent.length, 2);
    f.data(f.sockets[0], '{"available":');
    f.data(f.sockets[0], 'true}\n{"available":false}\n');
    assert.deepEqual(await first, { available: true });
    assert.deepEqual(await second, { available: false });
  } finally { f.channel.dispose(); }
});

test("closing an instance rejects pending input and never replays it", async () => {
  const f = fixture();
  const pending = f.channel.request({ mode: "commit", text: "你好" });
  f.channel.dispose();
  await assert.rejects(pending);
  f.open(f.sockets[0]);
  assert.deepEqual(f.sockets[0].sent, []);
  await assert.rejects(f.channel.request({ mode: "status" }));
});

test("broken input connection is retried only for a new request", async () => {
  const f = fixture();
  try {
    const old = f.channel.request({ mode: "commit", text: "old" });
    f.sockets[0].close();
    await assert.rejects(old);
    const next = f.channel.request({ mode: "status" });
    f.open(f.sockets[1]);
    assert.equal(f.sockets[1].sent.length, 1);
    assert.equal(JSON.parse(f.sockets[1].sent[0]).mode, "status");
    f.data(f.sockets[1], '{"available":true}\n');
    await next;
  } finally { f.channel.dispose(); }
});

test("invalid relay replies reject the whole queue before dequeue and cannot replay input", async () => {
  for (const reply of [
    "null", "false", "1", '""', "[]", "{}", '{"error":{"toString":null}}',
    '{"error":""}', '{"available":"false","context":"old"}', '{"available":1}',
  ]) {
    const f = fixture();
    try {
      const jobs = Promise.allSettled([
        f.channel.request({ mode: "commit", text: "fixture" }),
        f.channel.request({ mode: "status" }),
      ]);
      f.open(f.sockets[0]);
      f.data(f.sockets[0], reply + '\n{"available":true}\n');
      const result = await Promise.race([jobs, new Promise(resolve => setImmediate(() => resolve([])))]);
      assert.deepEqual(result.map(r => r.status), ["rejected", "rejected"], reply);
      assert.equal(f.sockets[0].readyState, 3);

      const next = f.channel.request({ mode: "status" });
      f.open(f.sockets[1]);
      assert.deepEqual(f.sockets[1].sent.map(s => JSON.parse(s)), [{ mode: "status" }]);
      f.data(f.sockets[1], '{"available":true}\n');
      assert.deepEqual(await next, { available: true });
    } finally { f.channel.dispose(); }
  }
});

test("a normal input error rejects only its own request", async () => {
  const f = fixture();
  try {
    const first = f.channel.request({ mode: "begin" });
    const second = f.channel.request({ mode: "status" });
    f.open(f.sockets[0]);
    f.data(f.sockets[0], '{"error":"unavailable"}\n{"available":false}\n');
    await assert.rejects(first, /unavailable/);
    assert.deepEqual(await second, { available: false });
  } finally { f.channel.dispose(); }
});

test("an unsolicited partial reply cannot acknowledge a later commit", async () => {
  const f = fixture();
  try {
    const first = f.channel.request({ mode: "status" });
    f.open(f.sockets[0]);
    f.data(f.sockets[0], '{"available":true}\n{"available":');
    assert.deepEqual(await first, { available: true });
    assert.equal(f.sockets[0].readyState, 3);
    const next = f.channel.request({ mode: "commit", text: "fixture" });
    f.open(f.sockets[1]);
    f.data(f.sockets[0], 'true}\n');
    f.data(f.sockets[1], '{"available":false}\n');
    assert.deepEqual(await next, { available: false });
    assert.equal(f.sockets[1].sent.length, 1);
  } finally { f.channel.dispose(); }
});

test("the first new request after a closing socket uses a fresh connection", async () => {
  const f = fixture();
  try {
    const old = f.channel.request({ mode: "commit", text: "old" });
    const rejected = assert.rejects(old);
    f.open(f.sockets[0]);
    f.sockets[0].readyState = 2;
    const next = f.channel.request({ mode: "status" });
    const result = Promise.allSettled([next]);
    assert.equal(f.sockets.length, 2);
    f.open(f.sockets[1]);
    f.sockets[0].dispatchEvent(new Event("close"));
    f.data(f.sockets[1], '{"available":true}\n');
    await rejected;
    assert.deepEqual(await result, [{ status: "fulfilled", value: { available: true } }]);
    assert.deepEqual(f.sockets[1].sent.map(line => JSON.parse(line)), [{ mode: "status" }]);
  } finally { f.channel.dispose(); }
});

test("an invalid relay frame cannot echo its payload in the error", async () => {
  const invalidUTF8 = new TextEncoder().encode('{"available":true,"context":"?"}\n');
  invalidUTF8[invalidUTF8.indexOf(63)] = 0xff;
  for (const frame of ['PRIVATE-FIXTURE\n', invalidUTF8.buffer]) {
    const f = fixture();
    try {
      const pending = f.channel.request({ mode: "status" });
      f.open(f.sockets[0]);
      f.data(f.sockets[0], frame);
      await assert.rejects(pending, /^Error: 此实例的输入连接已变化，请重新点击输入框$/);
    } finally { f.channel.dispose(); }
  }
});
