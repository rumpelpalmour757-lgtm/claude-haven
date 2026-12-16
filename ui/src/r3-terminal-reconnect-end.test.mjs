// Independent R3 check (test branch only, not for merging): a terminal pane
// that waits to reconnect after its live stream dropped must not open a new
// stream once the session has ended during that wait. views.jsx passes
// ended: () => sessionClosed.current, which turns true when the session list
// reports the terminal closed. Fake sockets and mocked timers only.
import test from "node:test";
import assert from "node:assert/strict";
import { openTerminalStream } from "./terminal-stream.mjs";

function fixture(t) {
  const sockets = [];
  const session = { closed: false };
  class Socket {
    static OPEN = 1;
    static CLOSED = 3;
    constructor(url) {
      this.url = url;
      this.readyState = 0;
      sockets.push(this);
    }
    open() { this.readyState = 1; this.onopen?.(); }
    close() { this.readyState = 3; this.onclose?.(); }
    send() {}
    message(value) {
      this.onmessage?.({ data: value instanceof Uint8Array ? value : JSON.stringify(value) });
    }
  }
  const original = globalThis.WebSocket;
  globalThis.WebSocket = Socket;
  t.after(() => { globalThis.WebSocket = original; });
  const pending = [];
  const view = openTerminalStream({
    url: () => "ws://localhost/api/terminals/r3-test/stream?connection=local",
    pendingControl: () => false,
    write(data, history, done) { pending.push(done); },
    restore(mode, done) { done(); },
    control() {},
    connection() {},
    ended: () => session.closed,
    ready() {},
  });
  const live = () => {
    const one = sockets[0];
    one.open();
    one.message({ type: "replay", start: 0, end: 0, generation: "current", lease: "r3" });
    one.message(Buffer.from("live"));
    while (pending.length) pending.shift()();
    return one;
  };
  return { view, sockets, session, live };
}

test("R3-T1 control: a dropped live stream reconnects after the 1 s backoff", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const f = fixture(t);
  f.view.setVisible(true);
  f.live().close();
  t.mock.timers.tick(1000);
  assert.equal(f.sockets.length, 2, "the pane reconnects while the session still runs");
  f.view.close();
});

test("R3-T2 the session ends during the reconnect backoff: no new stream is opened", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const f = fixture(t);
  f.view.setVisible(true);
  f.live().close();
  assert.equal(f.sockets.length, 1, "the retry waits for its backoff");
  // The session list reports the terminal closed before the timer fires.
  f.session.closed = true;
  t.mock.timers.tick(10000);
  assert.equal(f.sockets.length, 1, `opened ${f.sockets.length - 1} stream(s) for a session that had ended`);
  f.view.close();
});

test("R3-T3 the session ends during a later, longer backoff: no new stream is opened", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const f = fixture(t);
  f.view.setVisible(true);
  f.live().close();
  t.mock.timers.tick(1000);
  assert.equal(f.sockets.length, 2);
  // The service is still unreachable: the second wait is 2 s.
  f.sockets[1].close();
  t.mock.timers.tick(500);
  f.session.closed = true;
  t.mock.timers.tick(10000);
  assert.equal(f.sockets.length, 2, `opened ${f.sockets.length - 2} stream(s) after the session ended`);
  f.view.close();
});

// Added for the PR #20 retest (T1 to T3 above are unchanged).

test("R3-T4 hidden during the backoff, shown again while the session runs: exactly one new stream", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const f = fixture(t);
  f.view.setVisible(true);
  f.live().close();
  f.view.setVisible(false);
  t.mock.timers.tick(10000);
  assert.equal(f.sockets.length, 1, "a hidden pane does not reconnect");
  f.view.setVisible(true);
  assert.equal(f.sockets.length, 2, "showing the pane again reconnects at once");
  t.mock.timers.tick(10000);
  assert.equal(f.sockets.length, 2, "no extra stream from an old timer");
  f.view.close();
});

test("R3-T5 the session ended, the pane is shown again: no repeated reconnects after that stream drops", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const f = fixture(t);
  f.view.setVisible(true);
  f.live().close();
  f.session.closed = true;
  f.view.setVisible(false);
  f.view.setVisible(true);
  const shown = f.sockets.length;
  f.sockets.at(-1).close();
  t.mock.timers.tick(60000);
  assert.equal(f.sockets.length, shown, `opened ${f.sockets.length - shown} more stream(s) for an ended session`);
  f.view.close();
});

test("R3-T6 the session keeps running and the service stays down: retries keep going with a capped wait", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const f = fixture(t);
  f.view.setVisible(true);
  f.live().close();
  let opened = 1;
  for (const wait of [1000, 2000, 4000, 5000, 5000]) {
    t.mock.timers.tick(wait - 1);
    assert.equal(f.sockets.length, opened, `no stream before the ${wait} ms wait ends`);
    t.mock.timers.tick(1);
    opened++;
    assert.equal(f.sockets.length, opened, `one stream after the ${wait} ms wait`);
    f.sockets.at(-1).close();
  }
  f.view.close();
});
