// Round-4 #18 interface consistency harness. Calls the real product classes
// from an isolated copy of the tested commit; never reimplements them.
import assert from 'node:assert/strict';
import { mkdtempSync, writeFileSync, existsSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { Readable } from 'node:stream';
import { pathToFileURL } from 'node:url';

const cage = process.argv[2];
if (!cage) throw new Error('usage: node combo18-interface.mjs <copy-of-internal/cage>');
const { DownloadManager } = await import(pathToFileURL(join(cage, 'browser-downloads.mjs')).href);
const { UploadManager } = await import(pathToFileURL(join(cage, 'browser-uploads.mjs')).href);

const GUID = /^[a-f\d]{8}(?:-[a-f\d]{4}){3}-[a-f\d]{12}$/i;
const id1 = '11111111-1111-4111-8111-111111111111';
const id2 = '22222222-2222-4222-8222-222222222222';
const id3 = '33333333-3333-4333-8333-333333333333';
const results = [];
const record = (id, ok, detail) => { results.push({ id, ok, detail }); console.log(`${ok ? 'PASS' : 'FAIL'} ${id} ${detail}`); };

// ---------- Browser download save: success ----------
{
  const dir = mkdtempSync(join(tmpdir(), 'v2c18-ok-'));
  const saveArgs = [];
  const mgr = new DownloadManager({
    directory: dir,
    save: async (...args) => { saveArgs.push(args); return { ok: true, path: join(dir, 'Downloads', 'report.txt'), name: 'report.txt', bytes: 11 }; },
  });
  writeFileSync(join(dir, 'Downloads', id1), 'hello world');
  mgr.begin(id1, 'report.txt');
  assert.equal(mgr.records.get(id1).state, 'downloading');
  mgr.progress({ guid: id1, state: 'completed', receivedBytes: 11, totalBytes: 11 });
  await mgr.queue;
  const snap = mgr.snapshot().find(r => r.id === id1);
  assert.equal(snap.state, 'saved');
  assert.equal(saveArgs.length, 1);
  assert.deepEqual(saveArgs[0], [id1, 'report.txt'], 'save callback receives exactly (id, name)');
  assert.equal(GUID.test(saveArgs[0][0]), true, 'archive id is a CDP GUID');
  assert.equal(Object.prototype.hasOwnProperty.call(snap, 'sourceRelPath'), false);
  assert.equal(JSON.stringify(saveArgs).includes('sourceRelPath'), false);
  record('C18-01', true, `saved id=${saveArgs[0][0]} name=${saveArgs[0][1]} args=${saveArgs[0].length} sourceRelPath=absent`);
  rmSync(dir, { recursive: true, force: true });
}

// ---------- Late success after cancellation must not restart ----------
{
  const dir = mkdtempSync(join(tmpdir(), 'v2c18-cancel-'));
  let calls = 0;
  const mgr = new DownloadManager({ directory: dir, save: async () => { calls++; return { ok: true, path: join(dir, 'a.txt') }; }, cancel: async () => {} });
  writeFileSync(join(dir, 'Downloads', id2), 'late');
  mgr.begin(id2, 'late.txt');
  mgr.progress({ guid: id2, state: 'canceled', receivedBytes: 1, totalBytes: 1 });
  mgr.progress({ guid: id2, state: 'completed', receivedBytes: 4, totalBytes: 4 });
  await mgr.queue;
  const snap = mgr.snapshot().find(r => r.id === id2);
  assert.equal(snap.state, 'canceled');
  assert.equal(snap.error, '下载已取消，请从原网页重新下载。');
  assert.equal(calls, 0, 'late success must not call save');
  record('C18-02', true, `state=${snap.state} lateSuccessIgnored=true saveCalls=${calls}`);
  rmSync(dir, { recursive: true, force: true });
}

// ---------- Failure receipt keeps the only staged source, then deliberate discard ----------
{
  const dir = mkdtempSync(join(tmpdir(), 'v2c18-fail-'));
  const mgr = new DownloadManager({ directory: dir, save: async () => ({ ok: false, error: 'disk-full-synthetic' }) });
  writeFileSync(join(dir, 'Downloads', id3), 'only-original');
  mgr.begin(id3, 'one.txt');
  mgr.progress({ guid: id3, state: 'completed', receivedBytes: 12, totalBytes: 12 });
  await mgr.queue;
  const snap = mgr.snapshot().find(r => r.id === id3);
  assert.equal(snap.state, 'failed');
  assert.equal(snap.retryable, true);
  assert.equal(snap.error, 'disk-full-synthetic');
  assert.equal(existsSync(join(dir, 'Downloads', id3)), true, 'only original must survive failure');
  const discarded = mgr.discard(id3);
  assert.equal(discarded.ok, true);
  assert.equal(mgr.snapshot().find(r => r.id === id3).state, 'canceled');
  record('C18-03', true, `state=${snap.state} retryable=${snap.retryable} originalPreserved=true discard=canceled`);
  rmSync(dir, { recursive: true, force: true });
}

// ---------- Rejection controls: malformed id, foreign id, active discard ----------
{
  const dir = mkdtempSync(join(tmpdir(), 'v2c18-reject-'));
  const mgr = new DownloadManager({ directory: dir, save: async () => ({ ok: true, path: 'x' }) });
  mgr.begin('../escape', 'evil.txt');
  assert.equal(mgr.records.size, 0, 'malformed id must be refused');
  mgr.progress({ guid: 'ffffffff-ffff-4fff-8fff-ffffffffffff', state: 'completed', receivedBytes: 1, totalBytes: 1 });
  assert.equal(mgr.records.size, 0, 'unknown id must not create a record');
  assert.throws(() => mgr.discard(id1), /下载记录不存在/);
  record('C18-04', true, 'malformed id/unknown id/missing discard all rejected');
  rmSync(dir, { recursive: true, force: true });
}

// ---------- Batch upload: success receipt then stale cancel/finish rejection ----------
{
  const dir = mkdtempSync(join(tmpdir(), 'v2c18-upload-'));
  const cdpCalls = [];
  const cdp = async (method, params, sessionId) => {
    cdpCalls.push({ method, params, sessionId });
    if (method === 'Runtime.evaluate') return { result: { value: { width: 800, height: 600, x: 10, y: 10 } } };
    return {};
  };
  const uploads = new UploadManager({ directory: dir, cdp });
  const started = uploads.start('tab-A', 'session-A', { kind: 'drop', x: 0.25, y: 0.5 });
  const received = await uploads.receive(started.id, 'batch.txt', Readable.from([Buffer.from('abc')]));
  assert.equal(received.ok, true);
  const finished = await uploads.finish(started.id);
  assert.equal(finished.ok, true);
  assert.equal(uploads.snapshot().length, 0, 'finished request removed');
  assert.equal(cdpCalls.some(c => c.method === 'Input.dispatchDragEvent'), true, 'real native dispatch occurred');
  assert.equal(JSON.stringify(cdpCalls).includes('sourceRelPath'), false);
  assert.throws(() => uploads.request(started.id), /上传窗口已关闭/);
  uploads.cancel(started.id); // stale cancel: no throw, no state change
  assert.equal(uploads.snapshot().length, 0);
  record('C18-05', true, `upload request=${started.id} receipt=${JSON.stringify(finished)} staleCancelRejected=true sourceRelPath=absent`);
  rmSync(dir, { recursive: true, force: true });
}

// ---------- Batch upload: cancel during transfer must reject transfer ----------
{
  const dir = mkdtempSync(join(tmpdir(), 'v2c18-upload-cancel-'));
  const uploads = new UploadManager({ directory: dir, cdp: async () => ({}) });
  const started = uploads.start('tab-B', 'session-B', { kind: 'drop', x: 0.5, y: 0.5 });
  const slow = Readable.from((async function* () { yield Buffer.from('first'); uploads.cancel(started.id); yield Buffer.from('second'); })());
  let rejected = false;
  try { await uploads.receive(started.id, 'cancel.txt', slow); } catch (e) { rejected = /上传已取消/.test(String(e.message)); }
  assert.equal(rejected, true, 'cancel during transfer must produce a failure receipt');
  assert.equal(uploads.snapshot().length, 0);
  record('C18-06', true, `transferCancelRejected=${rejected}`);
  rmSync(dir, { recursive: true, force: true });
}

const failed = results.filter(r => !r.ok);
console.log(`SUMMARY total=${results.length} pass=${results.length - failed.length} fail=${failed.length}`);
if (failed.length) process.exitCode = 1;
