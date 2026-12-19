import test from "node:test";
import assert from "node:assert/strict";
import { openTerminalStream } from "./terminal-stream.mjs";

function fixture(
  t,
  pendingControl = () => false,
  ended = () => false,
  url = () => "ws://localhost/api/terminals/id/stream?connection=local",
) {
  const sockets = [],
    written = [],
    pending = [],
    restored = [];
  let readyCount = 0;
  class Socket {
    static CONNECTING = 0;
    static OPEN = 1;
    static CLOSED = 3;
    constructor(url) {
      this.url = url;
      this.readyState = 0;
      this.sent = [];
      sockets.push(this);
    }
    open() {
      this.readyState = 1;
      this.onopen?.();
    }
    close() {
      this.readyState = 3;
      this.onclose?.();
    }
    send(value) {
      this.sent.push(JSON.parse(value));
    }
    message(value) {
      this.onmessage?.({
        data: value instanceof Uint8Array ? value : JSON.stringify(value),
      });
    }
  }
  const original = globalThis.WebSocket;
  globalThis.WebSocket = Socket;
  t.after(() => {
    globalThis.WebSocket = original;
  });
  const view = openTerminalStream({
    url,
    pendingControl,
    write(data, history, done) {
      written.push({ bytes: Buffer.from(data), history });
      pending.push(done);
    },
    restore(mode, done) {
      restored.push(mode);
      done();
    },
    control() {},
    connection() {},
    ended,
    ready() {
      readyCount++;
    },
  });
  return {
    view,
    sockets,
    written,
    restored,
    pending,
    readyCount: () => readyCount,
    flush() {
      while (pending.length) pending.shift()();
    },
  };
}

test("temporary disconnections use bounded backoff and stop once the process exits", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let done = false;
  const f = fixture(t, undefined, () => done);
  f.view.setVisible(true);
  f.sockets[0].open();
  for (const delay of [1000, 2000, 4000, 8000, 15000, 15000]) {
    const before = f.sockets.length;
    f.sockets.at(-1).close();
    t.mock.timers.tick(delay - 1);
    assert.equal(f.sockets.length, before);
    t.mock.timers.tick(1);
    assert.equal(f.sockets.length, before + 1);
  }
  f.sockets.at(-1).open();
  f.sockets.at(-1).close();
  t.mock.timers.tick(1000);
  assert.equal(f.sockets.length, 8, "a successful connection resets the delay");
  f.sockets.at(-1).close();
  done = true;
  t.mock.timers.tick(30000);
  assert.equal(f.sockets.length, 8, "an ended process must not be retried");
  f.view.close();
});

test("manual retry joins the automatic upgrade without losing output or input", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const f = fixture(t);
  f.view.setVisible(true);
  const first = f.sockets[0];
  first.open();
  first.message({ type: "replay", start: 0, end: 0, generation: "g" });
  first.message(Buffer.from("one"));
  f.flush();
  first.close();
  t.mock.timers.tick(1000);
  const retry = f.sockets[1];
  f.view.reconnect();
  f.view.reconnect();
  assert.equal(f.sockets.length, 2);
  assert.equal(retry.readyState, WebSocket.CONNECTING);
  retry.open();
  retry.message({ type: "replay", start: 3, end: 6, generation: "g" });
  retry.message(Buffer.from("two"));
  f.view.reconnect(); // The click was queued before the button disappeared.
  f.flush();
  f.view.send(JSON.stringify({ type: "input", data: "中文\r" }));
  t.mock.timers.tick(30000);
  assert.equal(f.sockets.length, 2);
  assert.equal(f.written.map((x) => x.bytes.toString()).join(""), "onetwo");
  assert.deepEqual(retry.sent, [{ type: "input", data: "中文\r" }]);
  f.view.close();
});

test("an expired or failed handshake permits retry, late events cannot replace it", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const f = fixture(t);
  f.view.setVisible(true);
  const stalled = f.sockets[0];
  t.mock.timers.tick(14999);
  f.view.reconnect();
  assert.equal(f.sockets.length, 1);
  t.mock.timers.tick(1);
  assert.equal(stalled.readyState, WebSocket.CLOSED);
  t.mock.timers.tick(1000);
  const failed = f.sockets[1];
  failed.close();
  f.view.reconnect();
  const current = f.sockets[2];
  current.open();
  stalled.message(Buffer.from("late"));
  failed.onclose();
  t.mock.timers.tick(30000);
  assert.equal(f.sockets.length, 3);
  assert.equal(f.view.readyState, WebSocket.OPEN);
  assert.equal(f.written.length, 0);
  f.view.close();
});

test("a new endpoint replaces an in-flight retry without carrying over its lease", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let connection = "one";
  const f = fixture(t, undefined, undefined, () =>
    "ws://localhost/api/terminals/id/stream?connection=" + connection);
  f.view.setVisible(true);
  const first = f.sockets[0];
  first.open();
  first.message({ type: "replay", start: 3, end: 3, generation: "old", lease: "old" });
  first.close();
  t.mock.timers.tick(1000);
  const old = f.sockets[1];
  assert.equal(old.url.searchParams.get("lease"), "old");
  connection = "two";
  f.view.reconnect();
  const next = f.sockets[2];
  assert.equal(old.readyState, WebSocket.CLOSED);
  assert.equal(next.url.searchParams.get("connection"), "two");
  for (const key of ["lease", "generation", "after"])
    assert.equal(next.url.searchParams.has(key), false);
  old.message(Buffer.from("private"));
  assert.equal(f.written.length, 0);
  f.view.close();
});

test("exit or disposal during a stalled upgrade cancels further retries", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let exited = false;
  const f = fixture(t, undefined, () => exited);
  f.view.setVisible(true);
  exited = true;
  f.view.reconnect();
  t.mock.timers.tick(15000);
  t.mock.timers.tick(30000);
  assert.equal(f.sockets.length, 1);
  assert.equal(f.sockets[0].readyState, WebSocket.CLOSED);
  f.view.close();
  exited = false;
  f.view.reconnect();
  assert.equal(f.sockets.length, 1);
});

test("hiding, finishing or closing a terminal cancels automatic retries", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const f = fixture(t);
  f.view.setVisible(true);
  f.sockets[0].close();
  f.view.setVisible(false);
  t.mock.timers.tick(30000);
  assert.equal(f.sockets.length, 1);
  f.view.setVisible(true);
  const completed = f.sockets[1];
  completed.open();
  completed.message({ type: "terminal-end" });
  completed.close();
  t.mock.timers.tick(30000);
  assert.equal(f.sockets.length, 2);
  f.view.reconnect();
  f.sockets[2].close();
  f.view.close();
  t.mock.timers.tick(30000);
  assert.equal(f.sockets.length, 3);
});

test("a visible terminal recovers from a stalled renderer without a tab switch", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const f = fixture(t);
  f.view.setVisible(true);
  const first = f.sockets[0];
  first.open();
  first.message({ type: "replay", start: 0, end: 0, generation: "g", lease: "one" });
  first.message(Buffer.from("ok"));
  const burst = Buffer.alloc(1 << 20, 65);
  for (let i = 0; i < 11; i++) first.message(burst);
  assert.deepEqual(first.sent.at(-1), { type: "pause", position: 2 });
  f.flush();
  t.mock.timers.tick(1100);
  assert.equal(f.sockets.length, 2);
  const next = f.sockets[1];
  assert.equal(next.url.searchParams.get("after"), "2");
  assert.equal(next.url.searchParams.get("lease"), "one");
  next.open();
  next.message({ type: "replay", start: 2, end: 6, generation: "g", lease: "two" });
  next.message(Buffer.from("more"));
  f.flush();
  assert.equal(Buffer.concat(f.written.map(x => x.bytes)).toString(), "okmore");
  assert.equal(f.view.readyState, WebSocket.OPEN);
  f.view.close();
});

test("a hidden pane opens no socket and resumes only bytes its xterm hasn't consumed", (t) => {
  const f = fixture(t);
  f.view.setVisible(false);
  assert.equal(f.sockets.length, 0);
  f.view.setVisible(true);
  const one = f.sockets[0];
  one.open();
  const data = Buffer.alloc(49000, 65);
  one.message({
    type: "replay",
    start: 0,
    end: data.length,
    generation: "current",
    lease: "one",
  });
  one.message(data);
  const accepted = f.written[0].bytes.length;
  assert.equal(
    f.view.readyState,
    WebSocket.CLOSED,
    "input must wait for history parsing",
  );
  assert.ok(accepted > 0 && accepted < data.length);
  f.view.setVisible(false);
  assert.deepEqual(one.sent.at(-1), { type: "pause", position: accepted });
  one.message(Buffer.from("stale"));
  assert.equal(f.written.length, 1);
  f.view.setVisible(true);
  const two = f.sockets[1];
  assert.equal(two.url.searchParams.get("connection"), "local");
  assert.equal(two.url.searchParams.get("after"), String(accepted));
  assert.equal(two.url.searchParams.get("lease"), "one");
  two.open();
  two.message({
    type: "replay",
    start: accepted,
    end: data.length,
    generation: "current",
    lease: "two",
  });
  two.message(data.subarray(accepted));
  two.message(Buffer.from("live"));
  f.flush();
  assert.deepEqual(
    Buffer.concat(f.written.filter((x) => x.history).map((x) => x.bytes)),
    data,
  );
  assert.equal(
    Buffer.concat(
      f.written.filter((x) => !x.history).map((x) => x.bytes),
    ).toString(),
    "live",
  );
  assert.deepEqual(two.sent, [{ type: "caught-up" }]);
  assert.equal(f.view.readyState, WebSocket.OPEN);
  assert.deepEqual(f.restored, []);
  f.view.close();
});

test("failed authorization cannot reveal a cached screen, and a new unlock resets it", (t) => {
  const f = fixture(t);
  f.view.setVisible(true);
  const one = f.sockets[0];
  one.open();
  one.message({
    type: "replay",
    start: 0,
    end: 0,
    generation: "before-lock",
    lease: "first",
  });
  one.message(Buffer.from("private"));
  f.flush();
  f.view.setVisible(false);
  const shown = f.readyCount();
  f.view.setVisible(true);
  f.sockets[1].close(); // server rejected the HTTP upgrade
  assert.equal(f.readyCount(), shown);
  f.view.reconnect();
  const latest = f.sockets[2];
  latest.open();
  assert.equal(f.readyCount(), shown);
  latest.message({
    type: "replay",
    start: 99,
    end: 103,
    generation: "after-unlock",
    lease: "next",
    reset: true,
  });
  assert.deepEqual(f.restored, ["reset"]);
  assert.equal(f.view.readyState, WebSocket.CLOSED);
  latest.message(Buffer.from("tail"));
  f.flush();
  assert.ok(f.readyCount() > shown);
  assert.equal(f.view.readyState, WebSocket.OPEN);
  f.view.close();
});

test("a partial historical control keeps its guard until new live controls, including a split UTF-8 C1", (t) => {
  const f = fixture(t, () => true);
  f.view.setVisible(true);
  const socket = f.sockets[0];
  socket.open();
  socket.message({ type: "history" });
  socket.message(Buffer.from("\x1b]52;c;c3RhbGU="));
  socket.message(Buffer.from([7, 0xc2]));
  socket.message(Buffer.from([0x9b, 0x63])); // fresh C1 CSI followed by DA
  f.flush();
  assert.deepEqual(
    f.written
      .map(({ bytes, history }) => [Array.from(bytes), history])
      .slice(1),
    [
      [[7, 0xc2], true],
      [[0x9b], true],
      [[0x63], false],
    ],
  );
  f.view.close();
});

test("an overflow marks the gap, while an older server's replay is treated as fresh history", (t) => {
  const f = fixture(t);
  f.view.setVisible(true);
  const one = f.sockets[0];
  one.open();
  one.message({
    type: "replay",
    start: 0,
    end: 0,
    generation: "current",
    lease: "one",
  });
  f.view.setVisible(false);
  f.view.setVisible(true);
  const two = f.sockets[1];
  two.open();
  two.message({
    type: "replay",
    start: 45,
    end: 49,
    generation: "current",
    lease: "two",
    gap: true,
  });
  two.message(Buffer.from("tail"));
  two.message(Buffer.from("now"));
  f.flush();
  assert.deepEqual(f.restored, ["gap"]);
  f.view.setVisible(false);
  f.view.setVisible(true);
  const legacy = f.sockets[2];
  legacy.open();
  legacy.message({ type: "history" });
  legacy.message(Buffer.from("old"));
  legacy.message(Buffer.from("new"));
  f.flush();
  assert.deepEqual(f.restored, ["gap", "reset"]);
  assert.deepEqual(
    f.written.map((x) => [x.bytes.toString(), x.history]),
    [
      ["tail", true],
      ["now", false],
      ["old", true],
      ["new", false],
    ],
  );
  f.view.close();
});
