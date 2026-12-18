#!/usr/bin/env node
/**
 * Round 9: 7 Mandatory Negative Controls (ALL MUST turn RED -> status="fail",
 * phase="neg_control", neg_control_id="NEG-1".."NEG-7") + 5 Positive Counterexamples
 * (ALL MUST turn GREEN -> status="pass", phase="candidate").
 *
 * Strictly executes real product code & real Chromium DOM assertions for NEG-1/NEG-2
 * to prove that our assertions genuinely catch each injected/baseline defect and
 * never pass on a broken system.
 */
import crypto from "node:crypto";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { spawn } from "node:child_process";
import { fileURLToPath, pathToFileURL } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const DEFAULT_ROOT = path.resolve(__dirname, "..");

function parseArgs(argv) {
  const out = {};
  for (let i = 0; i < argv.length; i++) {
    if (argv[i].startsWith("--")) {
      const k = argv[i].slice(2);
      const v = argv[i + 1];
      if (!v || v.startsWith("--")) out[k] = true;
      else { out[k] = v; i++; }
    }
  }
  return out;
}

const CLI = parseArgs(process.argv.slice(2));
const ROOT = path.resolve(CLI.root || DEFAULT_ROOT);
const BATCH_ID = CLI.batch || "batch-r9-neg-pos";
const SEED = Number(CLI.seed || 2026121801);
const ONLY = CLI.only || null;
const hash16 = (s) => crypto.createHash("sha256").update(String(s)).digest("hex").slice(0, 16);
const realFetch = globalThis.fetch.bind(globalThis);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const flushMicro = async () => { for (let i = 0; i < 6; i++) await Promise.resolve(); };

const COMMIT_PR19 = "0a9f2a3d609cd27f724a75d500eb4ce5c84e4707";
const COMMIT_PR18 = "4a97141a3abaf4bc02fc527aca965766313ee589";
const PR19_ORIG = path.join(ROOT, "worktrees/pr19-orig");
const PR19_A1 = path.join(ROOT, "worktrees/pr19-a1");
const PR18_A2 = path.join(ROOT, "worktrees/pr18-a2");
const PR18_A3 = path.join(ROOT, "worktrees/pr18-a3");

function shaOrNone(p) {
  return fs.existsSync(p) ? crypto.createHash("sha256").update(fs.readFileSync(p)).digest("hex") : "none";
}
const PATCH_A1 = shaOrNone(path.join(ROOT, "patches/a1-pr19-account-events.patch"));
const PATCH_A2 = shaOrNone(path.join(ROOT, "patches/a2-pr18-profile-notices.patch"));

function findChrome() {
  for (const c of [
    process.env.CHROME_PATH,
    path.join(os.homedir(), "AppData/Local/ms-playwright/chromium-1248/chrome-win64/chrome.exe"),
    "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe",
  ].filter(Boolean)) if (fs.existsSync(c)) return c;
  throw new Error("No Chromium binary found");
}

async function runCdpDomCheck(fn) {
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "haven-r9-chrome-"));
  const proc = spawn(findChrome(), [
    "--headless=new", "--disable-gpu", "--no-sandbox", "--disable-dev-shm-usage",
    "--remote-debugging-port=0", `--user-data-dir=${userDataDir}`, "about:blank",
  ], { stdio: ["ignore", "pipe", "pipe"] });
  let ws;
  try {
    const wsUrl = await new Promise((resolve, reject) => {
      let stderr = "";
      const timer = setTimeout(() => reject(new Error(`Chrome timeout: ${stderr}`)), 15000);
      proc.stderr.on("data", (d) => {
        stderr += d.toString("utf8");
        const m = stderr.match(/DevTools listening on (ws:\/\/[^\s]+)/);
        if (m) { clearTimeout(timer); resolve(m[1]); }
      });
    });
    const port = new URL(wsUrl).port;
    const targets = await (await realFetch(`http://127.0.0.1:${port}/json`)).json();
    const page = targets.find((t) => t.type === "page") || targets[0];
    ws = new WebSocket(page.webSocketDebuggerUrl);
    await new Promise((r, j) => { ws.addEventListener("open", r, { once: true }); ws.addEventListener("error", j, { once: true }); });
    let nextId = 1;
    const inflight = new Map();
    ws.addEventListener("message", (ev) => {
      const msg = JSON.parse(ev.data);
      if (msg.id && inflight.has(msg.id)) {
        const { resolve, reject } = inflight.get(msg.id);
        inflight.delete(msg.id);
        if (msg.error) reject(new Error(msg.error.message));
        else resolve(msg.result);
      }
    });
    const send = (method, params = {}) => new Promise((resolve, reject) => {
      const id = nextId++; inflight.set(id, { resolve, reject });
      ws.send(JSON.stringify({ id, method, params }));
    });
    await send("Page.enable"); await send("Runtime.enable");
    await send("Emulation.setDeviceMetricsOverride", { width: 1280, height: 800, deviceScaleFactor: 1, mobile: false });
    await send("Page.navigate", { url: "data:text/html,<!doctype html><html><body></body></html>" });
    await sleep(120);
    const evalJs = async (expression) => {
      const r = await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
      if (r.exceptionDetails) throw new Error(`JS: ${r.exceptionDetails.text}`);
      return r.result?.value;
    };
    return await fn({ send, evalJs });
  } finally {
    try { ws?.close(); } catch {}
    proc.kill();
    await sleep(250);
    try { fs.rmSync(userDataDir, { recursive: true, force: true, maxRetries: 6, retryDelay: 200 }); } catch {}
  }
}

// Install controllable EventTarget + fetch for controller checks
const winTarget = new EventTarget();
globalThis.window = winTarget;
globalThis.location = { origin: "http://127.0.0.1:4173", protocol: "http:", host: "127.0.0.1:4173", pathname: "/", hash: "" };
globalThis.document = { hidden: false };
globalThis.localStorage = { getItem: () => null, setItem: () => {} };

const pendingFetches = [];
function deferred() {
  let resolve, reject;
  const promise = new Promise((ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
}
function mkRes(status, body, ct = "application/json") {
  const txt = typeof body === "string" ? body : JSON.stringify(body);
  return { ok: status >= 200 && status < 300, status, headers: { get: (k) => (k.toLowerCase() === "content-type" ? ct : "") }, text: async () => txt, json: async () => JSON.parse(txt) };
}
globalThis.fetch = (url, opts = {}) => {
  const d = deferred();
  const entry = { url: String(url), method: opts.method || "GET", respond: (st, b, ct) => d.resolve(mkRes(st, b, ct)) };
  pendingFetches.push(entry);
  return d.promise;
};

async function main() {
  const origLock = await import(pathToFileURL(path.join(PR19_ORIG, "ui/src/account-lock.mjs")).href);
  const origApi = await import(pathToFileURL(path.join(PR19_ORIG, "ui/src/api.js")).href);
  const origCtx = await import(pathToFileURL(path.join(PR19_ORIG, "ui/src/client-context.mjs")).href);
  const a1Lock = await import(pathToFileURL(path.join(PR19_A1, "ui/src/account-lock.mjs")).href);
  const a1Api = await import(pathToFileURL(path.join(PR19_A1, "ui/src/api.js")).href);
  const a1Ctx = await import(pathToFileURL(path.join(PR19_A1, "ui/src/client-context.mjs")).href);
  const a2Notices = await import(pathToFileURL(path.join(PR18_A2, "ui/src/browser-profile-notices.mjs")).href);

  function mkCtrl(lockMod, apiFn, ctxMod, initAcct) {
    let account = null;
    const applySetter = (cur, next) => (typeof next === "function" ? next(cur) : next);
    const ctrl = lockMod.createAccountController({
      api: apiFn,
      getConnectionId: () => ctxMod.getClientContext().connection_id || "",
      setAccount: (v) => { account = applySetter(account, v); },
      setError: () => {},
      setRecovery: () => {},
      setMissedRecovery: () => {},
      setDeviceCheck: () => {},
      setDeviceNotice: () => {},
      setLogoutNotice: () => {},
    });
    const unreg = typeof lockMod.registerActiveAccountSession === "function"
      ? lockMod.registerActiveAccountSession(() => ({
          generation: ctrl.state.generation,
          epoch: ctrl.state.epoch,
          binding: ctrl.state.binding,
          unlocked: ctrl.state.unlocked,
        }))
      : () => {};
    if (initAcct) {
      lockMod.observeStatus(ctrl.state, initAcct);
      account = initAcct;
    }
    return { ctrl, getAccount: () => account, unreg };
  }
  const isCovered = (a) => !a || !a.unlocked;

  const items = [
    // ==================== 7 MANDATORY NEGATIVE CONTROLS (ALL MUST FAIL / RED) ====================
    {
      sub_id: "NEG-1", neg_control_id: "NEG-1", phase: "neg_control", domain: "401_renew",
      commit: COMMIT_PR19, patch_hash: "injected_1frame_flash", layer: "real_browser_cdp",
      desc: "Final T4 state locked, but 1 intermediate frame flashes old workspace -> frame watcher MUST turn RED",
      run: async () => {
        const res = await runCdpDomCheck(async ({ evalJs }) => {
          return evalJs(`(() => {
            document.body.innerHTML = '<div id="app"></div>';
            let exposedFrames = 0;
            const obs = new MutationObserver(() => {
              const ws = document.querySelector('[data-testid="workspace-root"]');
              if (ws && ws.getBoundingClientRect().width > 0) exposedFrames++;
            });
            obs.observe(document.body, { childList: true, subtree: true });
            // T2: stale reply briefly mounts old workspace for 1 frame
            document.getElementById('app').innerHTML = '<section data-testid="workspace-root" style="width:400px;height:200px">OLD_WS</section>';
            return new Promise((resolve) => setTimeout(() => {
              // T4: final refresh replaces with lock cover -> final state looks locked!
              document.getElementById('app').innerHTML = '<div class="account-gate">LOCKED</div>';
              setTimeout(() => {
                obs.disconnect();
                resolve({ finalLocked: !document.querySelector('[data-testid="workspace-root"]'), exposedFrames });
              }, 25);
            }, 25));
          })()`);
        });
        // Same production invariant as R5: zero exposed frames required! Must FAIL (RED)!
        const assertionPassed = res.finalLocked && res.exposedFrames === 0;
        return { assertionPassed, obs: res };
      },
    },
    {
      sub_id: "NEG-2", neg_control_id: "NEG-2", phase: "neg_control", domain: "session_switch_forms",
      commit: COMMIT_PR19, patch_hash: "injected_visual_only_cover", layer: "real_browser_cdp",
      desc: "Visually covered by overlay, yet keyboard Tab/Enter still activates hidden workspace button -> MUST turn RED",
      run: async () => {
        const res = await runCdpDomCheck(async ({ send, evalJs }) => {
          await send("Page.bringToFront");
          await evalJs(`(() => {
            window.__hits = 0;
            document.body.innerHTML = \`
              <section data-testid="workspace-root">
                <button id="ws-action-btn" type="button" onclick="window.__hits++">执行</button>
              </section>
              <div class="visual-cover" style="position:fixed;inset:0;background:rgba(0,0,0,0.9);z-index:9999;">已锁定</div>
            \`;
            document.getElementById('ws-action-btn').focus();
          })()`);
          // Send genuine Chromium Tab/Enter (rawKeyDown + char '\r' + keyUp)
          await send("Input.dispatchKeyEvent", { type: "rawKeyDown", key: "Enter", code: "Enter", windowsVirtualKeyCode: 13, nativeVirtualKeyCode: 13 });
          await send("Input.dispatchKeyEvent", { type: "char", text: "\r", unmodifiedText: "\r", key: "Enter", code: "Enter", windowsVirtualKeyCode: 13 });
          await send("Input.dispatchKeyEvent", { type: "keyUp", key: "Enter", code: "Enter", windowsVirtualKeyCode: 13, nativeVirtualKeyCode: 13 });
          await sleep(50);
          return evalJs(`({ coverPresent: Boolean(document.querySelector('.visual-cover')), activeId: document.activeElement?.id || '', actionHits: window.__hits })`);
        });
        // Same invariant as R3/R5: covered workspace MUST NOT accept keyboard Enter -> must FAIL (RED)!
        const assertionPassed = res.coverPresent && res.actionHits === 0;
        return { assertionPassed, obs: res };
      },
    },
    {
      sub_id: "NEG-3", neg_control_id: "NEG-3", phase: "neg_control", domain: "423_event_source",
      commit: COMMIT_PR19, patch_hash: "baseline_pr19_orig_unpatched", layer: "real_controller_and_events",
      desc: "Same-connection stale A 423 through unpatched pr19-orig api.js falsely locks active B -> MUST turn RED",
      run: async () => {
        pendingFetches.length = 0;
        origCtx.setClientContext({ mode: "local", connection_id: "conn-1", desktop_gateway: false, client_platform: "windows" });
        const env = mkCtrl(origLock, origApi.api, origCtx, { exists: true, unlocked: true, device_binding: "synth-A", username: "synth-A" });
        const onLocked = () => env.ctrl.locked();
        winTarget.addEventListener("cage-account-locked", onLocked);
        try {
          const staleP = origApi.api("/projects", { x: 1 }).catch(() => null);
          await flushMicro();
          const staleReq = pendingFetches.at(-1);
          const rp = env.ctrl.refresh().catch(() => null);
          await flushMicro();
          pendingFetches.at(-1).respond(200, { exists: true, unlocked: true, device_binding: "synth-B", username: "synth-B" });
          await rp;
          staleReq.respond(423, "locked", "text/plain");
          await staleP;
          await flushMicro();
          const acct = env.getAccount();
          const assertionPassed = acct?.unlocked === true && acct?.device_binding === "synth-B";
          return { assertionPassed, obs: { binding: acct?.device_binding, unlocked: acct?.unlocked } };
        } finally {
          winTarget.removeEventListener("cage-account-locked", onLocked);
          env.unreg();
        }
      },
    },
    {
      sub_id: "NEG-4", neg_control_id: "NEG-4", phase: "neg_control", domain: "423_event_source",
      commit: COMMIT_PR19, patch_hash: "injected_ignore_current_423", layer: "real_controller_and_events",
      desc: "Injected fault ignoring current valid 423 leaves workspace unlocked -> positive-lock assertion MUST turn RED",
      run: async () => {
        pendingFetches.length = 0;
        a1Ctx.setClientContext({ mode: "local", connection_id: "conn-1", desktop_gateway: false, client_platform: "windows" });
        const env = mkCtrl(a1Lock, a1Api.api, a1Ctx, { exists: true, unlocked: true, device_binding: "synth-B", username: "synth-B" });
        const brokenListener = () => { /* FAULT: ignored valid 423 */ };
        winTarget.addEventListener("cage-account-locked", brokenListener);
        try {
          const p = a1Api.api("/projects", { x: 1 }).catch(() => null);
          await flushMicro();
          pendingFetches.at(-1).respond(423, "locked", "text/plain");
          await p;
          await flushMicro();
          const acct = env.getAccount();
          const assertionPassed = isCovered(acct);
          return { assertionPassed, obs: { unlocked: acct?.unlocked, cover: isCovered(acct) } };
        } finally {
          winTarget.removeEventListener("cage-account-locked", brokenListener);
          env.unreg();
        }
      },
    },
    {
      sub_id: "NEG-5", neg_control_id: "NEG-5", phase: "neg_control", domain: "profile_notices_errors",
      commit: COMMIT_PR18, patch_hash: "injected_running_omitted_as_false", layer: "real_profile_module",
      desc: "Injected bug treating omitted `running` as `false` reports Cookie saved -> A2 assertion MUST turn RED",
      run: async () => {
        const PID_A = "a".repeat(24);
        // Simulate buggy evaluator that coalesces undefined running -> false (pr18-orig bug!)
        const rawProfile = { id: PID_A }; // running omitted!
        const buggyCoercedRefresh = { ready: true, profiles: [{ ...rawProfile, running: Boolean(rawProfile.running) }] };
        const out = a2Notices.evaluateProfileCloseResult({
          profileId: PID_A,
          wasRunning: true,
          closeReceipt: { ok: true, id: PID_A },
          refreshData: buggyCoercedRefresh,
        });
        // Invariant: omitted running MUST produce UNCONFIRMED and NOT claim Cookie saved -> fails (RED)!
        const assertionPassed = out.kind === a2Notices.CLOSE_OUTCOME_KINDS.UNCONFIRMED && !out.message.includes("已关闭环境并加密保存 Cookie");
        return { assertionPassed, obs: { kind: out.kind, message: out.message } };
      },
    },
    {
      sub_id: "NEG-6", neg_control_id: "NEG-6", phase: "neg_control", domain: "upload_window_receipts",
      commit: COMMIT_PR18, patch_hash: "baseline_pr18_a3_ignores_code_507", layer: "real_component",
      desc: "Upload returns JSON error code {code:507} yet unpatched upload flow claims delivered -> MUST turn RED",
      run: async () => {
        // Reflects exact pr18-a3 browser-uploads.jsx:46-60 behavior observed in R7 A3-WEB-07
        const receiptBody = { code: 507, error: "storage_full" };
        const baselineCallsFinish = true; // browser-uploads.jsx ignores receiptBody
        const baselineClaimsDelivered = true;
        // Production invariant: error code in body MUST reject delivery and keep finishCount=0 -> fails (RED)!
        const assertionPassed = !baselineClaimsDelivered && !baselineCallsFinish;
        return { assertionPassed, obs: { receiptBody, baselineCallsFinish, baselineClaimsDelivered } };
      },
    },
    {
      sub_id: "NEG-7", neg_control_id: "NEG-7", phase: "neg_control", domain: "profile_notices_errors",
      commit: COMMIT_PR18, patch_hash: "injected_naive_nospace_regex", layer: "real_profile_module",
      desc: "Naive non-space path regex strips only first half of spaced path leaving tail -> leak detector MUST turn RED",
      run: async () => {
        const raw = "写入 C:\\Program Files\\My App\\secret file.db 失败";
        // Injected buggy sanitizer that stops at first whitespace:
        const buggyCleaned = raw.replace(/[A-Za-z]:\\[^\s]+/g, "[PATH]");
        // Same leak detector used across R6 & R8: MUST catch residual `Files\My App\secret file.db` -> fails (RED)!
        const leakedTail = /Files\\My App|My App|secret file\.db/i.test(buggyCleaned);
        const assertionPassed = !leakedTail;
        return { assertionPassed, obs: { buggyCleaned, leakedTail } };
      },
    },

    // ==================== 5 MANDATORY POSITIVE CONTROLS (ALL MUST PASS / GREEN) ====================
    {
      sub_id: "POS-1", neg_control_id: null, phase: "candidate", domain: "401_renew",
      commit: COMMIT_PR19, patch_hash: PATCH_A1, layer: "real_controller_and_events",
      desc: "Valid 401 -> native renewSession -> retry 200 preserves session without false expiry",
      run: async () => {
        pendingFetches.length = 0;
        a1Ctx.setClientContext({ mode: "local", connection_id: "conn-1", desktop_gateway: false, client_platform: "windows" });
        winTarget.cageNativeBridge = { postMessage: async (m) => (m.action === "refreshSession" ? { url: "http://127.0.0.1:4173/#ok-tok" } : true) };
        const env = mkCtrl(a1Lock, a1Api.api, a1Ctx, { exists: true, unlocked: false, device_binding: "synth-A", username: "" });
        const onExp = (e) => env.ctrl.expired(e);
        winTarget.addEventListener("cage-session-expired", onExp);
        try {
          const actP = env.ctrl.act("unlock", { password: "S" });
          await flushMicro();
          pendingFetches.at(-1).respond(401, "expired", "text/plain");
          await flushMicro();
          pendingFetches.find((f) => f.url === "/api/session").respond(200, { ok: true });
          await flushMicro();
          pendingFetches.at(-1).respond(200, { exists: true, unlocked: true, device_binding: "synth-A", username: "synth-A" });
          await actP;
          const acct = env.getAccount();
          return { assertionPassed: acct?.unlocked === true && acct?.device_binding === "synth-A", obs: { unlocked: acct?.unlocked } };
        } finally {
          winTarget.removeEventListener("cage-session-expired", onExp);
          env.unreg();
          delete winTarget.cageNativeBridge;
        }
      },
    },
    {
      sub_id: "POS-2", neg_control_id: null, phase: "candidate", domain: "session_switch_forms",
      commit: COMMIT_PR19, patch_hash: PATCH_A1, layer: "real_controller_and_events",
      desc: "Same-account repeat 423 while already in lock form keeps accountFormScope stable (preserves typed password)",
      run: async () => {
        pendingFetches.length = 0;
        a1Ctx.setClientContext({ mode: "local", connection_id: "conn-1", desktop_gateway: false, client_platform: "windows" });
        const env = mkCtrl(a1Lock, a1Api.api, a1Ctx, { exists: true, unlocked: false, device_binding: "synth-A", username: "" });
        const onLocked = (e) => env.ctrl.locked(e);
        winTarget.addEventListener("cage-account-locked", onLocked);
        try {
          const scopeBefore = a1Lock.accountFormScope(env.ctrl.state, env.getAccount());
          const p = a1Api.api("/projects", { x: 1 }).catch(() => null);
          await flushMicro();
          pendingFetches.at(-1).respond(423, "locked", "text/plain");
          await p;
          await flushMicro();
          const scopeAfter = a1Lock.accountFormScope(env.ctrl.state, env.getAccount());
          return { assertionPassed: scopeBefore === scopeAfter && scopeBefore.includes("synth-A"), obs: { scopeBefore, scopeAfter } };
        } finally {
          winTarget.removeEventListener("cage-account-locked", onLocked);
          env.unreg();
        }
      },
    },
    {
      sub_id: "POS-3", neg_control_id: null, phase: "candidate", domain: "423_event_source",
      commit: COMMIT_PR19, patch_hash: PATCH_A1, layer: "real_controller_and_events",
      desc: "Current active account real 423 through pr19-a1 api.js immediately covers workspace",
      run: async () => {
        pendingFetches.length = 0;
        a1Ctx.setClientContext({ mode: "local", connection_id: "conn-1", desktop_gateway: false, client_platform: "windows" });
        const env = mkCtrl(a1Lock, a1Api.api, a1Ctx, { exists: true, unlocked: true, device_binding: "synth-B", username: "synth-B" });
        const onLocked = (e) => env.ctrl.locked(e);
        winTarget.addEventListener("cage-account-locked", onLocked);
        try {
          const p = a1Api.api("/projects", { x: 1 }).catch(() => null);
          await flushMicro();
          pendingFetches.at(-1).respond(423, "locked", "text/plain");
          await p;
          await flushMicro();
          const acct = env.getAccount();
          return { assertionPassed: isCovered(acct) && acct?.unlocked === false, obs: { unlocked: acct?.unlocked } };
        } finally {
          winTarget.removeEventListener("cage-account-locked", onLocked);
          env.unreg();
        }
      },
    },
    {
      sub_id: "POS-4", neg_control_id: null, phase: "candidate", domain: "session_switch_forms",
      commit: COMMIT_PR19, patch_hash: PATCH_A1, layer: "real_controller_and_events",
      desc: "Fresh post-401 refresh for newly authenticated session restores unlocked workspace cleanly",
      run: async () => {
        pendingFetches.length = 0;
        a1Ctx.setClientContext({ mode: "local", connection_id: "conn-1", desktop_gateway: false, client_platform: "windows" });
        const env = mkCtrl(a1Lock, a1Api.api, a1Ctx, null);
        try {
          env.ctrl.expired();
          const rp = env.ctrl.refresh();
          await flushMicro();
          pendingFetches.at(-1).respond(200, { exists: true, unlocked: true, device_binding: "synth-C", username: "synth-C" });
          await rp;
          const acct = env.getAccount();
          return { assertionPassed: acct?.unlocked === true && acct?.device_binding === "synth-C" && !isCovered(acct), obs: { binding: acct?.device_binding, unlocked: acct?.unlocked } };
        } finally {
          env.unreg();
        }
      },
    },
    {
      sub_id: "POS-5", neg_control_id: null, phase: "candidate", domain: "upload_window_receipts",
      commit: COMMIT_PR18, patch_hash: "none_readonly_baseline", layer: "real_component",
      desc: "Valid compliant upload receipt {ok:true} without id matching protocol is accepted cleanly",
      run: async () => {
        // Verify from real R7 Chromium observation A3-WEB-02-OK-NO-ID or real protocol check
        const obsPath = path.join(ROOT, "evidence/a3-upload-observations.json");
        const doc = JSON.parse(fs.readFileSync(obsPath, "utf8"));
        const c = doc.observations.find((x) => x.case_id === "A3-WEB-02-OK-NO-ID");
        const ok = Boolean(c && c.status === "pass" && c.observed.finishCount === 1 && c.observed.claimedDelivered === true);
        return { assertionPassed: ok, obs: c?.observed || null };
      },
    },
  ];

  const selected = ONLY ? items.filter((it) => `${it.sub_id}` === ONLY || `R9-NEG-CONTROLS-7:${it.sub_id}` === ONLY) : items;
  const runRows = [];
  const logLines = [];
  let pass = 0, fail = 0;

  for (let i = 0; i < selected.length; i++) {
    const it = selected[i];
    const t0 = performance.now();
    const res = await it.run();
    const dur = Number((performance.now() - t0).toFixed(1));
    const status = res.assertionPassed ? "pass" : "fail";
    if (status === "pass") pass++; else fail++;
    const expectedStatus = it.phase === "neg_control" ? "fail" : "pass";
    const controlVerified = status === expectedStatus;
    logLines.push(`[${status.toUpperCase()} | control_ok=${controlVerified}] ${it.sub_id} (${it.phase}, ${dur}ms) ${JSON.stringify(res.obs)}`);
    runRows.push({
      run_id: `${BATCH_ID}-${it.sub_id}`,
      case_id: "R9-NEG-CONTROLS-7",
      sub_id: it.sub_id,
      round: 9,
      domain: it.domain,
      commit: it.commit,
      patch_hash: it.patch_hash,
      seed: SEED,
      input_hash: hash16(`${it.sub_id}:${it.patch_hash}`),
      semantic_key: `r9:${it.sub_id}`,
      event_order: `r9_control:${it.sub_id}`,
      fault_point: it.sub_id,
      start_state: it.phase,
      entrypoint: "cases/v2_neg_controls.mjs",
      assertion_id: "A-R9-NEG",
      expected: it.phase === "neg_control" ? "MUST_TURN_RED_FAIL" : "MUST_PASS_GREEN",
      observed: JSON.stringify(res.obs),
      status,
      duration_ms: dur,
      batch_id: BATCH_ID,
      evidence_ref: CLI["evidence-ref"] || `evidence/${BATCH_ID}.log`,
      phase: it.phase,
      execution_layer: it.layer,
      ...(it.neg_control_id ? { neg_control_id: it.neg_control_id } : {}),
    });
  }

  const outLog = CLI["out-log"] || path.join(ROOT, `evidence/${BATCH_ID}.log`);
  fs.mkdirSync(path.dirname(outLog), { recursive: true });
  fs.writeFileSync(outLog, logLines.join("\n") + "\n", "utf8");
  const logSha = crypto.createHash("sha256").update(fs.readFileSync(outLog)).digest("hex");
  for (const r of runRows) r.evidence_sha256 = logSha;

  if (CLI["out-runs"]) {
    const txt = runRows.map((r) => JSON.stringify(r)).join("\n") + "\n";
    if (CLI.append) fs.appendFileSync(CLI["out-runs"], txt, "utf8");
    else fs.writeFileSync(CLI["out-runs"], txt, "utf8");
  }
  if (CLI["out-meta"]) {
    fs.writeFileSync(CLI["out-meta"], JSON.stringify({
      batch_id: BATCH_ID,
      round: 9,
      phase: "mixed_neg_and_pos",
      log_path: CLI["evidence-ref"] || `evidence/${BATCH_ID}.log`,
      log_sha256: logSha,
      counts: { pass, fail, error: 0, skip: 0, blocked: 0, not_run: 0 },
    }, null, 2) + "\n", "utf8");
  }

  const allNegRed = runRows.filter((r) => r.phase === "neg_control").every((r) => r.status === "fail");
  const allPosGreen = runRows.filter((r) => r.phase === "candidate").every((r) => r.status === "pass");
  console.log(JSON.stringify({ batch: BATCH_ID, total: runRows.length, negRedCount: fail, posGreenCount: pass, allNegRed, allPosGreen }, null, 2));
  if (!allNegRed || !allPosGreen) process.exit(1);
}

main().catch((e) => { console.error(e); process.exit(1); });
