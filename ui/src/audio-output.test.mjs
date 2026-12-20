import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

// Load the shipped controller without Vite's worklet URL import.
const source = readFileSync(new URL("./audio-output.js", import.meta.url), "utf8")
  .replace(/^import .*;$/gm, "")
  .replace("export class AudioOutput", "class AudioOutput");
const settle = () => new Promise(done => setImmediate(done));

function fixture({ offline = false, blocked = false } = {}) {
  const counts = { resumes: 0, requests: 0, sockets: 0 };
  const timers = new Map();
  const AudioOutput = vm.runInNewContext(source + "\nAudioOutput;", {
    workletURL: "test", runtimeSocketURL: path => path,
    api: async () => {
      counts.requests++;
      return offline ? {} : { format: "s16le", sample_rate: 48000, channels: 2 };
    },
    AudioContext: class {
      state = "suspended";
      audioWorklet = { addModule: async () => {} };
      createGain() { return { gain: {}, connect() {}, disconnect() {} }; }
      async resume() {
        counts.resumes++;
        if (blocked) throw new Error("User gesture required");
        await Promise.resolve();
        this.state = "running";
      }
      async suspend() { await Promise.resolve(); this.state = "suspended"; }
      async close() { this.state = "closed"; }
    },
    AudioWorkletNode: class {
      port = { postMessage() {} };
      connect(dest) { return dest; }
      disconnect() {}
    },
    WebSocket: class { constructor() { counts.sockets++; } close() {} },
    setTimeout(callback, ms) { timers.set(callback, ms); return callback; },
    clearTimeout(callback) { timers.delete(callback); },
  });
  const output = new AudioOutput(() => {});
  return {
    output, counts, timers,
    allowPlayback() { blocked = false; },
    retry() {
      assert.equal(timers.size, 1);
      const [[callback, ms]] = timers;
      assert.equal(ms, 2500);
      timers.delete(callback);
      callback();
    },
  };
}

test("typing during an audio outage respects one scheduled retry", async t => {
  const f = fixture({ offline: true });
  t.after(() => f.output.close());
  f.output.setActive(true);
  await settle();
  for (let i = 0; i < 20; i++) {
    f.output.activate();
    await settle();
  }
  assert.deepEqual(f.counts, { resumes: 1, requests: 1, sockets: 0 });
  f.retry();
  await settle();
  assert.equal(f.counts.requests, 2);
  f.output.setActive(false);
  assert.equal(f.timers.size, 0);
  f.output.setActive(true);
  await settle();
  assert.equal(f.counts.requests, 3, "explicit unmute should retry immediately");
});

test("a user gesture resumes blocked playback and healthy streams stay connected", async t => {
  const f = fixture({ blocked: true });
  t.after(() => f.output.close());
  f.output.setActive(true);
  await settle();
  assert.deepEqual(f.counts, { resumes: 1, requests: 0, sockets: 0 });
  f.allowPlayback();
  f.output.activate();
  assert.equal(f.counts.resumes, 2, "resume must run within the gesture");
  await settle();
  for (let i = 0; i < 20; i++) f.output.activate();
  await settle();
  assert.deepEqual(f.counts, { resumes: 2, requests: 1, sockets: 1 });
});

test("immediate unmute resumes even while suspension is pending", async t => {
  const f = fixture();
  t.after(() => f.output.close());
  f.output.setActive(true);
  await settle();
  f.output.setActive(false);
  f.output.setActive(true);
  await settle();
  assert.equal(f.output.context.state, "running");
  assert.equal(f.counts.sockets, 2);
});
