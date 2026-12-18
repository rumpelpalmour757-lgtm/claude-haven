// V4 #18 interleavings. Real ProfileBrowser + AccountLoginCookies + temp files; CDP/save boundaries are controllable.
import test from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { existsSync, mkdtempSync, mkdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { ProfileBrowser } from "./browser-profiles.mjs";
import { AccountLoginCookies } from "./browser-cookies.mjs";

const RAW_SEED = "__V4_SEED__", RAW_LABEL = "__V4_LABEL__", RAW_COMMIT = "__V4_COMMIT__";
const seed = RAW_SEED.startsWith("__") ? (process.env.V4_SEED || "2026121801") : RAW_SEED;
const label = RAW_LABEL.startsWith("__") ? (process.env.V4_LABEL || "local") : RAW_LABEL;
const commit = RAW_COMMIT.startsWith("__") ? (process.env.V4_COMMIT || "local") : RAW_COMMIT;
const A = "a1b2c3d4e5f6a1b2c3d4e5f6";
const B = "b1b2c3d4e5f6b1b2c3d4e5f6";
const sha = p => existsSync(p) ? createHash("sha256").update(readFileSync(p)).digest("hex") : null;
const cookie = v => ({ name: "sid", value: v, domain: "example.test", path: "/", secure: true, httpOnly: true, sameSite: "Lax", session: true, size: v.length });
const tick = (ms=0) => new Promise(r => setTimeout(r, ms));
async function until(fn, timeout=3000) {
  const t0 = Date.now();
  while (Date.now() - t0 < timeout) { if (fn()) return true; await tick(5); }
  return fn();
}
function deferred() { let resolve, reject; const promise = new Promise((res, rej) => { resolve = res; reject = rej; }); return { promise, resolve, reject }; }

function fixture(t, options = {}) {
  const directory = mkdtempSync(join(tmpdir(), `v4-profile-${seed}-`));
  const cookieDirectory = join(directory, "cookies");
  const downloadBase = options.downloadBase === null ? "" : join(directory, "downloads");
  if (downloadBase) mkdirSync(downloadBase, { recursive: true });
  const calls = [];
  const cookiesByContext = new Map();
  const liveTargets = new Map(); // targetId -> {browserContextId,url,type}
  const state = {
    saveGate: null, saveGateAccount: null, saveGateUsed: false,
    failSaveAccount: null, failSaveRemaining: 0, saveAttempts: 0,
    disposeGate: null, denyThrows: false, allowThrows: false,
    behaviorCalls: [], contextSeq: 0, targetSeq: 0, contextsCreated: 0,
  };
  const cdp = async (method, params = {}, sessionId, timeout) => {
    calls.push({ method, params, sessionId, timeout });
    if (method === "Target.createBrowserContext") {
      const id = `ctx-${++state.contextSeq}`; state.contextsCreated++;
      cookiesByContext.set(id, []); return { browserContextId: id };
    }
    if (method === "Browser.setDownloadBehavior") {
      state.behaviorCalls.push({ behavior: params.behavior, downloadPath: params.downloadPath || "", browserContextId: params.browserContextId || "" });
      if (params.behavior === "deny" && state.denyThrows) throw new Error("deny failed synthetic");
      if (params.behavior === "allowAndName" && state.allowThrows) throw new Error("allow failed synthetic");
      return {};
    }
    if (method === "Storage.setCookies") { const ctx = params.browserContextId; if (ctx) cookiesByContext.set(ctx, params.cookies || []); return {}; }
    if (method === "Storage.getCookies") return { cookies: cookiesByContext.get(params.browserContextId) || [] };
    if (method === "Target.createTarget") {
      const id = `target-${++state.targetSeq}`;
      liveTargets.set(id, { browserContextId: params.browserContextId || "", url: params.url || "", type: "page" });
      return { targetId: id };
    }
    if (method === "Target.getTargets") return { targetInfos: [...liveTargets.entries()].map(([targetId, v]) => ({ targetId, ...v })) };
    if (method === "Target.attachToTarget") return { sessionId: `session-${++state.targetSeq}` };
    if (method === "Target.disposeBrowserContext") {
      if (state.disposeGate && !state.disposeGate.used) { state.disposeGate.used = true; state.disposeGate.started = true; await state.disposeGate.promise; }
      for (const [tid, v] of [...liveTargets]) if (v.browserContextId === params.browserContextId) liveTargets.delete(tid);
      return {};
    }
    if (method === "Target.closeTarget") { liveTargets.delete(params.targetId); return {}; }
    return {};
  };
  const store = new AccountLoginCookies(cookieDirectory);
  const realSave = store.save.bind(store);
  store.save = async (account, cookies) => {
    state.saveAttempts++;
    if (state.saveGate && account === state.saveGateAccount && !state.saveGateUsed) {
      state.saveGateUsed = true; state.saveGate.started = true; await state.saveGate.promise;
    }
    if (account === state.failSaveAccount && state.failSaveRemaining > 0) {
      state.failSaveRemaining--;
      const e = new Error("Cookie save failed fictional <workspace>/cookies"); e.code = "ENOSPC"; throw e;
    }
    return realSave(account, cookies);
  };
  const manager = new ProfileBrowser(cdp, store, {
    downloadBase,
    commandTimeout: options.commandTimeout ?? 12000,
    navigateTimeout: 25000,
    navigateWait: 5,
    persistThrottleMs: options.persistThrottleMs ?? 1000,
    shutdownTimeoutMs: options.shutdownTimeoutMs ?? 45000,
  });
  const activate = async ({ targetId }) => `session-link-${targetId}`;
  const setStored = async (account, value) => { await realSave(account, [cookie(value)]); };
  const setLive = (account, value) => {
    const entry = manager.profiles.get(account);
    if (!entry) throw new Error("no live entry " + account);
    cookiesByContext.set(entry.browserContextId, [cookie(value)]);
  };
  const load = async (account) => {
    try { return await new AccountLoginCookies(cookieDirectory).load(account); } catch { return []; }
  };
  const settle = async () => { for (let i = 0; i < 200 && manager.queues.size; i++) { await Promise.allSettled([...manager.queues.values()]); await tick(5); } };
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  return { directory, cookieDirectory, downloadBase, calls, state, cdp, store, realSave, manager, activate, setStored, setLive, load, settle, cookiesByContext, liveTargets };
}

test(`V4 G1 shutdown timeout: ${label}@${commit} ${seed}`, async t => {
  const seen = [];
  const failures = [];
  const check = (name, cond, extra = {}) => { if (!cond) failures.push(name); seen.push({ check: name, pass: !!cond, ...extra }); };
  try {
    // Queued control first: an open queued behind a gated close, stale flipped while queued, must be dropped at start.
    const g = fixture(t, {});
    await g.setStored(A, `A-q-${seed}`);
    await g.manager.open({ id: A }, g.activate);
    g.setLive(A, `A-q-${seed}`);
    g.state.disposeGate = deferred();
    const closePromise = g.manager.close(A);
    await until(() => g.state.disposeGate?.started);
    let staleFlag = false;
    const contextsBefore = g.state.contextsCreated;
    const openPromise = g.manager.open({ id: A }, g.activate, { stale: () => staleFlag }).catch(e => ({ code: e.code, message: e.message }));
    staleFlag = true;
    g.state.disposeGate.resolve();
    await closePromise;
    const openResult = await openPromise;
    const queued = { openResult, contextsBefore, contextsAfter: g.state.contextsCreated, hasProfile: g.manager.profiles.has(A), loaded: (await g.load(A)).map(x => x.value) };
    seen.push(queued); console.log(JSON.stringify({ label, commit, seed, group: "1-queued", ...queued }));
    check("queued-stale-code", openResult.code === "browser_stale", { openResult });
    check("queued-stale-no-context", g.state.contextsCreated === contextsBefore);
    check("queued-stale-no-profile", g.manager.profiles.has(A) === false);

    const f = fixture(t, { shutdownTimeoutMs: 200 });
    await f.setStored(A, `A-old-${seed}`); await f.setStored(B, `B-val-${seed}`);
    await f.manager.open({ id: A }, f.activate); await f.manager.open({ id: B }, f.activate);
    f.setLive(A, `A-old-${seed}`); f.setLive(B, `B-val-${seed}`);
    f.state.saveGate = deferred(); f.state.saveGateAccount = A;
    const shutdownPromise = f.manager.shutdown();
    await until(() => f.state.saveGate?.started);
    const raced = await Promise.race([
      shutdownPromise.then(s => ({ returned: true, summary: s })),
      tick(900).then(() => ({ returned: false })),
    ]);
    const summaryBeforeRelease = raced.returned ? raced.summary : null;
    // Live jar moves on after the gated snapshot was read.
    f.setLive(A, `A-newer-${seed}`);
    f.state.saveGate.resolve();
    const summaryAfterRelease = await shutdownPromise;
    await f.settle();
    const aLoaded = (await f.load(A)).map(x => x.value);
    const bLoaded = (await f.load(B)).map(x => x.value);
    const payload = { returnedBeforeRelease: raced.returned, summaryBeforeRelease, summaryAfterRelease, aLoaded, bLoaded, profilesLeft: [...f.manager.profiles.keys()] };
    seen.push(payload); console.log(JSON.stringify({ label, commit, seed, group: 1, ...payload }));
    check("shutdown-returns-by-deadline", raced.returned === true);
    check("timed-out-A-is-failure", !!summaryBeforeRelease?.failures?.some(x => x.id === A));
    check("B-closed-not-dragged", !!summaryBeforeRelease?.closed?.includes(B) && JSON.stringify(bLoaded) === JSON.stringify([`B-val-${seed}`]));
    check("no-old-over-new", JSON.stringify(aLoaded) === JSON.stringify([`A-newer-${seed}`]), { aLoaded });
    assert.deepEqual(failures, [], "G1 subcheck failures: " + failures.join(","));
  } catch (error) {
    console.log(JSON.stringify({ label, commit, seed, group: 1, seen, failures, error: error.message }));
    throw error;
  }
});

test(`V4 G2 retry exhaustion: ${label}@${commit} ${seed}`, async t => {
  const seen = [];
  try {
    const f = fixture(t, { persistThrottleMs: 25 });
    await f.setStored(A, `A-v1-${seed}`);
    await f.manager.open({ id: A }, f.activate);
    f.setLive(A, `A-v1-${seed}`);
    f.state.failSaveAccount = A; f.state.failSaveRemaining = 1000;
    let firstError = null;
    try { await f.manager.enqueue(A, () => f.manager.persistCookiesLocked(A)); } catch (e) { firstError = e.message; }
    const seqAfterFirst = f.manager.cookieSaveErrorSeq?.get(A) ?? null;
    const errorAfterFirst = f.manager.cookieSaveErrors.get(A) || "";
    // Wait for bounded retry exhaustion: no new attempts for 250ms.
    let lastAttempts = -1, quietMs = 0;
    while (quietMs < 250) {
      await tick(50);
      if (f.state.saveAttempts === lastAttempts) quietMs += 50; else { quietMs = 0; lastAttempts = f.state.saveAttempts; }
    }
    const attemptsAtExhaustion = f.state.saveAttempts;
    const seqAtExhaustion = f.manager.cookieSaveErrorSeq?.get(A) ?? null;
    const errorAtExhaustion = f.manager.cookieSaveErrors.get(A) || "";
    // Restore writable, move live jar, explicit save again.
    f.state.failSaveRemaining = 0;
    f.setLive(A, `A-v2-${seed}`);
    await f.manager.enqueue(A, () => f.manager.persistCookiesLocked(A));
    const loadedAfterExplicit = (await f.load(A)).map(x => x.value);
    const attemptsAfterExplicit = f.state.saveAttempts;
    await tick(300); // any armed old timer would fire in this window
    const loadedLater = (await f.load(A)).map(x => x.value);
    const listed = f.manager.list(new Map(), "").find(x => x.id === A);
    const payload = { firstError, errorAfterFirst, seqAfterFirst, attemptsAtExhaustion, seqAtExhaustion, errorAtExhaustion, loadedAfterExplicit, loadedLater, attemptsAfterExplicit, attemptsLater: f.state.saveAttempts, listedSaveError: listed?.cookie_save_error || "", onDiskMatchesListed: (listed?.cookie_save_error || "") === "" };
    seen.push(payload); console.log(JSON.stringify({ label, commit, seed, group: 2, ...payload }));
    assert.ok(attemptsAtExhaustion >= 3, "bounded retries should have run");
    assert.ok(errorAtExhaustion.length > 0, "save error must remain visible after retry exhaustion");
    assert.deepEqual(loadedAfterExplicit, [`A-v2-${seed}`]);
    assert.deepEqual(loadedLater, [`A-v2-${seed}`], "old timer must not rewrite older content over the explicit save");
    assert.equal(listed?.cookie_save_error || "", "", "successful explicit save must clear the reported error to match disk");
    assert.ok(seqAfterFirst !== null && seqAtExhaustion !== null && seqAtExhaustion > seqAfterFirst, "repeated identical save errors must advance the sequence (no same-string leak)");
  } catch (error) {
    console.log(JSON.stringify({ label, commit, seed, group: 2, seen, error: error.message }));
    throw error;
  }
});

test(`V4 G3 close/rotate interleavings: ${label}@${commit} ${seed}`, async t => {
  const seen = [];
  try {
    const f = fixture(t, {});
    await f.setStored(A, `A-login-${seed}`); await f.setStored(B, `B-login-${seed}`);
    await f.manager.open({ id: A }, f.activate); await f.manager.open({ id: B }, f.activate);
    f.setLive(A, `A-login-${seed}`); f.setLive(B, `B-login-${seed}`);
    const bFile = join(f.downloadBase, `profile-${B}`, "same.txt");
    mkdirSync(join(f.downloadBase, `profile-${B}`), { recursive: true });
    writeFileSync(bFile, `B same-name ${seed}`);
    const bHashBefore = sha(bFile);
    // Switch/persist B while A's close is paused at dispose.
    f.state.disposeGate = deferred();
    const closeA = f.manager.close(A);
    await until(() => f.state.disposeGate?.started);
    f.setLive(B, `B-switched-${seed}`);
    await f.manager.close(B);
    f.state.disposeGate.resolve();
    await closeA;
    const afterSwitch = { aLoaded: (await f.load(A)).map(x => x.value), bLoaded: (await f.load(B)).map(x => x.value), bHashSame: sha(bFile) === bHashBefore };
    seen.push(afterSwitch); console.log(JSON.stringify({ label, commit, seed, group: "3-switch", ...afterSwitch }));
    assert.deepEqual(afterSwitch.bLoaded, [`B-switched-${seed}`]);
    assert.equal(afterSwitch.bHashSame, true);
    assert.deepEqual(afterSwitch.aLoaded, [`A-login-${seed}`]);

    // Rotate with stale flip during close: wipe must be refused, retry succeeds, B untouched.
    await f.manager.open({ id: A }, f.activate);
    f.setLive(A, `A-login2-${seed}`);
    f.state.disposeGate = deferred(); f.state.disposeGate.used = false;
    let staleFlag = false;
    const rotatePromise = f.manager.rotate(A, { stale: () => staleFlag }).catch(e => ({ code: e.code, message: e.message }));
    await until(() => f.state.disposeGate?.started);
    staleFlag = true;
    f.state.disposeGate.resolve();
    const rotateResult = await rotatePromise;
    const jarAfterStale = existsSync(join(f.cookieDirectory, A)) ? (await f.load(A)).map(x => x.value) : null;
    seen.push({ rotateResult, jarAfterStale }); console.log(JSON.stringify({ label, commit, seed, group: "3-rotate-stale", rotateResult, jarAfterStale }));
    assert.equal(rotateResult.code, "browser_stale");
    assert.deepEqual(jarAfterStale, [`A-login-${seed}`], "stale-flipped rotate must not wipe the jar (latest persisted value may be the pre-close snapshot)");
    await f.manager.rotate(A);
    const jarAfterRetry = existsSync(join(f.cookieDirectory, A));
    const bFinal = { bLoaded: (await f.load(B)).map(x => x.value), bHashSame: sha(bFile) === bHashBefore, jarAfterRetry };
    seen.push(bFinal); console.log(JSON.stringify({ label, commit, seed, group: "3-rotate-retry", ...bFinal }));
    assert.equal(jarAfterRetry, false);
    assert.deepEqual(bFinal.bLoaded, [`B-switched-${seed}`]);
    assert.equal(bFinal.bHashSame, true);
    // Idempotent delete retry must not touch B.
    await f.manager.remove(A).catch(() => {});
    assert.equal(sha(bFile), bHashBefore);
  } catch (error) {
    console.log(JSON.stringify({ label, commit, seed, group: 3, seen, error: error.message }));
    throw error;
  }
});

test(`V4 G4 download isolation windows: ${label}@${commit} ${seed}`, async t => {
  const seen = [];
  try {
    // New window, valid base.
    const f = fixture(t, {});
    await f.setStored(A, `A-dl-${seed}`);
    const openNew = await f.manager.open({ id: A }, f.activate);
    const newProfileDir = join(f.downloadBase, `profile-${A}`);
    const sub1 = { openNew, dirExists: existsSync(newProfileDir), behavior: [...f.state.behaviorCalls] };
    seen.push(sub1); console.log(JSON.stringify({ label, commit, seed, group: "4-new-valid", ...sub1 }));
    assert.equal(sub1.dirExists, true);
    assert.ok(sub1.behavior.some(c => c.behavior === "allowAndName" && c.downloadPath === newProfileDir), "fresh window must allow only into its profile dir");
    assert.ok(!sub1.behavior.some(c => c.behavior === "allowAndName" && c.downloadPath === f.downloadBase), "must never allow into the shared root");

    // Reuse with leaf replaced by a regular file and deny failing: window must not stay live downloadable.
    rmSync(newProfileDir, { recursive: true, force: true });
    writeFileSync(newProfileDir, "not a directory");
    f.state.behaviorCalls.length = 0;
    f.state.denyThrows = true;
    const reuseResult = await f.manager.open({ id: A }, f.activate).then(v => ({ ok: true, v }), e => ({ ok: false, error: e.message, code: e.code }));
    const sub2 = { reuseResult, stillLive: f.manager.profiles.has(A), behavior: [...f.state.behaviorCalls] };
    seen.push(sub2); console.log(JSON.stringify({ label, commit, seed, group: "4-reuse-deny-fail", ...sub2 }));
    assert.equal(sub2.stillLive, false, "reuse that cannot deny must close the window, not leave it downloadable");
    assert.ok(!sub2.behavior.some(c => c.behavior === "allowAndName"), "no allowAndName may land after deny failure on reuse");
    f.state.denyThrows = false;

    // Validation failure on a fresh window (leaf is a file, deny works): must open denied, never allowed to root.
    const g = fixture(t, {});
    await g.setStored(B, `B-dl-${seed}`);
    const leafB = join(g.downloadBase, `profile-${B}`);
    writeFileSync(leafB, "not a directory");
    const openDenied = await g.manager.open({ id: B }, g.activate).then(v => ({ ok: true, v }), e => ({ ok: false, error: e.message }));
    const sub3 = { openDenied, behavior: [...g.state.behaviorCalls] };
    seen.push(sub3); console.log(JSON.stringify({ label, commit, seed, group: "4-fresh-validation-fail", ...sub3 }));
    assert.ok(!sub3.behavior.some(c => c.behavior === "allowAndName"), "validation failure must not allowAndName anywhere");
    assert.ok(sub3.behavior.some(c => c.behavior === "deny"), "validation failure must deny downloads");

    // Optional symlink subcase: record SKIP payload if the platform forbids it.
    let symlinkNote = "not-attempted";
    try {
      const shared = join(g.downloadBase, "shared-target");
      mkdirSync(shared, { recursive: true });
      const linkLeaf = join(g.downloadBase, `profile-${A}`);
      try { rmSync(linkLeaf, { recursive: true, force: true }); } catch {}
      symlinkSync(shared, linkLeaf, "junction");
      symlinkNote = "symlink-created";
    } catch (error) {
      symlinkNote = "SKIP:" + (error.code || error.message);
    }
    seen.push({ symlinkNote }); console.log(JSON.stringify({ label, commit, seed, group: "4-symlink", symlinkNote }));
  } catch (error) {
    console.log(JSON.stringify({ label, commit, seed, group: 4, seen, error: error.message }));
    throw error;
  }
});
